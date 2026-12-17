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
	return replaceWords(text, words, true)
}

// ReplaceTerms is ReplaceWords matching case exactly, for glossary terms: "QA" is
// respelled, "Qa" is not. A term's plural ("QAs") is respelled with an "s".
func ReplaceTerms(text string, terms map[string]string) string {
	return replaceWords(text, terms, false)
}

func replaceWords(text string, words map[string]string, fold bool) string {
	norm := func(s string) string { return s }
	if fold {
		norm = strings.ToLower
	}
	keys := make([]string, 0, len(words))
	spoken := make(map[string]string, len(words))
	for k, v := range words {
		k = strings.TrimSpace(k)
		if k == "" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, regexp.QuoteMeta(k))
		spoken[norm(k)] = v
	}
	if len(keys) == 0 {
		return text
	}
	// Longest first, so "Mary Ann" wins over "Mary".
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	flags := ""
	if fold {
		flags = "(?i)"
	}
	re := regexp.MustCompile(flags + strings.Join(keys, "|"))
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(text, -1) {
		end, plural := m[1], ""
		// A glossary term also matches its plural: "MRs" says the "MR" respelling plus "s".
		if !fold && end < len(text) && text[end] == 's' && boundary(text, end+1, false) {
			end, plural = end+1, "s"
		}
		if m[0] < last || !boundary(text, m[0], true) || !boundary(text, end, false) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(spoken[norm(text[m[0]:m[1]])])
		b.WriteString(plural)
		last = end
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

// JoinAnd lists names in a sentence: "Sam", "Sam and Alex", "Sam, Alex and Priya".
func JoinAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// speakerLabel is two or three capitalized words and a colon at the very start.
var speakerLabel = regexp.MustCompile(`^(\p{Lu}[\p{L}'’.-]*(?: \p{Lu}[\p{L}'’.-]*){1,2}):\s+`)

// StripSpeakerLabel drops a "Firstname Lastname: " label whisper sometimes invents at
// the start of dictation, as if transcribing a script. A label using a word of a known
// name is kept: the user may have said it.
func StripSpeakerLabel(text string, known []string) string {
	text = strings.TrimSpace(text)
	m := speakerLabel.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	for _, w := range strings.Fields(m[1]) {
		for _, k := range known {
			for _, kw := range strings.Fields(k) {
				if strings.EqualFold(w, kw) {
					return text
				}
			}
		}
	}
	return text[len(m[0]):]
}

// minLooseLetters is the shortest misheard form matched across spaces and hyphens:
// shorter ones would catch ordinary word pairs.
const minLooseLetters = 5

// FixHeard is ReplaceWords for dictation's misheard forms, also matching a form
// written with its words run together or split: a saved "Sea faces" fixes
// "Seafaces" and "sea-faces" too.
func FixHeard(text string, heard map[string]string) string {
	keys := make([]string, 0, len(heard))
	for k, v := range heard {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		re := looseWord(k)
		var b strings.Builder
		last := 0
		for _, m := range re.FindAllStringIndex(text, -1) {
			if m[0] < last || !boundary(text, m[0], true) || !boundary(text, m[1], false) {
				continue
			}
			b.WriteString(text[last:m[0]])
			b.WriteString(heard[k])
			last = m[1]
		}
		b.WriteString(text[last:])
		text = b.String()
	}
	return text
}

// looseWord matches w case-insensitively, allowing a space or hyphen between any
// two of its letters when it has at least minLooseLetters.
func looseWord(w string) *regexp.Regexp {
	var letters []string
	for _, r := range w {
		if r != ' ' && r != '-' {
			letters = append(letters, regexp.QuoteMeta(string(r)))
		}
	}
	if len(letters) < minLooseLetters {
		return regexp.MustCompile(`(?i)` + regexp.QuoteMeta(strings.TrimSpace(w)))
	}
	return regexp.MustCompile(`(?i)` + strings.Join(letters, `[ -]?`))
}
