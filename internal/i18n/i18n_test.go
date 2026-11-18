package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

func TestEmbeddedCatalogsAreValid(t *testing.T) {
	if errs := Validate(); len(errs) != 0 {
		t.Fatalf("embedded locale validation failed: %v", errs)
	}
	if errs := ValidationErrors(); len(errs) != 0 {
		t.Fatalf("ValidationErrors differs from Validate: %v", errs)
	}
}

func TestLanguagesRegistry(t *testing.T) {
	langs := Languages()
	if len(langs) < 2 {
		t.Fatalf("the language registry needs at least the default language and one translation, got %v", langs)
	}
	seen := make(map[string]bool, len(langs))
	for _, l := range langs {
		if l.Code == "" || l.Label == "" {
			t.Errorf("incomplete language entry: %+v", l)
		}
		if seen[l.Code] {
			t.Errorf("duplicate language code: %q", l.Code)
		}
		seen[l.Code] = true
	}
	if !seen[BaselineLanguage] || !seen[DefaultLanguage] {
		t.Errorf("missing baseline or default language: %v", langs)
	}
	if langs[0].Code != DefaultLanguage {
		t.Errorf("default language should be the first option, got %v", langs)
	}
}

func TestResolve(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"zh", "zh", true},
		{"ZH", "zh", true},
		{" zh ", "zh", true},
		{"zh-CN", "zh", true},
		{"zh_Hans", "zh", true},
		{"zh-Hant-TW", "zh", true},
		{"en", "en", true},
		{"EN-us", "en", true},
		{"en_GB", "en", true},
		{"en--US", "en", true},
		{"", "", false},
		{"   ", "", false},
		{"ja", "", false},
		{"english", "", false},
		{"xx-YY", "", false},
	}
	for _, tc := range cases {
		got, ok := Resolve(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("Resolve(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNormalizeUnknownLanguage(t *testing.T) {
	for _, in := range []string{"", "ja", "unknown-Locale", "english", "  "} {
		if got := Normalize(in); got != DefaultLanguage {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, DefaultLanguage)
		}
	}
	const key = "Label_Page_Dashboard"
	if got, want := T("ja", key), T(DefaultLanguage, key); got != want {
		t.Errorf("text for unknown language %q should fall back to the default language: %q vs %q", "ja", got, want)
	}
}

func TestLookupFallbackChain(t *testing.T) {
	const key = "Fmt_CommitFile"
	base := &catalog{Code: BaselineLanguage, Label: "English", Texts: map[string]string{
		key:          "base: %s %d",
		"OnlyInBase": "English only",
	}}
	zh := &catalog{Code: "zh", Label: "中文", Texts: map[string]string{
		key: "默认: %s %d",
	}}
	// Simulate partial translations for a newly added language and verify the
	// "current language -> English baseline -> key" fallback.
	partial := &catalog{Code: "xx", Label: "Test", Texts: map[string]string{
		key: "部分: %s %d",
	}}
	r := &registryState{byCode: map[string]*catalog{
		BaselineLanguage: base,
		zh.Code:          zh,
		partial.Code:     partial,
	}}
	cases := []struct{ code, key, want string }{
		{"xx", key, "部分: %s %d"},
		{"zh", key, "默认: %s %d"},
		{BaselineLanguage, key, "base: %s %d"},
		{DefaultLanguage, key, "base: %s %d"},
		{"xx", "OnlyInBase", "English only"},
		{"xx", "MissingKey", "MissingKey"},
		{"not-registered", key, "base: %s %d"},
	}
	for _, tc := range cases {
		if got := lookup(r, tc.code, tc.key); got != tc.want {
			t.Errorf("lookup(%q, %q) = %q, want %q", tc.code, tc.key, got, tc.want)
		}
	}
}

func TestValidateDetectsCatalogProblems(t *testing.T) {
	base := &catalog{Code: BaselineLanguage, Label: "English", Texts: map[string]string{
		"A": "%s %d",
		"B": "plain",
	}}
	bad := &catalog{Code: "xx", Label: "X", Texts: map[string]string{
		"A": "%d %s", // placeholder order differs from the baseline
		"C": "extra", // not present in the baseline
		// B is missing
	}}
	r := &registryState{
		byCode: map[string]*catalog{
			BaselineLanguage: base,
			bad.Code:         bad,
		},
		languages: []Language{{Code: BaselineLanguage}, {Code: bad.Code}},
	}
	joined := strings.Join(validateCatalogs(r), " | ")
	for _, want := range []string{"missing text", "not present in baseline", "format placeholders"} {
		if !strings.Contains(joined, want) {
			t.Errorf("validation result is missing %q: %s", want, joined)
		}
	}
	// The English baseline is mandatory for text fallback.
	if errs := validateCatalogs(&registryState{byCode: map[string]*catalog{
		"zh": {Code: "zh", Label: "中文", Texts: base.Texts},
	}}); len(errs) == 0 {
		t.Error("an error should be reported when the English baseline pack is missing")
	}
}

func TestFormatVerbs(t *testing.T) {
	cases := []struct{ text, want string }{
		{"%.0f%% used", "f"},
		{"%s (id %d)", "s,d"},
		{"100%%", ""},
		{"%q", "q"},
		{"协议 %s 的 %d 条（%s 至 %s）：%v", "s,d,s,s,v"},
		{"%.1f 条/秒", "f"},
		{"%[2]d", "d"},
		{"no verbs here", ""},
	}
	for _, tc := range cases {
		if got := strings.Join(formatVerbs(tc.text), ","); got != tc.want {
			t.Errorf("formatVerbs(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestOrderedLanguagesIncludesNewLanguage(t *testing.T) {
	byCode := map[string]*catalog{
		BaselineLanguage: {Code: BaselineLanguage, Label: "English"},
		"ja":             {Code: "ja", Label: "日本語"},
		"zh":             {Code: "zh", Label: "中文"},
	}
	langs := orderedLanguages(byCode)
	if len(langs) != 3 {
		t.Fatalf("a new language should automatically enter the registry: %v", langs)
	}
	want := []string{DefaultLanguage, "ja", "zh"}
	for i, code := range want {
		if langs[i].Code != code {
			t.Fatalf("language order should be default -> others sorted by code, got %v", langs)
		}
	}
}

func TestDefaultLanguageIsEnglish(t *testing.T) {
	if DefaultLanguage != "en" || BaselineLanguage != "en" {
		t.Fatalf("default/baseline language = %q/%q, want en/en", DefaultLanguage, BaselineLanguage)
	}
	if got := Normalize(""); got != "en" {
		t.Fatalf("Normalize(\"\") = %q, want en", got)
	}
}

// TestUIConstantsMatchCatalogs guards against adding a key constant without
// registering it in the locale files.
func TestUIConstantsMatchCatalogs(t *testing.T) {
	keys, err := stringConstValues("../ui/i18n.go")
	if err != nil {
		t.Fatalf("failed to parse UI text constants: %v", err)
	}
	if len(keys) == 0 {
		t.Fatal("no text constants were collected")
	}
	for code, c := range loadRegistry().byCode {
		for key := range keys {
			if _, ok := c.Texts[key]; !ok {
				t.Errorf("locale file %s is missing text for constant %q", code, key)
			}
		}
		for key := range c.Texts {
			if !keys[key] {
				t.Errorf("locale file %s has text %q with no corresponding Go constant", code, key)
			}
		}
	}
}

// TestBackendMessageKeysExist covers dynamic keys passed as bare strings from
// the backend and rendered via a.t(al.Key).
func TestBackendMessageKeysExist(t *testing.T) {
	for _, src := range []string{"../storage/rotation.go", "../pipeline/batch_writer.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), src, nil, 0)
		if err != nil {
			t.Fatalf("failed to parse %s: %v", src, err)
		}
		found := 0
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil || !isMessageKey(value) {
				return true
			}
			found++
			if got := T(BaselineLanguage, value); got == value {
				t.Errorf("dynamic text key %q in %s is not registered in the locale files", value, src)
			}
			return true
		})
		if found == 0 {
			t.Errorf("no dynamic text keys found in %s; check the verification scope", src)
		}
	}
}

func isMessageKey(s string) bool {
	for _, prefix := range []string{"Fmt_", "Hint_", "Label_", "Msg_", "Suffix_"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// stringConstValues collects the values of all string constants in a Go source
// file.
func stringConstValues(path string) (map[string]bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, value := range vs.Values {
				lit, ok := value.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				unquoted, err := strconv.Unquote(lit.Value)
				if err != nil {
					return nil, err
				}
				out[unquoted] = true
			}
		}
	}
	return out, nil
}
