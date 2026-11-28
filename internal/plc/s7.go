package plc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/robinson/gos7"

	"tcp-log-collector/internal/config"
)

// gos7 keeps its snap7 telegram constants unexported; these mirror the values
// from gos7/client.go (Area ID and Word Length).
const (
	s7AreaPE = 0x81 // process inputs (I)
	s7AreaPA = 0x82 // process outputs (Q)
	s7AreaMK = 0x83 // merkers (M)
	s7AreaDB = 0x84 // data block (DBn)
	s7WLBit  = 0x01 // bit access
)

// ErrNotConnected is returned by Read/Write when the connection is down.
var ErrNotConnected = errors.New("not connected")

// S7 is a live S7 (ISO-on-TCP) connection to one PLC. Read/Write serialize on
// mu because the underlying handler processes one PDU at a time.
type S7 struct {
	ip   string
	rack int
	slot int

	mu      sync.Mutex
	handler *gos7.TCPClientHandler
	client  gos7.Client
}

// NewS7 creates the connection object (Connect dials).
func NewS7(ip string, rack, slot int) *S7 {
	return &S7{ip: ip, rack: rack, slot: slot}
}

func (s *S7) Connect() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	handler := gos7.NewTCPClientHandler(s.ip, s.rack, s.slot)
	handler.Timeout = dialTimeout
	handler.IdleTimeout = 0 // disabled: keep the socket open between manual reads
	if err := handler.Connect(); err != nil {
		return err
	}
	s.handler = handler
	s.client = gos7.NewClient(handler)
	return nil
}

func (s *S7) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handler == nil {
		return nil
	}
	err := s.handler.Close()
	s.handler = nil
	s.client = nil
	return err
}

// Read reads one variable: bit accesses go through AGReadMulti (which encodes
// byte offset and bit index separately), everything else reads 1/2/4 bytes and
// decodes big-endian.
func (s *S7) Read(def config.VarDef) (any, error) {
	addr, err := ParseS7Address(def.Address, def.Type)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, ErrNotConnected
	}
	switch addr.Width {
	case widthBit:
		// AGReadMulti reports a rejected item only in item.Error (the returned
		// error covers the telegram as a whole); ignoring it would surface a
		// PLC rejection as a silent FALSE read.
		items := []gos7.S7DataItem{{
			Area: int(s7AreaCode(addr.Area)), WordLen: int(s7WLBit),
			DBNumber: addr.DB, Start: addr.Start, Bit: addr.Bit,
			Amount: 1, Data: make([]byte, 1),
		}}
		if err := s.client.AGReadMulti(items, 1); err != nil {
			return nil, err
		}
		if items[0].Error != "" {
			return nil, errors.New(items[0].Error)
		}
		return items[0].Data[0]&0x01 == 1, nil
	default:
		buf := make([]byte, addr.Size())
		if err := s.readBytes(addr, buf); err != nil {
			return nil, err
		}
		return decodeS7Value(def.Type, buf)
	}
}

// Write writes one variable. Bit writes use AGWriteMulti with the S7
// convention of the bit index in the low three bits of the start address, so
// only the addressed bit is modified on the PLC.
func (s *S7) Write(def config.VarDef, raw string) error {
	addr, err := ParseS7Address(def.Address, def.Type)
	if err != nil {
		return err
	}
	value, err := ParseValue(def.Type, raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return ErrNotConnected
	}
	if addr.Width == widthBit {
		b, ok := value.(bool)
		if !ok {
			return fmt.Errorf("type mismatch: want bool, got %T", value)
		}
		bit := byte(0)
		if b {
			bit = 1
		}
		// AGWriteMulti reports a rejected item only in item.Error (the returned
		// error covers the telegram as a whole); ignoring it would report a PLC
		// rejection as a successful write.
		items := []gos7.S7DataItem{{
			Area: int(s7AreaCode(addr.Area)), WordLen: int(s7WLBit),
			DBNumber: addr.DB, Start: addr.Start*8 + addr.Bit,
			Amount: 1, Data: []byte{bit},
		}}
		if err := s.client.AGWriteMulti(items, 1); err != nil {
			return err
		}
		if items[0].Error != "" {
			return errors.New(items[0].Error)
		}
		return nil
	}
	buf, err := encodeS7Value(def.Type, value)
	if err != nil {
		return err
	}
	return s.writeBytes(addr, buf)
}

func (s *S7) readBytes(addr *S7Address, buf []byte) error {
	size := len(buf)
	switch addr.Area {
	case areaDB:
		return s.client.AGReadDB(addr.DB, addr.Start, size, buf)
	case areaPE:
		return s.client.AGReadEB(addr.Start, size, buf)
	case areaPA:
		return s.client.AGReadAB(addr.Start, size, buf)
	default:
		return s.client.AGReadMB(addr.Start, size, buf)
	}
}

func (s *S7) writeBytes(addr *S7Address, buf []byte) error {
	size := len(buf)
	switch addr.Area {
	case areaDB:
		return s.client.AGWriteDB(addr.DB, addr.Start, size, buf)
	case areaPE:
		return s.client.AGWriteEB(addr.Start, size, buf)
	case areaPA:
		return s.client.AGWriteAB(addr.Start, size, buf)
	default:
		return s.client.AGWriteMB(addr.Start, size, buf)
	}
}

func s7AreaCode(a s7Area) byte {
	switch a {
	case areaPE:
		return s7AreaPE
	case areaPA:
		return s7AreaPA
	case areaMK:
		return s7AreaMK
	}
	return s7AreaDB
}

// decodeS7Value decodes big-endian bytes into the typed Go value.
func decodeS7Value(typ string, buf []byte) (any, error) {
	switch typ {
	case config.VarTypeByte, config.VarTypeUSInt:
		return buf[0], nil
	case config.VarTypeWord, config.VarTypeUInt, config.VarTypeUInt16:
		return binary.BigEndian.Uint16(buf), nil
	case config.VarTypeInt, config.VarTypeInt16:
		return int16(binary.BigEndian.Uint16(buf)), nil
	case config.VarTypeDWord, config.VarTypeUDInt, config.VarTypeUInt32:
		return binary.BigEndian.Uint32(buf), nil
	case config.VarTypeDInt, config.VarTypeInt32:
		return int32(binary.BigEndian.Uint32(buf)), nil
	case config.VarTypeReal:
		return math.Float32frombits(binary.BigEndian.Uint32(buf)), nil
	}
	return nil, fmt.Errorf("unsupported S7 data type %q", typ)
}

// encodeS7Value encodes the typed value (from ParseValue) to big-endian bytes.
func encodeS7Value(typ string, value any) ([]byte, error) {
	buf := make([]byte, 4)
	switch v := value.(type) {
	case uint8:
		return []byte{v}, nil
	case uint16:
		binary.BigEndian.PutUint16(buf, v)
		return buf[:2], nil
	case int16:
		binary.BigEndian.PutUint16(buf, uint16(v))
		return buf[:2], nil
	case uint32:
		binary.BigEndian.PutUint32(buf, v)
		return buf, nil
	case int32:
		binary.BigEndian.PutUint32(buf, uint32(v))
		return buf, nil
	case float32:
		binary.BigEndian.PutUint32(buf, math.Float32bits(v))
		return buf, nil
	}
	return nil, fmt.Errorf("type mismatch: unexpected value type %T for %s", value, typ)
}
