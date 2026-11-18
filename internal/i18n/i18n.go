// Package i18n provides interface localization.
//
// locales/*.json is the single source of truth for the language list and texts,
// embedded into the binary via go:embed. To add a language, just add a
// {code}.json under locales/ (same structure as en.json) and rebuild: language
// options, config validation, language-code normalization, and text lookup all
// pick it up automatically, with no branch changes needed in this package,
// config, or ui.
//
// Fallback has two layers: an invalid or unknown language value falls back to
// DefaultLanguage; missing text falls back step by step via
// "current language -> BaselineLanguage -> key", so the UI never shows raw
// identifiers unless even the baseline pack lacks the entry.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
)

const (
	// BaselineLanguage is the reference for translation completeness and the
	// final fallback language for text lookup.
	BaselineLanguage = "en"
	// DefaultLanguage is the fallback target for unknown/invalid language values
	// and the default interface language for new users. English also serves as
	// the baseline, so a fresh install starts in English.
	DefaultLanguage = BaselineLanguage

	localeDir = "locales"
)

// Language describes a supported language. Label is the language's native display
// name and is used directly in interface options.
type Language struct {
	Code  string
	Label string
}

// catalog is the in-memory representation of one translation file.
type catalog struct {
	Code  string            `json:"code"`
	Label string            `json:"label"`
	Texts map[string]string `json:"texts"`
}

//go:embed locales/*.json
var localeFiles embed.FS

type registryState struct {
	languages      []Language
	byCode         map[string]*catalog
	loadErrs       []string
	validationErrs []string
}

var (
	loadOnce sync.Once
	registry registryState
)

func loadRegistry() *registryState {
	loadOnce.Do(func() { registry.load() })
	return &registry
}

// load runs only once per process: it parses the embedded translation packs,
// builds the registry, and performs the integrity check once.
func (r *registryState) load() {
	r.byCode = make(map[string]*catalog)
	entries, err := fs.ReadDir(localeFiles, localeDir)
	if err != nil {
		r.loadErrs = append(r.loadErrs, fmt.Sprintf("failed to read locale directory: %v", err))
		return
	}
	// fs.ReadDir sorts by file name, so the loading order is stable.
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := path.Join(localeDir, entry.Name())
		data, err := localeFiles.ReadFile(name)
		if err != nil {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("failed to read locale file %s: %v", entry.Name(), err))
			continue
		}
		c := &catalog{}
		if err := json.Unmarshal(data, c); err != nil {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("failed to parse locale file %s: %v", entry.Name(), err))
			continue
		}
		c.Code = canonical(c.Code)
		if c.Code == "" {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("locale file %s is missing code", entry.Name()))
			continue
		}
		if want := strings.TrimSuffix(entry.Name(), ".json"); c.Code != want {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("locale file %s has code=%q, which does not match its file name", entry.Name(), c.Code))
			continue
		}
		if c.Label == "" {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("locale file %s has an empty label", entry.Name()))
			continue
		}
		if len(c.Texts) == 0 {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("locale file %s has empty texts", entry.Name()))
			continue
		}
		if _, exists := r.byCode[c.Code]; exists {
			r.loadErrs = append(r.loadErrs, fmt.Sprintf("duplicate language code %q", c.Code))
			continue
		}
		r.byCode[c.Code] = c
	}
	r.languages = orderedLanguages(r.byCode)
	r.validationErrs = append(append([]string(nil), r.loadErrs...), validateCatalogs(r)...)
}

// orderedLanguages puts the default language first and sorts the rest by
// language code, so the interface option order is stable and a new language
// lands in a deterministic position without any Go code changes.
func orderedLanguages(byCode map[string]*catalog) []Language {
	codes := make([]string, 0, len(byCode))
	for code := range byCode {
		codes = append(codes, code)
	}
	sort.Slice(codes, func(i, j int) bool {
		if codes[i] == codes[j] {
			return false
		}
		if codes[i] == DefaultLanguage {
			return true
		}
		if codes[j] == DefaultLanguage {
			return false
		}
		return codes[i] < codes[j]
	})
	out := make([]Language, 0, len(codes))
	for _, code := range codes {
		out = append(out, Language{Code: code, Label: byCode[code].Label})
	}
	return out
}

// canonical normalizes a language code to lowercase with '-' separators.
func canonical(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return strings.Trim(s, "-")
}

// Resolve parses a language code strictly: it first matches the registry
// exactly, then progressively strips subtags (for example, zh-hant-tw ->
// zh-hant -> zh). ok=false means the value is unknown or invalid.
func Resolve(s string) (string, bool) {
	code := canonical(s)
	if code == "" {
		return "", false
	}
	byCode := loadRegistry().byCode
	for {
		if _, ok := byCode[code]; ok {
			return code, true
		}
		i := strings.LastIndexByte(code, '-')
		if i < 0 {
			return "", false
		}
		code = code[:i]
	}
}

// Normalize adds default-language fallback to Resolve, for config writes and UI
// display.
func Normalize(s string) string {
	if code, ok := Resolve(s); ok {
		return code
	}
	return DefaultLanguage
}

// Languages returns the prebuilt language list in stable order. The returned
// slice is read-only and must not be modified.
func Languages() []Language {
	return loadRegistry().languages
}

// T looks up text with fallback via "current language -> English baseline ->
// key"; the hot path performs at most two map lookups.
func T(code, key string) string {
	return lookup(loadRegistry(), Normalize(code), key)
}

func lookup(r *registryState, code, key string) string {
	if c := r.byCode[code]; c != nil {
		if text, ok := c.Texts[key]; ok {
			return text
		}
	}
	if code != BaselineLanguage {
		if base := r.byCode[BaselineLanguage]; base != nil {
			if text, ok := base.Texts[key]; ok {
				return text
			}
		}
	}
	return key
}

// Validate returns the translation pack's loading errors and integrity
// problems (computed once and cached at process startup). Callers should log a
// warning during startup; this package never panics, and the fallback chain
// keeps the interface usable.
func Validate() []string {
	return append([]string(nil), loadRegistry().validationErrs...)
}

// ValidationErrors is a semantic alias for Validate, so startup code can read
// the result directly.
func ValidationErrors() []string {
	return Validate()
}
