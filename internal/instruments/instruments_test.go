package instruments

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustLoad(t *testing.T) *Registry {
	t.Helper()
	r, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func score(t *testing.T, d *Definition, answers map[int]int) map[string]Scored {
	t.Helper()
	res, err := d.Score(answers)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Scored{}
	for _, s := range res.Scores {
		out[s.Code] = s
	}
	return out
}

func TestDefinitionsLoad(t *testing.T) {
	r := mustLoad(t)
	want := []string{"a-rsq", "aaq-ii", "ace", "cbi", "compact", "dbt-wccl", "ecr-r", "gad-7", "ipip-neo-120", "phq-9", "scs-sf", "who-5"}
	var got []string
	items := map[string]int{"phq-9": 9, "gad-7": 7, "who-5": 5, "cbi": 19, "aaq-ii": 7, "compact": 23, "ecr-r": 36, "dbt-wccl": 59, "ace": 10, "ipip-neo-120": 120, "scs-sf": 12, "a-rsq": 18}
	for _, d := range r.All() {
		got = append(got, d.Code)
		if len(d.Items) != items[d.Code] {
			t.Errorf("%s has %d items, want %d", d.Code, len(d.Items), items[d.Code])
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("instruments = %v", got)
	}

	for name, bad := range map[string]string{
		"dangling item": `{"code":"x","name":"x","citation":"c","source_url":"u","license_note":"l","scales":[{"code":"s","options":[{"value":0},{"value":1}]}],"items":[{"id":1,"text":"a","scale":"s"}],"scores":[{"code":"t","name":"t","method":"sum","items":[1,2]}]}`,
		"band outside":  `{"code":"x","name":"x","citation":"c","source_url":"u","license_note":"l","scales":[{"code":"s","options":[{"value":0},{"value":1}]}],"items":[{"id":1,"text":"a","scale":"s"}],"scores":[{"code":"t","name":"t","method":"sum","items":[1],"bands":[{"min":0,"max":5,"label":"x"}]}]}`,
		"bad method":    `{"code":"x","name":"x","citation":"c","source_url":"u","license_note":"l","scales":[{"code":"s","options":[{"value":0},{"value":1}]}],"items":[{"id":1,"text":"a","scale":"s"}],"scores":[{"code":"t","name":"t","method":"median","items":[1]}]}`,
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestScoring(t *testing.T) {
	r := mustLoad(t)
	get := func(c string) *Definition { d, _ := r.Get(c); return d }

	phq := map[int]int{1: 1, 2: 2, 3: 1, 4: 2, 5: 1, 6: 1, 7: 1, 8: 0, 9: 0} // 9 -> mild
	if s := score(t, get("phq-9"), phq)["total"]; s.Raw != 9 || s.Band != "Mild" || s.Max != 27 {
		t.Errorf("phq-9 = %+v", s)
	}
	if s := score(t, get("who-5"), map[int]int{1: 3, 2: 2, 3: 3, 4: 2, 5: 2})["percent"]; s.Raw != 48 || s.Band != "Below the cut-off for poor well-being" || s.Max != 100 {
		t.Errorf("who-5 = %+v", s)
	}

	// CBI: work item 13 ("enough energy for family and friends") is reverse-scored; client part skipped.
	cbi := map[int]int{1: 75, 2: 50, 3: 75, 4: 25, 5: 50, 6: 25, 7: 50, 8: 50, 9: 25, 10: 75, 11: 50, 12: 25, 13: 100}
	got := score(t, get("cbi"), cbi)
	if got["personal"].Raw != 50 || got["work"].Raw != 39.29 { // (50+50+25+75+50+25+0)/7
		t.Errorf("cbi = %+v", got)
	}
	if _, ok := got["client"]; ok {
		t.Error("client subscale should be omitted when skipped")
	}

	// ECR-R worked example from Fraley's scoring FAQ: anxiety 2.33, avoidance 2.17.
	chris := []int{1, 2, 2, 1, 3, 2, 2, 2, 1, 1, 6, 2, 2, 2, 3, 2, 5, 1, 2, 5, 2, 5, 2, 4, 2, 6, 6, 7, 7, 5, 6, 2, 6, 6, 6, 6}
	ecr := map[int]int{}
	for i, v := range chris {
		ecr[i+1] = v
	}
	got = score(t, get("ecr-r"), ecr)
	if got["anxiety"].Raw != 2.33 || got["avoidance"].Raw != 2.17 {
		t.Errorf("ecr-r = %+v", got)
	}

	// IPIP: all 5s -> forward items 5, reversed 1; N1 Anxiety is all forward (4 x 5 = 20, high).
	ipip, all5 := get("ipip-neo-120"), map[int]int{}
	for _, it := range ipip.Items {
		all5[it.ID] = 5
	}
	got = score(t, ipip, all5)
	if got["N1"].Raw != 20 || got["N1"].Band != "high" || got["N1"].Parent != "N" || len(got) != 35 {
		t.Errorf("ipip N1 = %+v (%d scores)", got["N1"], len(got))
	}

	// ACE allows skipping; the score counts answered yeses.
	if res, err := get("ace").Score(map[int]int{1: 1, 2: 0, 4: 1}); err != nil || res.Scores[0].Raw != 2 || res.Skipped != 7 {
		t.Errorf("ace = %+v, %v", res, err)
	}

	delete(phq, 9)
	if _, err := get("phq-9").Score(phq); err == nil {
		t.Error("missing required item should fail")
	}
	phq[9] = 4
	if _, err := get("phq-9").Score(phq); err == nil {
		t.Error("out-of-range answer should fail")
	}
}

func TestDue(t *testing.T) {
	r := mustLoad(t)
	phq, _ := r.Get("phq-9")
	ace, _ := r.Get("ace")
	now := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	recent, old := now.AddDate(0, 0, -3), now.AddDate(0, 0, -14)
	if !phq.Due(nil, now) || phq.Due(&recent, now) || !phq.Due(&old, now) {
		t.Error("phq-9 due logic")
	}
	if ace.Due(nil, now) {
		t.Error("once-only instruments are never due")
	}
}

func TestReferenceNeedsCitation(t *testing.T) {
	base := `{"code":"x","name":"X","citation":"c","source_url":"u","license_note":"l","instructions":"i","timeframe":"","cadence_days":7,
"scales":[{"code":"s","options":[{"value":0,"label":"No"},{"value":1,"label":"Yes"}]}],
"items":[{"id":1,"text":"a","scale":"s"},{"id":2,"text":"b","scale":"s"}],
"scores":[{"code":"t","name":"T","method":"sum","items":[1,2],"reference":%s}]}`
	cases := map[string]bool{
		`{"cutoff":1,"cutoff_label":"high","citation":"Someone 2020"}`:        true,
		`{"cutoff":1,"cutoff_label":"high","citation":""}`:                    false,
		`{"cutoff":5,"cutoff_label":"high","citation":"c"}`:                   false, // outside range
		`{"mean":1,"citation":"c","sample":"s"}`:                              false, // no sd
		`{"mean":1,"sd":0.5,"sample":"500 adults","citation":"Someone 2020"}`: true,
	}
	for ref, ok := range cases {
		_, err := Parse([]byte(fmt.Sprintf(base, ref)))
		if (err == nil) != ok {
			t.Errorf("%s: err = %v", ref, err)
		}
	}
}

func TestActive(t *testing.T) {
	choices := map[string]bool{"who-5": false, "cbi": true, "ace": false}
	// Background questionnaires stay on even with a stored "off".
	for code, want := range map[string]bool{"phq-9": true, "who-5": false, "cbi": true, "ace": true, "ipip-neo-120": true, "a-rsq": false} {
		if got := Active(code, choices); got != want {
			t.Errorf("Active(%s) = %v, want %v", code, got, want)
		}
	}
}

// Hand-scored answers for the questionnaires added from their published scoring keys.
func TestNewQuestionnaireScoring(t *testing.T) {
	r := mustLoad(t)
	scs, _ := r.Get("scs-sf")
	all := func(n, v int) map[int]int {
		m := map[int]int{}
		for i := 1; i <= n; i++ {
			m[i] = v
		}
		return m
	}
	// All 5s: six positive items stay 5, six negative items reverse to 1 -> (30+6)/12 = 3.
	if got := score(t, scs, all(12, 5))["total"]; got.Raw != 3 || got.Band != "Moderate" {
		t.Errorf("scs-sf all 5s = %+v", got)
	}
	// Kind answers: positive items 5, negative items 1 (reversed to 5) -> 5, High.
	kind := map[int]int{}
	for i := 1; i <= 12; i++ {
		kind[i] = 5
	}
	for _, i := range []int{1, 4, 8, 9, 11, 12} {
		kind[i] = 1
	}
	if got := score(t, scs, kind)["total"]; got.Raw != 5 || got.Band != "High" {
		t.Errorf("scs-sf kind answers = %+v", got)
	}

	// A-RSQ: concern × (7 - expectancy) per situation, averaged. The sheet's example: 5 and 2 -> 25.
	arsq, _ := r.Get("a-rsq")
	ex := map[int]int{}
	for i := 1; i <= 18; i += 2 {
		ex[i], ex[i+1] = 1, 6 // unconcerned, acceptance very likely -> 1 × 1
	}
	ex[1], ex[2] = 5, 2 // the sheet's worked example for situation 1
	if got := score(t, arsq, ex)["total"]; got.Raw != 3.67 || got.Band != "Low" || got.Min != 1 || got.Max != 36 {
		t.Errorf("a-rsq example = %+v, want (25+8)/9 = 3.67, Low", got)
	}
}

// PHQ-9 item 9 asks about self-harm: any answer above "not at all" flags the result.
func TestSafetyItemFlagsConcern(t *testing.T) {
	phq, _ := mustLoad(t).Get("phq-9")
	answers := map[int]int{}
	for i := 1; i <= 9; i++ {
		answers[i] = 0
	}
	if res, err := phq.Score(answers); err != nil || res.SafetyConcern {
		t.Fatalf("all zeros: concern %v, err %v", res.SafetyConcern, err)
	}
	answers[9] = 1
	if res, err := phq.Score(answers); err != nil || !res.SafetyConcern {
		t.Fatalf("item 9 = 1: concern %v, err %v", res.SafetyConcern, err)
	}
}

// Definitions in an extra directory load next to the bundled ones; a clash fails.
func TestLoadExtraDir(t *testing.T) {
	dir := t.TempDir()
	def := `{"code":"mine","name":"Mine","citation":"c","source_url":"u","license_note":"l","cadence_days":7,"scales":[{"code":"s","options":[{"value":0},{"value":1}]}],"items":[{"id":1,"text":"a","scale":"s"}],"scores":[{"code":"t","name":"t","method":"sum","items":[1]}]}`
	if err := os.WriteFile(filepath.Join(dir, "mine.json"), []byte(def), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("mine"); !ok {
		t.Error("extra definition not loaded")
	}
	clash := strings.Replace(def, `"code":"mine"`, `"code":"phq-9"`, 1)
	if err := os.WriteFile(filepath.Join(dir, "clash.json"), []byte(clash), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "duplicate code") {
		t.Errorf("clash: err = %v", err)
	}
}

// Answers keep unique values; points let several of them score the same, the way
// AQ-10 and the ASRS screener count any "agree" or shaded box as 1. The respondent
// never sees the points.
func TestOptionPoints(t *testing.T) {
	def := `{"code":"p","name":"P","citation":"c","source_url":"u","license_note":"l","cadence_days":0,
	"scales":[{"code":"agree","options":[{"value":1,"label":"Definitely agree","points":1},{"value":2,"label":"Slightly agree","points":1},{"value":3,"label":"Slightly disagree","points":0},{"value":4,"label":"Definitely disagree","points":0}]}],
	"items":[{"id":1,"text":"a","scale":"agree"},{"id":2,"text":"b","scale":"agree","reverse":true}],
	"scores":[{"code":"t","name":"t","method":"sum","items":[1,2],"reference":{"cutoff":2,"cutoff_label":"both","citation":"c"}}]}`
	d, err := Parse([]byte(def))
	if err != nil {
		t.Fatal(err)
	}
	for answers, want := range map[[2]int]float64{{1, 4}: 2, {2, 3}: 2, {3, 1}: 0, {2, 2}: 1} {
		got := score(t, d, map[int]int{1: answers[0], 2: answers[1]})["t"]
		if got.Raw != want || got.Min != 0 || got.Max != 2 {
			t.Errorf("answers %v: %+v, want raw %g in 0-2", answers, got, want)
		}
	}
	if d.Public().Scales[0].Options[1].Points != nil {
		t.Error("public scales expose points")
	}
	dup := strings.Replace(def, `{"value":2,`, `{"value":1,`, 1)
	if _, err := Parse([]byte(dup)); err == nil || !strings.Contains(err.Error(), "repeats value") {
		t.Errorf("duplicate value: err = %v", err)
	}
}
