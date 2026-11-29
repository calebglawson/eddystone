package speech

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ReplaceWords swaps each whole-word, case-insensitive occurrence of a key of
// words for its value, longest key first. It respells names for the voice
// ("Aoife's" -> "EE-fa's") and fixes names dictation mishears.
func ReplaceWords(text string, words map[string]string) string {
	keys := make([]string, 0, len(words))
	lower := make(map[string]string, len(words))
	for k, v := range words {
		k = strings.TrimSpace(k)
		if k == "" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, regexp.QuoteMeta(k))
		lower[strings.ToLower(k)] = v
	}
	if len(keys) == 0 {
		return text
	}
	// Longest first, so "Mary Ann" wins over "Mary".
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	re := regexp.MustCompile(`(?i)` + strings.Join(keys, "|"))
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(text, -1) {
		if !boundary(text, m[0], true) || !boundary(text, m[1], false) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(lower[strings.ToLower(text[m[0]:m[1]])])
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// boundary reports whether the rune before (or at) i is not part of a word.
func boundary(s string, i int, before bool) bool {
	var r rune
	if before {
		if i == 0 {
			return true
		}
		r, _ = utf8.DecodeLastRuneInString(s[:i])
	} else {
		if i == len(s) {
			return true
		}
		r, _ = utf8.DecodeRuneInString(s[i:])
	}
	return !unicode.IsLetter(r) && !unicode.IsNumber(r)
}

// SayAsKeys maps a name and its words to a sounds-like respelling for
// ReplaceWords. A respelling with one word per name word respells each word
// wherever it appears; a one-word respelling of a longer name is the first
// name's, so the full name keeps its other words. Any other shape respells only
// the full name.
func SayAsKeys(name, sayAs string) map[string]string {
	name, sayAs = strings.TrimSpace(name), strings.TrimSpace(sayAs)
	if name == "" || sayAs == "" {
		return nil
	}
	w, s := strings.Fields(name), strings.Fields(sayAs)
	keys := map[string]string{name: sayAs}
	switch {
	case len(w) > 1 && len(s) == len(w):
		for i := range w {
			keys[w[i]] = s[i]
		}
	case len(w) > 1 && len(s) == 1:
		keys[w[0]] = s[0]
		keys[name] = strings.Join(append([]string{s[0]}, w[1:]...), " ")
	}
	return keys
}
