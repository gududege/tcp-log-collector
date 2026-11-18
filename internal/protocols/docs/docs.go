// Package docs provides the Markdown documentation for each built-in protocol,
// shown read-only on the Protocols page. Documents are indexed by protocol name
// and split by language into en/zh; unknown languages fall back to en.
package docs

import (
	"embed"
	"fmt"
	"strings"

	"tcp-log-collector/internal/protocols/protocol_a"
)

//go:embed *.md
var docFiles embed.FS

// files maps protocol names to documentation files per language.
var files = map[string]map[string]string{
	protocol_a.ProtocolName: {
		"en": "protocol_csv_ascii.en.md",
		"zh": "protocol_csv_ascii.zh.md",
	},
}

// Markdown returns the documentation for protocol name in language lang.
// It falls back to en when the language is missing, and returns ok=false when
// the protocol has no documentation.
func Markdown(name, lang string) (string, bool) {
	byLang, ok := files[name]
	if !ok {
		return "", false
	}
	file, ok := byLang[strings.ToLower(strings.TrimSpace(lang))]
	if !ok {
		file = byLang["en"]
	}
	if file == "" {
		return "", false
	}
	data, err := docFiles.ReadFile(file)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// Check verifies that documentation exists for the built-in protocols (used at
// startup and in tests to surface omissions early).
func Check(protocols []string) error {
	for _, name := range protocols {
		if _, ok := files[name]; !ok {
			return fmt.Errorf("protocol %q: missing documentation", name)
		}
	}
	return nil
}
