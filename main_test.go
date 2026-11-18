package main

import (
	"os"
	"strings"
	"testing"
)

// TestGoreleaserDoesNotOverrideVersion guards the single-source-of-truth rule:
// the version shown in Settings > About must come from main.go, never from the
// GoReleaser snapshot/tag metadata.
func TestGoreleaserDoesNotOverrideVersion(t *testing.T) {
	if version == "" {
		t.Fatal("main.version must not be empty")
	}

	data, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	if strings.Contains(string(data), "-X main.version") {
		t.Fatal(".goreleaser.yaml must not override main.version; change the version in main.go instead")
	}
}
