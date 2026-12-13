package database

import (
	"strings"
	"time"
)

// feelingForms maps other word forms of a feeling to the one name it's counted under, so
// "anxious" and "anxiety" are one feeling. Notes keep the word as written; this applies on read.
var feelingForms = map[string]string{
	"angry": "anger", "frustrated": "frustration", "irritated": "irritation", "annoyed": "annoyance", "resentful": "resentment",
	"sad": "sadness", "disappointed": "disappointment", "lonely": "loneliness", "despairing": "despair",
	"afraid": "fear", "scared": "fear", "fearful": "fear", "anxious": "anxiety", "worried": "worry", "nervous": "nervousness",
	"panicked": "panic", "overwhelmed": "overwhelm", "dreading": "dread",
	"guilty": "guilt", "regretful": "regret", "remorseful": "remorse",
	"ashamed": "shame", "embarrassed": "embarrassment", "humiliated": "humiliation", "inadequate": "inadequacy",
	"happy": "happiness", "joyful": "joy", "proud": "pride", "relieved": "relief", "hopeful": "hope", "content": "contentment",
	"grateful": "gratitude", "thankful": "gratitude", "excited": "excitement", "calmness": "calm",
	"confused": "confusion", "exhausted": "exhaustion", "tired": "tiredness", "stressed": "stress", "insecure": "insecurity",
	"hopeless": "hopelessness", "jealous": "jealousy", "envious": "envy", "curious": "curiosity", "disgusted": "disgust",
	"uneasy": "unease", "lonesome": "loneliness", "bored": "boredom",
}

// CanonicalFeeling is the name a feeling word is counted under: lowercased, trimmed, and
// mapped from another word form ("anxious") to its noun ("anxiety") when one is known.
func CanonicalFeeling(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if c, ok := feelingForms[n]; ok {
		return c
	}
	return n
}

// feelingFamilies groups canonical feeling names into a few basic families, to notice which
// rarely come up. Names not listed belong to no family.
var feelingFamilies = []struct {
	Family string
	Names  []string
}{
	{"anger", []string{"anger", "frustration", "irritation", "resentment", "annoyance", "rage"}},
	{"sadness", []string{"sadness", "grief", "disappointment", "loneliness", "hurt", "despair"}},
	{"fear", []string{"fear", "anxiety", "worry", "dread", "nervousness", "panic", "overwhelm"}},
	{"guilt", []string{"guilt", "regret", "remorse"}},
	{"shame", []string{"shame", "embarrassment", "humiliation", "inadequacy"}},
	{"joy", []string{"joy", "happiness", "pride", "relief", "hope", "contentment", "gratitude", "calm", "excitement", "affirmed"}},
}

// FamilyCount is how many times a feeling family came up in a period.
type FamilyCount struct {
	Family string `json:"family"`
	Count  int    `json:"count"`
}

// FeelingFamilies counts each basic family among feelings since a time, in fixed order (zeros included).
func FeelingFamilies(points []FeelingPoint, since time.Time) []FamilyCount {
	of := map[string]string{}
	for _, f := range feelingFamilies {
		for _, n := range f.Names {
			of[n] = f.Family
		}
	}
	counts := map[string]int{}
	for _, p := range points {
		if !p.Date.Before(since) {
			counts[of[CanonicalFeeling(p.Name)]]++
		}
	}
	out := make([]FamilyCount, len(feelingFamilies))
	for i, f := range feelingFamilies {
		out[i] = FamilyCount{f.Family, counts[f.Family]}
	}
	return out
}
