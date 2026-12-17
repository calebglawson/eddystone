package transcribe

import (
	"strings"
	"unicode"
)

// Whisper's confidence fields don't separate invented text from speech: on mumble
// it echoed its prompt with no_speech_prob 0 and word probabilities near 1. So
// Clean removes only text the audio can't have produced, by its shape.

// minEchoWords is the shortest run of prompt words treated as an echo of the
// prompt; a person may well say "I'm reflecting on my week".
const minEchoWords = 6

// minLoopWords is the shortest phrase whose immediate exact repeat is treated as
// Whisper looping; people repeat shorter phrases for emphasis ("I don't know, I don't know").
const minLoopWords = 5

// Clean joins Whisper's segments, dropping a segment that repeats the prompt or
// the segment before it, and collapsing a long phrase repeated back to back.
func Clean(segments []string, prompt string) string {
	promptWords := words(prompt)
	var kept []string
	prev := ""
	for _, s := range segments {
		s = strings.TrimSpace(s)
		key := strings.Join(words(s), " ")
		if key == "" || key == prev && len(words(s)) > 1 || echoes(words(s), promptWords) {
			continue
		}
		prev = key
		kept = append(kept, s)
	}
	return collapseLoops(strings.Join(kept, " "))
}

// words lowercases s and splits it into words without punctuation.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '\''
	})
}

// echoes reports whether w, at least minEchoWords long, appears word for word in prompt.
func echoes(w, prompt []string) bool {
	if len(w) < minEchoWords {
		return false
	}
	for i := 0; i+len(w) <= len(prompt); i++ {
		if equal(prompt[i:i+len(w)], w) {
			return true
		}
	}
	return false
}

func equal(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

// collapseLoops removes the second copy of any run of at least minLoopWords
// words that is immediately repeated, comparing words without case or punctuation.
func collapseLoops(s string) string {
	fields := strings.Fields(s)
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = strings.Join(words(f), "")
	}
	for i := 0; i < len(fields); i++ {
		for n := (len(fields) - i) / 2; n >= minLoopWords; n-- {
			if equal(keys[i:i+n], keys[i+n:i+2*n]) {
				// Keep the second copy's last word, which carries the sentence's punctuation.
				fields = append(fields[:i+n-1], fields[i+2*n-1:]...)
				keys = append(keys[:i+n-1], keys[i+2*n-1:]...)
				i--
				break
			}
		}
	}
	return strings.Join(fields, " ")
}
