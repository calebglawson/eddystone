package transcribe

import "testing"

func TestClean(t *testing.T) {
	prompt := "I'm reflecting on my week with DBT, ACT and mindfulness skills. Names that may come up are Wren and Tobias."
	cases := []struct {
		name string
		segs []string
		want string
	}{
		{"joins segments", []string{" I talked to my manager", " and felt tense."}, "I talked to my manager and felt tense."},
		{"drops a prompt echo", []string{" I felt tense.", " I'm reflecting on my week with DBT, ACT"}, "I felt tense."},
		{"keeps a short phrase that is also in the prompt", []string{" I'm reflecting on my week."}, "I'm reflecting on my week."},
		{"drops a segment repeating the one before", []string{" I couldn't sleep last night.", " I couldn't sleep last night."}, "I couldn't sleep last night."},
		{"keeps a repeated one-word segment", []string{" No.", " No."}, "No. No."},
		{"collapses a long phrase looped back to back", []string{" I kept thinking about what she said I kept thinking about what she said."}, "I kept thinking about what she said."},
		{"keeps a short emphatic repeat", []string{" I don't know, I don't know."}, "I don't know, I don't know."},
	}
	for _, c := range cases {
		if got := Clean(c.segs, prompt); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
