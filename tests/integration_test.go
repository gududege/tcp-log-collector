// Package integration holds cross-package end-to-end tests: simulated TCP device → Receiver → queue →
// batch write → SQLite file, validating the requirements of spec 13.4.
package integration

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tcp-log-collector/internal/app"
	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/storage"
)

func buildFrame(eventTime, level, object, event, desc string) (payload, frame []byte) {
	payload = []byte("," + eventTime + "," + level + "," + object + "," + event + "," + desc)
	total := 3 + len(payload)
	frame = append([]byte{protocol_a.STX}, fmt.Sprintf("%03d", total)...)
	frame = append(frame, payload...)
	frame = append(frame, protocol_a.ETX)
	return payload, frame
}

type testApp struct {
	app      *app.App
	dataDir  string
	stopOnce sync.Once
	stopErr  error
	cancel   context.CancelFunc
	runErr   chan error
}

// stop cancels the Context and waits for graceful shutdown to complete (idempotent).
func (ta *testApp) stop() error {
	ta.stopOnce.Do(func() {
		ta.cancel()
		select {
		case err := <-ta.runErr:
			ta.stopErr = err
		case <-time.After(30 * time.Second):
			ta.stopErr = fmt.Errorf("application did not exit before the timeout")
		}
	})
	return ta.stopErr
}

func startApp(t *testing.T, modify func(*config.App)) *testApp {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data")
	paths, err := config.ResolvePaths(root)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	cfg, _, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if modify != nil {
		modify(&cfg)
	}
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("config.Save: %v", err)
	}

	// SeedConnections falls back to the default 127.0.0.1:9000 when the port is 0; reserve a free
	// port first and then pass it to the application, avoiding a conflict with a running collector
	// instance (which listens on 9000 by default).
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port: %v", err)
	}
	listenAddr := probe.Addr().String()
	probe.Close()

	a, err := app.New(app.Options{
		RootDir:    root,
		ListenAddr: listenAddr,
		ConnID:     "e2e",
		NoLock:     true,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	ta := &testApp{
		app:     a,
		dataDir: paths.DataLogDir,
		cancel:  cancel,
		runErr:  make(chan error, 1),
	}
	go func() { ta.runErr <- a.Run(ctx) }()

	t.Cleanup(func() {
		if err := ta.stop(); err != nil {
			t.Errorf("close application: %v", err)
		}
	})
	return ta
}

func waitAddr(t *testing.T, ta *testApp) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-ta.runErr:
			t.Fatalf("application failed to start: %v", err)
		default:
		}
		if addrs := ta.app.ListenAddrs(); len(addrs) > 0 {
			return addrs[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("TCP server did not start before the timeout")
	return ""
}

func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", desc)
}

func latestFile(t *testing.T, dataDir string) storage.FileInfo {
	t.Helper()
	files, err := storage.ListFiles(dataDir)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("no database file in the data directory")
	}
	return files[len(files)-1]
}

func TestEndToEndProtocolA(t *testing.T) {
	ta := startApp(t, nil)
	addr := waitAddr(t, ta)

	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	const goodFrames = 25
	var buf bytes.Buffer
	var wantPayloads [][]byte
	var wantDescriptions []string

	// garbage data + fake STX + invalid Length, validating resync.
	buf.WriteString("garbage-prefix")
	buf.WriteByte(protocol_a.STX)
	buf.WriteString("XYZ")

	for i := 0; i < goodFrames; i++ {
		desc := fmt.Sprintf("msg-%02d 中文描述", i)
		if i%5 == 0 {
			desc = fmt.Sprintf("msg-%02d with,comma", i)
		}
		payload, frame := buildFrame(
			fmt.Sprintf("2026-11-05T21:49:%02d.123", i%60),
			"Info", fmt.Sprintf("PLC%d", i%3), fmt.Sprintf("E%03d", i), desc)
		wantPayloads = append(wantPayloads, payload)
		wantDescriptions = append(wantDescriptions, desc)
		buf.Write(frame)

		// Create coalesced packets: merge and write every 3 frames.
		if i%3 == 2 {
			if _, err := conn.Write(buf.Bytes()); err != nil {
				t.Fatalf("Write: %v", err)
			}
			buf.Reset()
		}
	}

	// Parse-failure frame (empty Event Time): must not be stored and must not close the connection.
	_, badFrame := buildFrame("", "Info", "PLC1", "E999", "empty event time")
	buf.Write(badFrame)

	// Normal reception should still continue afterwards.
	lastPayload, lastFrame := buildFrame("2026-11-05T21:50:00.000", "Info", "PLC1", "E100", "after bad frame")
	wantPayloads = append(wantPayloads, lastPayload)
	wantDescriptions = append(wantDescriptions, "after bad frame")
	buf.Write(lastFrame)

	if _, err := conn.Write(buf.Bytes()); err != nil {
		t.Fatalf("Write: %v", err)
	}

	total := goodFrames + 1
	waitFor(t, 20*time.Second, "all logs written to the database", func() bool {
		return ta.app.Stats().WrittenRecords.Load() == int64(total)
	})

	if got := ta.app.Stats().ParseFailures.Load(); got != 1 {
		t.Errorf("ParseFailures = %d, want 1", got)
	}
	if got := ta.app.Stats().Resyncs.Load(); got < 1 {
		t.Errorf("Resyncs = %d, want >= 1", got)
	}
	if got := ta.app.Stats().DiscardedBytes.Load(); got <= 0 {
		t.Errorf("DiscardedBytes = %d, want > 0", got)
	}

	if err := ta.stop(); err != nil {
		t.Fatalf("graceful shutdown failed: %v", err)
	}
	if warns := ta.app.Alerts().Active(); len(warns) != 0 {
		t.Errorf("a normal shutdown must not produce alerts: %+v", warns)
	}
	if n := ta.app.Queue().Len(); n != 0 {
		t.Errorf("queue still has %d messages after shutdown", n)
	}

	file := latestFile(t, ta.dataDir)
	db, err := storage.OpenReadOnly(context.Background(), file.Path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer db.Close()

	// The table schema is complete.
	for _, name := range []string{protocol_a.TableName, "schema_meta"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
			t.Fatalf("query table %s: %v", name, err)
		}
		if n != 1 {
			t.Errorf("table %s does not exist", name)
		}
	}
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_meta WHERE plugin=?`, protocol_a.ProtocolName).Scan(&version); err != nil {
		t.Fatalf("schema_meta: %v", err)
	}
	if version != protocol_a.SchemaVersion {
		t.Errorf("schema version = %d, want %d", version, protocol_a.SchemaVersion)
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + protocol_a.TableName).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", protocol_a.TableName, err)
	}
	if count != total {
		t.Errorf("%s row count = %d, want %d", protocol_a.TableName, count, total)
	}
	var hexCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + protocol_a.TableName + ` WHERE hex_string IS NOT NULL AND hex_string <> ''`).Scan(&hexCount); err != nil {
		t.Fatalf("count hex_string: %v", err)
	}
	if hexCount != total {
		t.Errorf("records with HEX = %d, want %d", hexCount, total)
	}

	rows, err := db.Query(`SELECT id, receive_time, source, description, hex_string
		FROM ` + protocol_a.TableName + ` ORDER BY id`)
	if err != nil {
		t.Fatalf("query logs: %v", err)
	}
	defer rows.Close()

	idx := 0
	for rows.Next() {
		var (
			id          int64
			receivedAt  string
			sourceID    string
			description string
			hexString   string
		)
		if err := rows.Scan(&id, &receivedAt, &sourceID, &description, &hexString); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if id != int64(idx+1) {
			t.Errorf("id = %d, want %d", id, idx+1)
		}
		if !strings.HasPrefix(sourceID, "e2e@") || !strings.Contains(sourceID, ":") {
			t.Errorf("invalid source format: %q", sourceID)
		}
		// Format is `yyyy-mm-ddThh:mm:ss.fff` (no Z, dot before milliseconds).
		if len(receivedAt) != 23 || receivedAt[19] != '.' {
			t.Errorf("invalid receive_time format: %q", receivedAt)
		} else if _, err := time.Parse("2006-01-02T15:04:05.000", receivedAt); err != nil {
			t.Errorf("invalid receive_time format: %q (%v)", receivedAt, err)
		}
		if idx < len(wantDescriptions) && description != wantDescriptions[idx] {
			t.Errorf("description #%d = %q, want %q", idx, description, wantDescriptions[idx])
		}
		if idx < len(wantPayloads) && hexString != protocol_a.HexUpper(wantPayloads[idx]) {
			t.Errorf("HEX mismatch at row %d", idx)
		}
		idx++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if idx != total {
		t.Errorf("read %d rows, want %d", idx, total)
	}
}

func TestEndToEndRotationKeepsAllRecords(t *testing.T) {
	// Tiny size threshold: rotation necessarily happens during writes, and the sum of rows across all files should equal the number sent.
	ta := startApp(t, func(cfg *config.App) {
		cfg.Rotation.MaxSizeMB = 0.02
		cfg.BatchSize = 5
		cfg.BatchIntervalMS = 20
	})
	addr := waitAddr(t, ta)

	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	const total = 60
	var buf bytes.Buffer
	for i := 0; i < total; i++ {
		_, frame := buildFrame(
			fmt.Sprintf("2026-11-05T22:00:%02d.000", i%60),
			"Info", "PLC1", fmt.Sprintf("E%03d", i), fmt.Sprintf("rot-%d", i))
		buf.Write(frame)
	}
	if _, err := conn.Write(buf.Bytes()); err != nil {
		t.Fatalf("Write: %v", err)
	}

	waitFor(t, 30*time.Second, "all written across rotation", func() bool {
		return ta.app.Stats().WrittenRecords.Load() == total
	})

	if err := ta.stop(); err != nil {
		t.Fatalf("graceful shutdown failed: %v", err)
	}

	files, err := storage.ListFiles(ta.dataDir)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) < 2 {
		t.Fatalf("rotation did not occur, file count = %d", len(files))
	}

	sum := 0
	for _, f := range files {
		db, err := storage.OpenReadOnly(context.Background(), f.Path)
		if err != nil {
			t.Fatalf("OpenReadOnly %s: %v", f.Name, err)
		}
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + protocol_a.TableName).Scan(&n); err != nil {
			_ = db.Close()
			t.Fatalf("count %s: %v", f.Name, err)
		}
		_ = db.Close()
		sum += n
	}
	if sum != total {
		t.Errorf("sum of rows across all files = %d, want %d (rotation lost data)", sum, total)
	}

	// Every file should contain the complete table schema.
	for _, f := range files {
		db, err := storage.OpenReadOnly(context.Background(), f.Path)
		if err != nil {
			t.Fatalf("OpenReadOnly %s: %v", f.Name, err)
		}
		for _, name := range []string{protocol_a.TableName, "schema_meta"} {
			var n int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil || n != 1 {
				t.Errorf("file %s is missing table %s", f.Name, name)
			}
		}
		_ = db.Close()
	}
}

func TestApplicationWritesDailyLogFile(t *testing.T) {
	ta := startApp(t, nil)
	_ = waitAddr(t, ta)

	if err := ta.stop(); err != nil {
		t.Fatalf("graceful shutdown failed: %v", err)
	}

	logDir := ta.app.AppLogDir()
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "app_") && strings.HasSuffix(e.Name(), ".log") {
			found = true
		}
	}
	if !found {
		t.Errorf("no daily log file was generated: %v", entries)
	}
}
