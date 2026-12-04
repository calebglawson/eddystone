package database

import (
	"strings"
	"time"
)

// feelingFamilies groups the feeling words notes use into a few basic families, to notice which
// rarely come up. Names not listed belong to no family.
var feelingFamilies = []struct {
	Family string
	Names  []string
}{
	{"anger", []string{"anger", "angry", "frustration", "frustrated", "irritation", "irritated", "resentment", "annoyance", "annoyed", "rage"}},
	{"sadness", []string{"sadness", "sad", "grief", "disappointment", "disappointed", "loneliness", "lonely", "hurt", "despair"}},
	{"fear", []string{"fear", "afraid", "anxiety", "anxious", "worry", "worried", "dread", "nervousness", "nervous", "panic", "overwhelm", "overwhelmed"}},
	{"guilt", []string{"guilt", "guilty", "regret", "remorse"}},
	{"shame", []string{"shame", "ashamed", "embarrassment", "embarrassed", "humiliation", "inadequacy"}},
	{"joy", []string{"joy", "happiness", "happy", "pride", "proud", "relief", "hope", "hopeful", "contentment", "gratitude", "calm", "excitement", "affirmed"}},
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
			counts[of[strings.ToLower(p.Name)]]++
		}
	}
	out := make([]FamilyCount, len(feelingFamilies))
	for i, f := range feelingFamilies {
		out[i] = FamilyCount{f.Family, counts[f.Family]}
	}
	return out
}
