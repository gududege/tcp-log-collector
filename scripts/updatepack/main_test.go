package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// newTestKey returns a private key and its base64 public key.
func newTestKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return priv, base64.StdEncoding.EncodeToString(pub)
}

// writeBinary writes a fake built executable.
func writeBinary(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	return path
}

func TestPackTargetWritesSignedArchive(t *testing.T) {
	dir := t.TempDir()
	priv, pubText := newTestKey(t)
	pub, err := parsePublicKey(pubText)
	if err != nil {
		t.Fatalf("parse public key: %v", err)
	}
	binary := writeBinary(t, dir, "tcp-log-collector.exe", "test-binary")

	archivePath, manifestPath, err := packTarget(dir, "https://example.com/releases/", "1.2.3",
		target{goos: "windows", arch: "amd64", path: binary}, priv, time.Unix(1700000000, 0).UTC())
	if err != nil {
		t.Fatalf("packTarget: %v", err)
	}

	var m manifest
	body, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if m.Version != "1.2.3" {
		t.Errorf("version = %q, want 1.2.3", m.Version)
	}
	if want := "https://example.com/releases/tcp-log-collector-update-1.2.3-windows-amd64.tar.gz"; m.URL != want {
		t.Errorf("url = %q, want %q", m.URL, want)
	}
	if m.Size <= 0 {
		t.Errorf("size = %d, want > 0", m.Size)
	}

	archive, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	digest := sha256.Sum256(archive)
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	if !ed25519.Verify(pub, digest[:], sig) {
		t.Error("manifest signature does not verify")
	}

	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("open gzip: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	hdr, err := tr.Next()
	if err != nil {
		t.Fatalf("read tar entry: %v", err)
	}
	if hdr.Name != "tcp-log-collector.exe" {
		t.Errorf("entry name = %q, want tcp-log-collector.exe", hdr.Name)
	}
	if hdr.Mode != 0o755 {
		t.Errorf("entry mode = %o, want 755", hdr.Mode)
	}
	got, err := io.ReadAll(tr)
	if err != nil {
		t.Fatalf("read entry: %v", err)
	}
	if string(got) != "test-binary" {
		t.Errorf("entry content = %q, want test-binary", got)
	}
}

func TestRunChecksPublicKey(t *testing.T) {
	dir := t.TempDir()
	priv, _ := newTestKey(t)
	_, otherPub := newTestKey(t)
	binary := writeBinary(t, dir, "tcp-log-collector", "test-binary")
	t.Setenv(privateKeyEnv, base64.StdEncoding.EncodeToString(priv))

	err := run(options{
		version:   "1.2.3",
		tag:       "v1.2.3",
		out:       dir,
		publicKey: otherPub,
		targets:   targetFlags{{goos: "linux", arch: "amd64", path: binary}},
	})
	if err == nil {
		t.Fatal("run accepted a public key that does not match the private key")
	}
}

func TestRunRequiresPrivateKey(t *testing.T) {
	dir := t.TempDir()
	binary := writeBinary(t, dir, "tcp-log-collector", "test-binary")
	t.Setenv(privateKeyEnv, "")

	err := run(options{
		version: "1.2.3",
		tag:     "v1.2.3",
		out:     dir,
		targets: targetFlags{{goos: "linux", arch: "amd64", path: binary}},
	})
	if err == nil {
		t.Fatal("run accepted an empty private key")
	}
}

func TestRunRejectsMissingBinary(t *testing.T) {
	dir := t.TempDir()
	priv, _ := newTestKey(t)
	t.Setenv(privateKeyEnv, base64.StdEncoding.EncodeToString(priv))

	err := run(options{
		version: "1.2.3",
		tag:     "v1.2.3",
		out:     dir,
		targets: targetFlags{{goos: "linux", arch: "amd64", path: filepath.Join(dir, "missing")}},
	})
	if err == nil {
		t.Fatal("run accepted a missing binary")
	}
}

func TestTargetFlagParsesOSArchAndPath(t *testing.T) {
	var targets targetFlags
	if err := targets.Set("windows/amd64=dist/app.exe"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if len(targets) != 1 || targets[0].goos != "windows" || targets[0].arch != "amd64" || targets[0].path != "dist/app.exe" {
		t.Fatalf("targets = %+v", targets)
	}
	for _, bad := range []string{"windows/amd64", "windows=dist/app.exe", "/amd64=dist/app.exe"} {
		if err := targets.Set(bad); err == nil {
			t.Errorf("Set(%q) succeeded, want error", bad)
		}
	}
}
