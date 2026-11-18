package plugin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"sync"
)

// Table names may contain only lowercase letters, digits, and underscores, and
// must start with a lowercase letter, so that splicing them into read-only SQL
// cannot introduce an injection risk (the table name matches the protocol name).
var tableNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Registration errors.
var (
	ErrNilPlugin      = errors.New("protocol plugin must not be nil")
	ErrEmptyName      = errors.New("protocol name must not be empty")
	ErrDuplicateName  = errors.New("protocol already registered")
	ErrInvalidTable   = errors.New("invalid protocol primary table name (must match [a-z][a-z0-9_]*)")
	ErrPluginNotFound = errors.New("protocol not registered")
)

// Registry holds protocol plugins. It is concurrency-safe; tests can create
// independent instances.
type Registry struct {
	mu      sync.RWMutex
	plugins map[string]ProtocolPlugin
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{plugins: make(map[string]ProtocolPlugin)}
}

// Default is the global registry used at runtime, populated by the init()
// functions of the protocol packages.
var Default = NewRegistry()

// Register registers a plugin and validates its name and table name.
func (r *Registry) Register(p ProtocolPlugin) error {
	if p == nil {
		return ErrNilPlugin
	}
	name := p.Name()
	if name == "" {
		return ErrEmptyName
	}
	if !tableNamePattern.MatchString(p.Table()) {
		return fmt.Errorf("%w: %q", ErrInvalidTable, p.Table())
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.plugins[name]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateName, name)
	}
	r.plugins[name] = p
	return nil
}

// MustRegister registers a plugin and panics on failure (used for built-in
// protocols in init).
func (r *Registry) MustRegister(p ProtocolPlugin) {
	if err := r.Register(p); err != nil {
		panic(fmt.Sprintf("plugin: %v", err))
	}
}

// Get finds a plugin by name.
func (r *Registry) Get(name string) (ProtocolPlugin, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.plugins[name]
	return p, ok
}

// Lookup finds a plugin by name and returns ErrPluginNotFound when it is not
// registered. (It is not called MustGet: in Go convention, Must* means panic on
// failure.)
func (r *Registry) Lookup(name string) (ProtocolPlugin, error) {
	if p, ok := r.Get(name); ok {
		return p, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrPluginNotFound, name)
}

// Names returns the protocol names sorted by name.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.plugins))
	for name := range r.plugins {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// All returns the plugins sorted by name.
func (r *Registry) All() []ProtocolPlugin {
	names := r.Names()
	out := make([]ProtocolPlugin, 0, len(names))
	for _, name := range names {
		if p, ok := r.Get(name); ok {
			out = append(out, p)
		}
	}
	return out
}

// InitSchemaAll creates tables for all registered plugins in order (called when
// a new database file is created and when one is opened at startup).
func (r *Registry) InitSchemaAll(ctx context.Context, db *sql.DB) error {
	for _, p := range r.All() {
		if err := p.InitSchema(ctx, db); err != nil {
			return fmt.Errorf("init schema %s: %w", p.Name(), err)
		}
	}
	return nil
}
