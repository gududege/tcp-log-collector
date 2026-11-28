package plc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/ua"

	"tcp-log-collector/internal/config"
)

// OPCUA is a live OPC UA connection. mu only guards the client pointer swap
// on Connect/Close; Read/Write/Browse run concurrently on the shared client
// (gopcua multiplexes responses by request handle, so concurrent calls are
// safe and serialize on the PLC side).
type OPCUA struct {
	params config.VarOPCUAParams

	mu     sync.Mutex
	client *opcua.Client
}

// NewOPCUA creates the connection object (Connect dials).
func NewOPCUA(p config.VarOPCUAParams) *OPCUA {
	return &OPCUA{params: p}
}

// options builds the client options: security policy/mode (None only for now,
// the fields are kept for signed modes) and anonymous/username auth.
func (o *OPCUA) options() []opcua.Option {
	opts := []opcua.Option{
		opcua.SecurityPolicy(o.params.SecurityPolicy),
		opcua.SecurityModeString(o.params.SecurityMode),
	}
	switch o.params.Auth {
	case config.VarAuthUsername:
		opts = append(opts, opcua.AuthUsername(o.params.Username, o.params.Password))
	default:
		opts = append(opts, opcua.AuthAnonymous())
	}
	return opts
}

func (o *OPCUA) Connect(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	client, err := opcua.NewClient(o.params.Endpoint, o.options()...)
	if err != nil {
		return err
	}
	if err := client.Connect(ctx); err != nil {
		return err
	}
	o.client = client
	return nil
}

func (o *OPCUA) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.client == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	err := o.client.Close(ctx)
	o.client = nil
	return err
}

func (o *OPCUA) locked() (*opcua.Client, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.client == nil {
		return nil, ErrNotConnected
	}
	return o.client, nil
}

// Read reads the value attribute of one node and coerces it to the configured
// data type (servers may widen types, e.g. Int32 for an Int).
func (o *OPCUA) Read(def config.VarDef) (any, error) {
	client, err := o.locked()
	if err != nil {
		return nil, err
	}
	nodeID, err := ua.ParseNodeID(def.Address)
	if err != nil {
		return nil, fmt.Errorf("invalid node id %q: %w", def.Address, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	resp, err := client.Read(ctx, &ua.ReadRequest{
		// MaxAge 0: always read from the device — a debug tool must not show
		// cached values when the poll interval is shorter than the cache window.
		MaxAge:             0,
		NodesToRead:        []*ua.ReadValueID{{NodeID: nodeID}},
		TimestampsToReturn: ua.TimestampsToReturnBoth,
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Results) != 1 {
		return nil, fmt.Errorf("read %s: unexpected result count %d", def.Address, len(resp.Results))
	}
	res := resp.Results[0]
	if res.Status != ua.StatusOK {
		return nil, fmt.Errorf("read %s: %s", def.Address, res.Status)
	}
	if res.Value == nil {
		return nil, fmt.Errorf("read %s: empty value", def.Address)
	}
	return coerceValue(def.Type, res.Value)
}

// Write parses raw into the typed value and writes the value attribute.
func (o *OPCUA) Write(def config.VarDef, raw string) error {
	client, err := o.locked()
	if err != nil {
		return err
	}
	value, err := ParseValue(def.Type, raw)
	if err != nil {
		return err
	}
	nodeID, err := ua.ParseNodeID(def.Address)
	if err != nil {
		return fmt.Errorf("invalid node id %q: %w", def.Address, err)
	}
	variant, err := ua.NewVariant(value)
	if err != nil {
		return fmt.Errorf("encode %s value: %w", def.Type, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	resp, err := client.Write(ctx, &ua.WriteRequest{
		NodesToWrite: []*ua.WriteValue{{
			NodeID:      nodeID,
			AttributeID: ua.AttributeIDValue,
			Value:       &ua.DataValue{EncodingMask: ua.DataValueValue, Value: variant},
		}},
	})
	if err != nil {
		return err
	}
	if len(resp.Results) != 1 {
		return fmt.Errorf("write %s: unexpected result count %d", def.Address, len(resp.Results))
	}
	if resp.Results[0] != ua.StatusOK {
		return fmt.Errorf("write %s: %s", def.Address, resp.Results[0])
	}
	return nil
}

// Browse lists one level of the address space below parent (empty = Objects).
// One Browse request covers the three structural reference types (each
// ReferenceDescription already carries the display name and node class — no
// per-node attribute reads); duplicates are dropped.
func (o *OPCUA) Browse(parent string) ([]BrowseNode, error) {
	client, err := o.locked()
	if err != nil {
		return nil, err
	}
	return browseWithClient(client, parent)
}

// browseRefTypes are the structural reference types whose targets make up the
// browsed level.
var browseRefTypes = []uint32{id.HasComponent, id.Organizes, id.HasProperty}

// BrowseReject names the reason a browsed node cannot be bound as a variable.
const (
	BrowseRejectStruct = "struct" // a structure/UDT instance: expand and pick a member
	BrowseRejectArray  = "array"  // an array variable
)

// NodeType reads the DataType and ValueRank attributes of one node and maps
// them to a UI data type. Custom data types (e.g. Siemens UDTs) are resolved
// by walking their supertype chain up to a built-in type; structures/UDTs and
// arrays return a rejection reason instead. Selectable is true only for
// scalar variables of a supported basic type.
func (o *OPCUA) NodeType(nodeID string) (string, bool, string, error) {
	client, err := o.locked()
	if err != nil {
		return "", false, "", err
	}
	return nodeTypeWithClient(client, nodeID)
}

// requestTimeout bounds a single OPC UA service call.
const requestTimeout = 10 * time.Second

func browseNodeID(parent string) (*ua.NodeID, error) {
	if parent == "" {
		return ua.NewNumericNodeID(0, id.ObjectsFolder), nil
	}
	return ua.ParseNodeID(parent)
}

func browseWithClient(client *opcua.Client, parent string) ([]BrowseNode, error) {
	root, err := browseNodeID(parent)
	if err != nil {
		return nil, fmt.Errorf("invalid node id %q: %w", parent, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	descs := make([]*ua.BrowseDescription, 0, len(browseRefTypes))
	for _, refType := range browseRefTypes {
		descs = append(descs, &ua.BrowseDescription{
			NodeID:          root,
			BrowseDirection: ua.BrowseDirectionForward,
			ReferenceTypeID: ua.NewNumericNodeID(0, refType),
			IncludeSubtypes: true,
			NodeClassMask:   uint32(ua.NodeClassAll),
			ResultMask:      uint32(ua.BrowseResultMaskAll),
		})
	}
	resp, err := client.Browse(ctx, &ua.BrowseRequest{
		View:          &ua.ViewDescription{ViewID: ua.NewTwoByteNodeID(0)},
		NodesToBrowse: descs,
	})
	if err != nil {
		return nil, err
	}

	var out []BrowseNode
	seen := make(map[string]bool)
	var errs []string
	for i, res := range resp.Results {
		if res.StatusCode != ua.StatusOK {
			// Some servers reject individual reference types; the others still
			// give a usable tree.
			errs = append(errs, fmt.Sprintf("reference type %d: %s", browseRefTypes[i], res.StatusCode))
			continue
		}
		refs, err := browseNextRefs(ctx, client, res)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		for _, r := range refs {
			if r.NodeID == nil || r.NodeID.NodeID == nil {
				continue
			}
			nodeID := r.NodeID.NodeID.String()
			if nodeID == "" || seen[nodeID] {
				continue
			}
			seen[nodeID] = true
			bn := BrowseNode{NodeID: nodeID}
			if r.DisplayName != nil {
				bn.DisplayName = r.DisplayName.Text
			}
			if bn.DisplayName == "" && r.BrowseName != nil {
				bn.DisplayName = r.BrowseName.Name
			}
			if bn.DisplayName == "" {
				bn.DisplayName = nodeID
			}
			switch r.NodeClass {
			case ua.NodeClassObject:
				bn.NodeClass = NodeClassObject
			case ua.NodeClassVariable:
				bn.NodeClass = NodeClassVariable
				bn.Selectable = true // the data type is verified on selection
			default:
				bn.NodeClass = NodeClassOther
			}
			out = append(out, bn)
		}
	}
	// Nothing came back at all and something failed: surface the failure
	// instead of an "empty" address space.
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.New("browse: " + strings.Join(errs, "; "))
	}
	return out, nil
}

// browseNextRefs collects the references of one Browse result, following the
// continuation point when the server paginated the answer.
func browseNextRefs(ctx context.Context, client *opcua.Client, res *ua.BrowseResult) ([]*ua.ReferenceDescription, error) {
	refs := res.References
	for len(res.ContinuationPoint) > 0 {
		next, err := client.BrowseNext(ctx, &ua.BrowseNextRequest{
			ContinuationPoints:        [][]byte{res.ContinuationPoint},
			ReleaseContinuationPoints: false,
		})
		if err != nil {
			return nil, err
		}
		if len(next.Results) == 0 {
			break
		}
		res = next.Results[0]
		refs = append(refs, res.References...)
	}
	return refs, nil
}

// nodeTypeWithClient maps a node's DataType attribute to a UI type name.
// Custom/unknown data types are resolved through the supertype chain
// (HasSubtype, e.g. a Siemens UDT ends at Structure; Duration → Double);
// as a last resort the value's Go type decides. The reason is non-empty when
// the node is a variable that cannot be bound (struct/array).
func nodeTypeWithClient(client *opcua.Client, nodeIDStr string) (string, bool, string, error) {
	nodeID, err := ua.ParseNodeID(nodeIDStr)
	if err != nil {
		return "", false, "", fmt.Errorf("invalid node id %q: %w", nodeIDStr, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	attrs, err := client.Node(nodeID).Attributes(ctx, ua.AttributeIDDataType, ua.AttributeIDValueRank, ua.AttributeIDValue)
	if err != nil {
		return "", false, "", err
	}

	var typ string
	structType := false
	if attrs[0].Status == ua.StatusOK && attrs[0].Value != nil {
		switch dt := attrs[0].Value.Value().(type) {
		case *ua.NodeID:
			typ, structType = resolveDataType(ctx, client, dt)
		case *ua.ExpandedNodeID:
			typ, structType = resolveDataType(ctx, client, dt.NodeID)
		}
	}

	// ValueRank >= 0 means an array of that element type: not supported —
	// decided before any value read so a whole array is never pulled just to
	// reject it. A BadAttributeIDInvalid for ValueRank is treated as a scalar.
	if attrs[1].Status == ua.StatusOK && attrs[1].Value != nil && attrs[1].Value.Int() >= 0 {
		return typ, false, BrowseRejectArray, nil
	}

	// Fallback: the value's Go type (also covers servers without a DataType
	// attribute). Scalars only — arrays never reach this point.
	if typ == "" && !structType && attrs[2].Status == ua.StatusOK && attrs[2].Value != nil {
		typ = goTypeToConfig(attrs[2].Value.Value())
	}
	if typ == "" && !structType {
		return "", false, "", nil
	}
	if structType {
		return "", false, BrowseRejectStruct, nil
	}
	return typ, true, "", nil
}

// resolveDataType maps a DataType NodeID to a UI type: built-in types map
// directly; anything else walks the supertype chain (inverse HasSubtype) to
// the built-in it derives from. Structures report structType (they are UDTs);
// enumerations map to Int32, which is how they are encoded.
func resolveDataType(ctx context.Context, client *opcua.Client, dt *ua.NodeID) (string, bool) {
	cur := dt
	for depth := 0; depth < 10; depth++ {
		if cur.Namespace() == 0 && cur.Type() != ua.NodeIDTypeString &&
			cur.Type() != ua.NodeIDTypeGUID && cur.Type() != ua.NodeIDTypeByteString {
			switch cur.IntID() {
			case id.Structure:
				return "", true
			case id.Enumeration:
				return config.VarTypeInt32, false
			}
			if typ := uaTypeToConfig(cur.IntID()); typ != "" {
				return typ, false
			}
		}
		parents, err := client.Node(cur).ReferencedNodes(ctx, id.HasSubtype, ua.BrowseDirectionInverse, ua.NodeClassAll, false)
		if err != nil || len(parents) == 0 {
			return "", false
		}
		cur = parents[0].ID
	}
	return "", false
}

// goTypeToConfig maps the Go type of a decoded variant value to the UI type
// name (empty for values this tool does not support).
func goTypeToConfig(raw any) string {
	switch raw.(type) {
	case bool:
		return config.VarTypeBool
	case int8:
		return config.VarTypeSByte
	case uint8:
		return config.VarTypeByte
	case int16:
		return config.VarTypeInt16
	case uint16:
		return config.VarTypeUInt16
	case int32:
		return config.VarTypeInt32
	case uint32:
		return config.VarTypeUInt32
	case int64:
		return config.VarTypeInt64
	case uint64:
		return config.VarTypeUInt64
	case float32:
		return config.VarTypeReal
	case float64:
		return config.VarTypeDouble
	case string:
		return config.VarTypeString
	}
	return ""
}

// uaTypeToConfig maps a standard OPC UA data type NodeID to the UI type name
// (empty for non-basic types such as structs, UDTs, enums and date/time).
func uaTypeToConfig(typeID uint32) string {
	switch typeID {
	case id.Boolean:
		return config.VarTypeBool
	case id.SByte:
		return config.VarTypeSByte
	case id.Byte:
		return config.VarTypeByte
	case id.Int16:
		return config.VarTypeInt16
	case id.UInt16:
		return config.VarTypeUInt16
	case id.Int32:
		return config.VarTypeInt32
	case id.UInt32:
		return config.VarTypeUInt32
	case id.Int64:
		return config.VarTypeInt64
	case id.UInt64:
		return config.VarTypeUInt64
	case id.Float:
		return config.VarTypeReal
	case id.Double:
		return config.VarTypeDouble
	case id.String:
		return config.VarTypeString
	}
	return ""
}

// coerceValue converts the variant's Go value to the configured data type.
// Servers may deliver a wider integer type than configured (e.g. Int32 for an
// Int); numeric conversions keep the range check of the target type.
func coerceValue(typ string, v *ua.Variant) (any, error) {
	if v.Has(ua.VariantArrayValues) {
		return nil, fmt.Errorf("arrays are not supported")
	}
	raw := v.Value()
	switch typ {
	case config.VarTypeBool:
		if b, ok := raw.(bool); ok {
			return b, nil
		}
	case config.VarTypeString:
		if s, ok := raw.(string); ok {
			return s, nil
		}
	case config.VarTypeReal, config.VarTypeDouble:
		if f, ok := numericFloat(raw); ok {
			if typ == config.VarTypeReal {
				return float32(f), nil
			}
			return f, nil
		}
	default:
		if n, ok := numericInt(raw); ok {
			return coerceInt(typ, n)
		}
	}
	return nil, fmt.Errorf("type mismatch: want %s, got %T (%v)", typ, raw, raw)
}

// numericInt converts any signed/unsigned integer variant value to int64 with
// a lossless range check.
func numericInt(raw any) (int64, bool) {
	switch n := raw.(type) {
	case int8:
		return int64(n), true
	case uint8:
		return int64(n), true
	case int16:
		return int64(n), true
	case uint16:
		return int64(n), true
	case int32:
		return int64(n), true
	case uint32:
		if n > math.MaxInt32 {
			return int64(n), false
		}
		return int64(n), true
	case int64:
		return n, true
	case uint64:
		if n > math.MaxInt64 {
			return int64(n), false
		}
		return int64(n), true
	}
	return 0, false
}

// numericFloat converts integer and float variant values to float64.
func numericFloat(raw any) (float64, bool) {
	if n, ok := numericInt(raw); ok {
		return float64(n), true
	}
	switch f := raw.(type) {
	case float32:
		return float64(f), true
	case float64:
		return f, true
	}
	return 0, false
}

// coerceInt range-checks int64 against the target type width (mirrors ParseValue).
func coerceInt(typ string, n int64) (any, error) {
	switch typ {
	case config.VarTypeSByte:
		if n < math.MinInt8 || n > math.MaxInt8 {
			return nil, fmt.Errorf("value %d does not fit in sbyte", n)
		}
		return int8(n), nil
	case config.VarTypeByte, config.VarTypeUSInt:
		if n < 0 || n > math.MaxUint8 {
			return nil, fmt.Errorf("value %d does not fit in byte", n)
		}
		return uint8(n), nil
	case config.VarTypeInt, config.VarTypeInt16:
		if n < math.MinInt16 || n > math.MaxInt16 {
			return nil, fmt.Errorf("value %d does not fit in int16", n)
		}
		return int16(n), nil
	case config.VarTypeWord, config.VarTypeUInt, config.VarTypeUInt16:
		if n < 0 || n > math.MaxUint16 {
			return nil, fmt.Errorf("value %d does not fit in uint16", n)
		}
		return uint16(n), nil
	case config.VarTypeDInt, config.VarTypeInt32:
		if n < math.MinInt32 || n > math.MaxInt32 {
			return nil, fmt.Errorf("value %d does not fit in int32", n)
		}
		return int32(n), nil
	case config.VarTypeDWord, config.VarTypeUDInt, config.VarTypeUInt32:
		if n < 0 || n > math.MaxUint32 {
			return nil, fmt.Errorf("value %d does not fit in uint32", n)
		}
		return uint32(n), nil
	case config.VarTypeInt64:
		return n, nil
	case config.VarTypeUInt64:
		if n < 0 {
			return nil, fmt.Errorf("value %d does not fit in uint64", n)
		}
		return uint64(n), nil
	}
	return nil, fmt.Errorf("unsupported data type %q", typ)
}
