package database

import (
	"encoding/json"
	"fmt"

	"eddystone/internal/instruments"
)

// Typed jsonb columns. Each scans from the stored JSON, so callers never unmarshal by hand.

// Scores is a questionnaire result as stored. It marshals as the embedded instruments.Result.
type Scores struct {
	instruments.Result `tstype:",extends"`
}

func (s *Scores) Scan(src any) error { return scanJSON(src, &s.Result) }

// Feeling is one feeling a session note names, with its intensity on a 0-10 scale
// (see the note schema in internal/assistant/claude.go).
type Feeling struct {
	Name      string `json:"name"`
	About     string `json:"about"` // who or what it was about, or ""
	Intensity int    `json:"intensity"`
	// Rated: the user gave the number; otherwise it's estimated from their words.
	// Notes from before v0.7.0 have no flag and read as estimated.
	Rated bool `json:"rated"`
}

type Feelings []Feeling

func (f *Feelings) Scan(src any) error { return scanJSON(src, (*[]Feeling)(f)) }

// KeyMoment is a short quote from a transcript worth remembering.
type KeyMoment struct {
	Speaker string `json:"speaker"`
	Quote   string `json:"quote"`
	Why     string `json:"why"`
}

// Digest is a document's summary, written once when it is imported.
type Digest struct {
	SummaryMd          string      `json:"summary_md"`
	Themes             []string    `json:"themes"`
	Insights           []string    `json:"insights"`
	Homework           []string    `json:"homework"`
	KeyMoments         []KeyMoment `json:"key_moments"`
	ProfileSuggestions []string    `json:"profile_suggestions"`
}

func (d *Digest) Scan(src any) error { return scanJSON(src, d) }

func scanJSON(src, dst any) error {
	switch v := src.(type) {
	case []byte:
		return json.Unmarshal(v, dst)
	case string:
		return json.Unmarshal([]byte(v), dst)
	}
	return fmt.Errorf("jsonb: cannot scan %T", src)
}
