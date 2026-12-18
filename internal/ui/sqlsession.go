package ui

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tcp-log-collector/internal/config"
)

// Debounce for persisting the SQL workspace; flush runs when leaving the page or stopping.
const (
	sqlSessionSaveDebounce = 500 * time.Millisecond
	sqlSessionSaveRetry    = 2 * time.Second
)

// sqlSessionSnapshot builds the persistable workspace: Basic conditions, the Advanced editor
// draft and the current mode. Results, tabs, paging, selections and auto-refresh are excluded.
func (a *App) sqlSessionSnapshot() config.SQLSession {
	s := &a.sql
	mode := config.SQLSessionModeBasic
	if s.queryMode == sqlModeAdvanced {
		mode = config.SQLSessionModeAdvanced
	}
	file := s.fileSel
	if isFollowSelection(file) {
		file = ""
	}
	limit := s.limitApplied
	if n, err := sqlParseLimit(s.limit); err == nil {
		limit = n
	}
	if limit < 1 || limit > maxSQLPageSize {
		limit = 0
	}
	basic := config.SQLSessionBasic{
		File:      file,
		Table:     s.tableSel,
		SelectAll: s.selectAll,
		Where:     s.where,
		OrderBy:   s.orderBy,
		Limit:     limit,
	}
	if !s.selectAll && len(s.selectedFields) > 0 {
		fields := make([]string, 0, len(s.selectedFields))
		for name, on := range s.selectedFields {
			if on {
				fields = append(fields, name)
			}
		}
		sort.Strings(fields)
		basic.Fields = fields
	}
	if len(s.fieldOrder) > 0 {
		basic.FieldOrder = append([]string(nil), s.fieldOrder...)
	}
	return config.SQLSession{
		Mode:    mode,
		Basic:   basic,
		Advance: config.SQLSessionAdvance{Draft: s.advanceDraft},
	}
}

// applySQLSession restores a previously saved workspace into the freshly initialized SQL state.
// It returns false when no session has ever been saved.
func (a *App) applySQLSession(session config.SQLSession) bool {
	if strings.TrimSpace(session.Mode) == "" {
		return false
	}
	s := &a.sql
	if session.Mode == config.SQLSessionModeAdvanced {
		s.queryMode = sqlModeAdvanced
	} else {
		s.queryMode = sqlModeBasic
	}
	b := session.Basic
	s.fileSel = a.savedSQLFileSelection(b.File)
	if strings.TrimSpace(b.Table) != "" {
		s.tableSel = strings.TrimSpace(b.Table)
		s.tables = []string{s.tableSel}
	}
	if !b.SelectAll && len(b.Fields) > 0 {
		s.selectAll = false
		s.selectedFields = make(map[string]bool, len(b.Fields))
		for _, name := range b.Fields {
			name = strings.TrimSpace(name)
			if name != "" {
				s.selectedFields[name] = true
			}
		}
		if len(s.selectedFields) == 0 {
			s.selectAll = true
			s.selectedFields = nil
		}
	} else {
		s.selectAll = true
		s.selectedFields = nil
	}
	s.fieldOrder = append([]string(nil), b.FieldOrder...)
	s.where = b.Where
	s.orderBy = b.OrderBy
	limit := b.Limit
	if limit < 1 || limit > maxSQLPageSize {
		limit = defaultSQLLimit
	}
	s.limit = strconv.Itoa(limit)
	s.limitApplied = limit
	s.advanceDraft = session.Advance.Draft
	s.advanceCaret = len([]rune(s.advanceDraft))
	s.advanceInitialized = true
	return true
}

// savedSQLFileSelection maps the stable persisted file value (empty = follow current) to the UI
// selection. A file that no longer exists falls back to following the current file.
func (a *App) savedSQLFileSelection(file string) string {
	file = strings.TrimSpace(file)
	if file == "" {
		return a.t(followOption)
	}
	if !containsString(dbFileNames(a.dash.files), file) {
		return a.t(followOption)
	}
	return file
}

// sqlSessionEqual compares two persisted workspace snapshots.
func sqlSessionEqual(a, b config.SQLSession) bool {
	if a.Mode != b.Mode || a.Advance.Draft != b.Advance.Draft {
		return false
	}
	x, y := a.Basic, b.Basic
	if x.File != y.File || x.Table != y.Table || x.SelectAll != y.SelectAll ||
		x.Where != y.Where || x.OrderBy != y.OrderBy || x.Limit != y.Limit ||
		len(x.Fields) != len(y.Fields) || len(x.FieldOrder) != len(y.FieldOrder) {
		return false
	}
	for i := range x.Fields {
		if x.Fields[i] != y.Fields[i] {
			return false
		}
	}
	for i := range x.FieldOrder {
		if x.FieldOrder[i] != y.FieldOrder[i] {
			return false
		}
	}
	return true
}

// maybeSaveSQLSession observes workspace changes on the SQL page frame/heartbeat and launches a
// debounced background save. Edits during a save stay tracked and trigger a follow-up save.
func (a *App) maybeSaveSQLSession() {
	s := &a.sql
	if !s.loaded {
		return
	}
	now := time.Now()
	cur := a.sqlSessionSnapshot()
	if !sqlSessionEqual(cur, s.sessionObserved) {
		s.sessionObserved = cur
		// While a background write is in flight, keep the dirty flag even when the
		// workspace reverts to the last saved snapshot, so a follow-up write puts
		// the reverted snapshot after the older queued one.
		s.sessionDirty = !sqlSessionEqual(cur, s.sessionSaved) || s.sessionSaving
		s.sessionChangeSeq++
		s.sessionSaveAt = now.Add(sqlSessionSaveDebounce)
	}
	if s.sessionSaving || !s.sessionDirty {
		return
	}
	if now.Before(s.sessionSaveAt) {
		return
	}
	a.startSQLSessionSave(cur, s.sessionChangeSeq)
}

// sqlSessionSaveQueue serializes every SQL workspace save through one FIFO
// worker, so a debounced background write can never land after a newer flush.
type sqlSessionSaveQueue struct {
	mu   sync.Mutex
	jobs []sqlSessionSaveJob
	busy bool
}

// sqlSessionSaveJob is one queued snapshot; done receives the write result.
type sqlSessionSaveJob struct {
	session config.SQLSession
	done    chan error
}

// enqueueSQLSessionSave appends a snapshot to the save queue, starting the
// single worker when it is idle, and returns the job's result channel.
func (a *App) enqueueSQLSessionSave(session config.SQLSession) chan error {
	q := &a.sqlSessionSave
	job := sqlSessionSaveJob{session: session.Clone(), done: make(chan error, 1)}
	q.mu.Lock()
	q.jobs = append(q.jobs, job)
	if !q.busy {
		q.busy = true
		go a.runSQLSessionSaveQueue()
	}
	q.mu.Unlock()
	return job.done
}

// runSQLSessionSaveQueue drains queued snapshots in order and exits when idle.
func (a *App) runSQLSessionSaveQueue() {
	q := &a.sqlSessionSave
	for {
		q.mu.Lock()
		if len(q.jobs) == 0 {
			q.busy = false
			q.mu.Unlock()
			return
		}
		job := q.jobs[0]
		q.jobs[0] = sqlSessionSaveJob{}
		q.jobs = q.jobs[1:]
		q.mu.Unlock()
		err := a.ctrl.SaveSQLSession(job.session)
		job.done <- err
		close(job.done)
	}
}

// startSQLSessionSave writes one snapshot off the UI thread through the save
// queue and reconciles the result on return.
func (a *App) startSQLSessionSave(snapshot config.SQLSession, seq int) {
	s := &a.sql
	if s.sessionSaving {
		return
	}
	s.sessionSaving = true
	s.sessionSaveAt = time.Time{}
	done := a.enqueueSQLSessionSave(snapshot)
	go func() {
		err := <-done
		a.runUI(func() {
			s := &a.sql
			s.sessionSaving = false
			if err != nil {
				// Keep the dirty snapshot; retry after a short backoff or on the next edit.
				s.sessionSaveAt = time.Now().Add(sqlSessionSaveRetry)
				return
			}
			if seq != s.sessionChangeSeq {
				// A newer edit or flush happened during the save; leave its state pending.
				return
			}
			s.sessionSaved = snapshot
			cur := a.sqlSessionSnapshot()
			s.sessionDirty = !sqlSessionEqual(cur, snapshot)
			if !s.sessionDirty {
				s.sessionSaveAt = time.Time{}
			} else if s.sessionSaveAt.IsZero() {
				s.sessionSaveAt = time.Now().Add(sqlSessionSaveDebounce)
			}
		})
	}()
}

// sqlSessionSavePending reports whether the save queue still has a busy worker
// or queued snapshots that could write after the current state.
func (a *App) sqlSessionSavePending() bool {
	q := &a.sqlSessionSave
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.busy || len(q.jobs) > 0
}

// flushSQLSessionSave persists pending workspace edits synchronously when leaving the SQL page
// or stopping; the page heartbeat no longer runs after navigation/shutdown. It goes through the
// same queue as background saves and waits for them first, so the newest snapshot is written last.
func (a *App) flushSQLSessionSave() {
	s := &a.sql
	if !s.loaded {
		return
	}
	cur := a.sqlSessionSnapshot()
	if sqlSessionEqual(cur, s.sessionSaved) && !s.sessionSaving && !a.sqlSessionSavePending() {
		s.sessionObserved = cur
		s.sessionDirty = false
		return
	}
	if err := <-a.enqueueSQLSessionSave(cur); err != nil {
		s.sessionDirty = true
		s.sessionSaveAt = time.Time{}
		return
	}
	s.sessionChangeSeq++
	s.sessionSaved = cur
	s.sessionObserved = cur
	s.sessionDirty = false
	s.sessionSaveAt = time.Time{}
}
