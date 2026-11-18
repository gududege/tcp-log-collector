package i18n

import (
	"fmt"
	"sort"
	"strings"
)

// validateCatalogs checks each language pack's key set and format placeholders
// against the English pack as the baseline. A validation failure does not block
// startup: the caller logs the errors, and text lookup still uses the fallback
// chain.
func validateCatalogs(r *registryState) []string {
	base := r.byCode[BaselineLanguage]
	if base == nil {
		return []string{fmt.Sprintf("missing baseline language pack %q; text fallback unavailable", BaselineLanguage)}
	}
	var errs []string
	if r.byCode[DefaultLanguage] == nil {
		errs = append(errs, fmt.Sprintf("missing default language pack %q", DefaultLanguage))
	}
	for _, lang := range r.languages {
		c := r.byCode[lang.Code]
		if c == nil {
			continue
		}
		if c.Label == "" {
			errs = append(errs, fmt.Sprintf("%s: label is empty", c.Code))
		}
		if c == base {
			continue
		}
		var missing, extra []string
		for key := range base.Texts {
			if _, ok := c.Texts[key]; !ok {
				missing = append(missing, key)
			}
		}
		for key := range c.Texts {
			if _, ok := base.Texts[key]; !ok {
				extra = append(extra, key)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)
		for _, key := range missing {
			errs = append(errs, fmt.Sprintf("%s: missing text %q (baseline %s)", c.Code, key, BaselineLanguage))
		}
		for _, key := range extra {
			errs = append(errs, fmt.Sprintf("%s: text %q not present in baseline %s", c.Code, key, BaselineLanguage))
		}
		for key, text := range c.Texts {
			want, ok := base.Texts[key]
			if !ok {
				continue
			}
			wantVerbs, gotVerbs := formatVerbs(want), formatVerbs(text)
			if !sameVerbs(wantVerbs, gotVerbs) {
				errs = append(errs, fmt.Sprintf("%s: format placeholders for text %q differ from baseline %s (%v vs %v)",
					c.Code, key, BaselineLanguage, wantVerbs, gotVerbs))
			}
		}
	}
	sort.Strings(errs)
	return errs
}

// formatVerbs extracts the sequence of fmt verbs from a text, ignoring literal
// %% and modifiers such as width, precision, and indexes, so the placeholders
// of the same key can be compared across languages.
func formatVerbs(text string) []string {
	var verbs []string
	for i := 0; i < len(text); {
		if text[i] != '%' {
			i++
			continue
		}
		j := i + 1
		if j >= len(text) {
			break
		}
		if text[j] == '%' {
			i = j + 1
			continue
		}
		for j < len(text) && isFormatFlag(text[j]) {
			j++
		}
		if j < len(text) && isFormatVerb(text[j]) {
			verbs = append(verbs, string(text[j]))
		}
		i = j + 1
	}
	return verbs
}

func isFormatFlag(b byte) bool {
	return strings.IndexByte("-+ #0.[ ]*0123456789", b) >= 0
}

func isFormatVerb(b byte) bool {
	return strings.IndexByte("vTtbcdoOxXUeEfFgGsqpw", b) >= 0
}

func sameVerbs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
