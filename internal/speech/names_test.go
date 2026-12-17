package speech

import "testing"

func TestReplaceWords(t *testing.T) {
	words := map[string]string{"Aoife": "EE-fa", "Mary Ann": "MAIR-ee ANN", "Mary": "MAIR-ee", "Neeve": "Niamh"}
	for in, want := range map[string]string{
		"Aoife's sister is here.":   "EE-fa's sister is here.",
		"aoife, AOIFE and Aoifeson": "EE-fa, EE-fa and Aoifeson",
		"Mary Ann met Mary.":        "MAIR-ee ANN met MAIR-ee.",
		"I told Neeve.":             "I told Niamh.",
		"No names here.":            "No names here.",
	} {
		if got := ReplaceWords(in, words); got != want {
			t.Errorf("ReplaceWords(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSayAsKeys(t *testing.T) {
	for _, tc := range []struct{ name, sayAs, in, want string }{
		{"Siobhan Kelly", "shi-VAWN KEL-ee", "Siobhan Kelly and Kelly, then Siobhan.", "shi-VAWN KEL-ee and KEL-ee, then shi-VAWN."},
		{"Siobhan Kelly", "shi-VAWN", "Siobhan Kelly called Siobhan.", "shi-VAWN Kelly called shi-VAWN."},
		{"Mary Ann Byrne", "MAIR-ee-ann BURN", "Mary Ann Byrne met Mary.", "MAIR-ee-ann BURN met Mary."},
		{"Aoife", "EE-fa", "Aoife's here.", "EE-fa's here."},
	} {
		if got := ReplaceWords(tc.in, SayAsKeys(tc.name, tc.sayAs)); got != tc.want {
			t.Errorf("%s / %s: %q, want %q", tc.name, tc.sayAs, got, tc.want)
		}
	}
}

// Glossary terms match case exactly, as whole words: an acronym doesn't rewrite a
// word spelled the same in lowercase.
func TestReplaceTerms(t *testing.T) {
	terms := map[string]string{"QA": "Q A", "K8s": "kates", "PR": "pull request"}
	for in, want := range map[string]string{
		"QA signed off on K8s.":     "Q A signed off on kates.",
		"Qa and qa stay; QAS too.":  "Qa and qa stay; QAS too.",
		"Two PRs, one PR's review.": "Two pull requests, one pull request's review.",
		"QAs and K8ss; PRst stays.": "Q As and katess; PRst stays.",
	} {
		if got := ReplaceTerms(in, terms); got != want {
			t.Errorf("ReplaceTerms(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripSpeakerLabel(t *testing.T) {
	known := []string{"Priya Shah", "Sam"}
	for in, want := range map[string]string{
		" Jordan Reyes: Hundred percent. Yeah.": "Hundred percent. Yeah.",
		"Note to self: call the dentist":        "Note to self: call the dentist",
		"Okay: so here's the thing":             "Okay: so here's the thing",
		"Priya Shah: she said it first":         "Priya Shah: she said it first",
		"Sam Okafor: told me no":                "Sam Okafor: told me no",
		"I said: fine.":                         "I said: fine.",
	} {
		if got := StripSpeakerLabel(in, known); got != want {
			t.Errorf("StripSpeakerLabel(%q) = %q, want %q", in, got, want)
		}
	}
	if got := JoinAnd([]string{"Sam", "Alex", "Priya"}); got != "Sam, Alex and Priya" {
		t.Errorf("JoinAnd = %q", got)
	}
}

func TestFixHeard(t *testing.T) {
	heard := map[string]string{"Sea faces": "Cephas", "Brin": "Bryn"}
	cases := map[string]string{
		"I told Sea faces about it.":       "I told Cephas about it.",
		"I told seafaces about it.":        "I told Cephas about it.",
		"Sea-Faces's idea was good.":       "Cephas's idea was good.",
		"Brin called. Brinley didn't.":     "Bryn called. Brinley didn't.",
		"The sea faces east, by the way.":  "The Cephas east, by the way.",
		"Bri n is not loosened, too short": "Bri n is not loosened, too short",
	}
	for in, want := range cases {
		if got := FixHeard(in, heard); got != want {
			t.Errorf("FixHeard(%q) = %q, want %q", in, got, want)
		}
	}
}
