package plugin

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

type fakePlugin struct {
	name  string
	table string
	calls *int
}

func (f fakePlugin) Name() string { return f.name }

func (f fakePlugin) NewFramer(cfg FramerConfig) Framer { return nil }

func (f fakePlugin) Parse(frame []byte, meta RecordMeta) (LogRecord, error) {
	return nil, nil
}

func (f fakePlugin) InitSchema(ctx context.Context, db *sql.DB) error {
	if f.calls != nil {
		*f.calls = *f.calls + 1
	}
	return nil
}

func (f fakePlugin) WriteBatch(ctx context.Context, tx *sql.Tx, records []LogRecord) (int64, error) {
	return 0, nil
}

func (f fakePlugin) Table() string { return f.table }

var _ Framer = (*fakeFramer)(nil)

type fakeFramer struct{}

func (f *fakeFramer) ReadFrame(r *bufio.Reader) ([]byte, error) { return nil, nil }

func TestRegistryRegisterAndLookup(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(fakePlugin{name: "b", table: "logs_b"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := r.Register(fakePlugin{name: "a", table: "logs_a"}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	names := r.Names()
	if strings.Join(names, ",") != "a,b" {
		t.Errorf("Names = %v, want sorted [a b]", names)
	}
	p, ok := r.Get("a")
	if !ok || p.Name() != "a" {
		t.Errorf("Get(a) = %v, %v", p, ok)
	}
	if _, err := r.Lookup("missing"); !errors.Is(err, ErrPluginNotFound) {
		t.Errorf("Lookup(missing) err = %v", err)
	}
}

func TestRegistryRejectsInvalid(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(nil); !errors.Is(err, ErrNilPlugin) {
		t.Errorf("nil plugin err = %v", err)
	}
	if err := r.Register(fakePlugin{name: "", table: "logs_x"}); !errors.Is(err, ErrEmptyName) {
		t.Errorf("empty name err = %v", err)
	}
	if err := r.Register(fakePlugin{name: "x", table: "Bad-Table"}); !errors.Is(err, ErrInvalidTable) {
		t.Errorf("invalid table err = %v", err)
	}
	if err := r.Register(fakePlugin{name: "x", table: "logs_x"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := r.Register(fakePlugin{name: "x", table: "logs_y"}); !errors.Is(err, ErrDuplicateName) {
		t.Errorf("duplicate err = %v", err)
	}
}

func TestRegistryInitSchemaAll(t *testing.T) {
	r := NewRegistry()
	a, b := 0, 0
	r.MustRegister(fakePlugin{name: "b", table: "logs_b", calls: &b})
	r.MustRegister(fakePlugin{name: "a", table: "logs_a", calls: &a})
	if err := r.InitSchemaAll(context.Background(), nil); err != nil {
		t.Fatalf("InitSchemaAll: %v", err)
	}
	if a != 1 || b != 1 {
		t.Errorf("InitSchema call counts a=%d b=%d, want 1/1", a, b)
	}
	// Called in name order.
	if r.All()[0].Name() != "a" {
		t.Errorf("All() is not sorted by name")
	}
}
