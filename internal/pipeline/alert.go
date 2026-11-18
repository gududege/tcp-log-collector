package pipeline

import (
	"sync"
	"time"
)

// AlertKind is the alert type.
type AlertKind string

const (
	// AlertWriteDiscard indicates that a protocol batch was discarded after
	// repeated write failures.
	AlertWriteDiscard AlertKind = "write_discard"
	// The rotation-failure alert kind ("rotate_failed") is passed in via
	// storage.WarningRotateFailed through OnWarning, so no constant is defined here.
)

// Alert is an entry in the Dashboard warning area; it disappears only after
// manual acknowledgement.
type Alert struct {
	ID   int64
	Kind AlertKind
	// Key is the i18n message identifier (the key in the locale files, including
	// fmt placeholders); Args are the template arguments. The UI formats them in
	// the current language so alert text follows the interface language.
	Key          string
	Args         []any
	Count        int64
	CreatedAt    time.Time
	Acknowledged bool
}

// AlertStore is an in-memory alert set (spec 7.3: log files are the source of
// truth for discarded data; UI warnings remain until acknowledged).
type AlertStore struct {
	mu     sync.Mutex
	nextID int64
	items  []*Alert
}

// NewAlertStore creates an empty alert set.
func NewAlertStore() *AlertStore { return &AlertStore{} }

// Add adds or aggregates an alert and returns a copy of it.
// key is the i18n message identifier, args are the template
// arguments, and the UI renders them in the current language.
// Only one unacknowledged alert per kind is kept: the template, args and time
// are updated and Count is incremented (Count records how many alerts were
// aggregated), preventing unbounded growth of memory and the Dashboard warning
// area under a persistent failure such as a full disk, where a new entry would
// otherwise be added at every batch boundary.
func (s *AlertStore) Add(kind AlertKind, key string, args ...any) Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.items {
		if a.Kind == kind && !a.Acknowledged {
			a.Key = key
			a.Args = args
			a.Count++
			a.CreatedAt = time.Now()
			return *a
		}
	}
	s.nextID++
	a := &Alert{
		ID:        s.nextID,
		Kind:      kind,
		Key:       key,
		Args:      args,
		Count:     1,
		CreatedAt: time.Now(),
	}
	s.items = append(s.items, a)
	return *a
}

// List returns copies of all alerts in creation order.
func (s *AlertStore) List() []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Alert, 0, len(s.items))
	for _, a := range s.items {
		out = append(out, *a)
	}
	return out
}

// Active returns the unacknowledged alerts.
func (s *AlertStore) Active() []Alert {
	all := s.List()
	out := all[:0]
	for _, a := range all {
		if !a.Acknowledged {
			out = append(out, a)
		}
	}
	return out
}

// Ack acknowledges the given alert (removing it from the list) and reports
// whether it was found.
func (s *AlertStore) Ack(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.items {
		if a.ID == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return true
		}
	}
	return false
}

// AckAll acknowledges all alerts (clearing the list) and returns the number
// removed.
func (s *AlertStore) AckAll() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.items)
	s.items = s.items[:0]
	return n
}
