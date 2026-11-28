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
