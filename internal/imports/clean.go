package imports

import (
	"regexp"
	"strings"
)

var (
	artifactRe = regexp.MustCompile(`(?i)\[[a-z_ ]+\]|\((?:music|applause|laughter|laughs|silence|inaudible|background noise|crosstalk)\)`)
	fillerRe   = regexp.MustCompile(`(?i)(^|[\s,])(?:mm-hmm|uh-huh|um+|uh+|erm|er|hmm+|mm+)(?:[,.]|\b)`)
	spaceRe    = regexp.MustCompile(`\s+`)
	spacePunct = regexp.MustCompile(`\s+([,.!?;:])`)
	leadPunct  = regexp.MustCompile(`^[,.;:\s]+`)
)

// backchannels are one-word acknowledgements that carry no content between
// another speaker's turns. "No" and "yes" are left out: they often answer something.
var backchannels = map[string]bool{"yeah": true, "right": true, "okay": true, "ok": true, "sure": true, "mhm": true, "i see": true, "got it": true, "uh huh": true}

// Clean drops spoken filler, stutter repeats, Whisper artifacts and
// backchannel turns, then re-merges turns left adjacent. Meaning is unchanged.
func Clean(turns []Turn) []Turn {
	var kept []Turn
	for i, t := range turns {
		t.Text = cleanText(t.Text)
		if t.Text == "" {
			continue
		}
		key := strings.Trim(strings.ToLower(strings.ReplaceAll(t.Text, "-", " ")), ".,!? ")
		between := i > 0 && i < len(turns)-1 && turns[i-1].Speaker == turns[i+1].Speaker && turns[i-1].Speaker != t.Speaker
		if backchannels[key] && between {
			continue
		}
		kept = append(kept, t)
	}
	return merge(kept)
}

func cleanText(s string) string {
	s = artifactRe.ReplaceAllString(s, " ")
	for prev := ""; prev != s; {
		prev = s
		s = fillerRe.ReplaceAllString(s, "$1")
	}
	s = dedupeWords(s)
	s = spaceRe.ReplaceAllString(s, " ")
	s = spacePunct.ReplaceAllString(s, "$1")
	s = leadPunct.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// dedupeWords collapses immediate word repeats: "I I I think" -> "I think".
func dedupeWords(s string) string {
	words := strings.Fields(s)
	var out []string
	for _, w := range words {
		if n := len(out); n > 0 && strings.EqualFold(strings.Trim(out[n-1], ",."), strings.Trim(w, ",.")) && !strings.ContainsAny(out[n-1], ".!?") {
			out[n-1] = w
			continue
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

func wordCount(turns []Turn) int {
	n := 0
	for _, t := range turns {
		n += len(strings.Fields(t.Text))
	}
	return n
}
