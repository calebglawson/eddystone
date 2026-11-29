// Package instruments holds validated questionnaires as data (defs/*.json):
// exact published items, keying and official scoring. Scores come only from
// here, never from the model.
package instruments

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	IPIPNEO120 = "ipip-neo-120"
	ACE        = "ace"
)

//go:embed defs/*.json
var defsFS embed.FS

type Option struct {
	Value int    `json:"value"`
	Label string `json:"label"`
	// Points is what the answer scores when it differs from Value, for forms that
	// give several answers the same score (AQ-10: both "agree" answers score 1).
	// Value stays unique so it can identify the answer. Server-side only.
	Points *int `json:"points,omitempty" tstype:"-"`
}

func (o Option) points() int {
	if o.Points != nil {
		return *o.Points
	}
	return o.Value
}

type Scale struct {
	Code    string   `json:"code"`
	Options []Option `json:"options"`
}

func (s Scale) bounds() (lo, hi int) {
	lo, hi = math.MaxInt, math.MinInt
	for _, o := range s.Options {
		lo, hi = min(lo, o.points()), max(hi, o.points())
	}
	return lo, hi
}

// public drops Points, which would reveal the keying.
func (s Scale) public() Scale {
	opts := make([]Option, len(s.Options))
	for i, o := range s.Options {
		opts[i] = Option{Value: o.Value, Label: o.Label}
	}
	return Scale{Code: s.Code, Options: opts}
}

type Item struct {
	ID       int    `json:"id"`
	Text     string `json:"text"`
	Scale    string `json:"scale"`
	Reverse  bool   `json:"reverse,omitempty"`
	Optional bool   `json:"optional,omitempty"`
	// Safety marks an item about self-harm: any answer above the scale's lowest
	// value sets Result.SafetyConcern, so the app shows crisis resources.
	Safety bool `json:"safety,omitempty"`
}

type Band struct {
	Min         float64 `json:"min"`
	Max         float64 `json:"max"`
	Label       string  `json:"label"`
	Description string  `json:"description,omitempty"`
}

// Reference is a published comparison point for a score: a cutoff, sample norms
// (mean and SD, for an approximate percentile), or both. It must cite its source.
type Reference struct {
	Cutoff      *float64 `json:"cutoff,omitempty"`       // scores at or above this cross it
	CutoffLabel string   `json:"cutoff_label,omitempty"` // what reaching the cutoff means
	Mean        *float64 `json:"mean,omitempty"`
	SD          *float64 `json:"sd,omitempty"`
	Sample      string   `json:"sample,omitempty"` // who the norms describe
	Citation    string   `json:"citation"`
	SourceURL   string   `json:"source_url,omitempty"`
}

type ScoreDef struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Method     string  `json:"method"`
	Items      []int   `json:"items"`
	Multiplier float64 `json:"multiplier,omitempty"`
	Parent     string  `json:"parent,omitempty"`
	Bands      []Band  `json:"bands,omitempty"`
	BandSource string  `json:"band_source,omitempty"`
	// Plain-language interpretation shown with results.
	Description string     `json:"description,omitempty"`
	HighMeans   string     `json:"high_means,omitempty"`
	LowMeans    string     `json:"low_means,omitempty"`
	Reference   *Reference `json:"reference,omitempty"`
}

type Definition struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Citation    string `json:"citation"`
	SourceURL   string `json:"source_url"`
	LicenseNote string `json:"license_note"`
	// NonCommercial marks terms that allow only non-commercial use.
	NonCommercial  bool       `json:"noncommercial,omitempty"`
	Instructions   string     `json:"instructions"`
	Timeframe      string     `json:"timeframe"`
	Note           string     `json:"note,omitempty"`
	About          string     `json:"about,omitempty"` // what the instrument measures, for the results page
	OptionalPrompt string     `json:"optional_prompt,omitempty"`
	CadenceDays    int        `json:"cadence_days"`
	Shuffle        bool       `json:"shuffle,omitempty"`
	AllowSkip      bool       `json:"allow_skip,omitempty"`
	RangeThirds    bool       `json:"range_thirds,omitempty"`
	Scales         []Scale    `json:"scales"`
	Items          []Item     `json:"items"`
	Scores         []ScoreDef `json:"scores"`
}

// methods are the published ways an instrument combines item values.
var methods = map[string]func(vals []float64) float64{
	"sum": func(v []float64) float64 {
		t := 0.0
		for _, x := range v {
			t += x
		}
		return t
	},
	"mean": func(v []float64) float64 {
		t := 0.0
		for _, x := range v {
			t += x
		}
		return t / float64(len(v))
	},
	// pair_product_mean multiplies consecutive pairs of items (a1, b1, a2, b2, ...)
	// and averages the products: the A-RSQ's concern × expectancy and the VLQ's
	// importance × consistency.
	"pair_product_mean": func(v []float64) float64 {
		t := 0.0
		for i := 0; i+1 < len(v); i += 2 {
			t += v[i] * v[i+1]
		}
		return t / float64(len(v)/2)
	},
}

type Registry struct {
	defs  map[string]*Definition
	order []string
}

// Load parses and validates every embedded definition, plus every *.json in
// extraDir when it is set; an invalid one fails startup with its file name.
func Load(extraDir string) (*Registry, error) {
	r := &Registry{defs: map[string]*Definition{}}
	if err := r.addFS(defsFS, "defs", "instruments/defs"); err != nil {
		return nil, err
	}
	if extraDir != "" {
		if err := r.addFS(os.DirFS(extraDir), ".", extraDir); err != nil {
			return nil, err
		}
	}
	sort.Strings(r.order)
	return r, nil
}

func (r *Registry) addFS(fsys fs.FS, dir, label string) error {
	paths, err := fs.Glob(fsys, path.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	for _, p := range paths {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		d, err := Parse(data)
		if err == nil && r.defs[d.Code] != nil {
			err = fmt.Errorf("duplicate code %q", d.Code)
		}
		if err != nil {
			return fmt.Errorf("%s/%s: %w", label, path.Base(p), err)
		}
		r.defs[d.Code] = d
		r.order = append(r.order, d.Code)
	}
	return nil
}

// Parse decodes and validates one definition.
func Parse(data []byte) (*Definition, error) {
	var d Definition
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	if d.Code == "" || d.Name == "" || d.Citation == "" || d.SourceURL == "" || d.LicenseNote == "" {
		return nil, errors.New("code, name, citation, source_url and license_note are required")
	}
	scales := map[string]Scale{}
	for _, s := range d.Scales {
		if len(s.Options) < 2 {
			return nil, fmt.Errorf("scale %q needs at least two options", s.Code)
		}
		seen := map[int]bool{}
		for _, o := range s.Options {
			if seen[o.Value] {
				return nil, fmt.Errorf("scale %q repeats value %d: give each answer its own value and use points for shared scores", s.Code, o.Value)
			}
			seen[o.Value] = true
		}
		scales[s.Code] = s
	}
	items := map[int]Item{}
	for _, it := range d.Items {
		if _, ok := scales[it.Scale]; !ok {
			return nil, fmt.Errorf("item %d uses unknown scale %q", it.ID, it.Scale)
		}
		if _, dup := items[it.ID]; dup || it.Text == "" {
			return nil, fmt.Errorf("item %d is duplicated or empty", it.ID)
		}
		items[it.ID] = it
	}
	for i := range d.Scores {
		s := &d.Scores[i]
		if _, ok := methods[s.Method]; !ok {
			return nil, fmt.Errorf("score %q has unknown method %q", s.Code, s.Method)
		}
		if s.Method == "pair_product_mean" && (len(s.Items)%2 != 0 || d.AllowSkip) {
			return nil, fmt.Errorf("score %q pairs items, so it needs an even number of them and no skipping", s.Code)
		}
		if s.Multiplier == 0 {
			s.Multiplier = 1
		}
		for _, id := range s.Items {
			if _, ok := items[id]; !ok {
				return nil, fmt.Errorf("score %q references missing item %d", s.Code, id)
			}
		}
		lo, hi := d.scoreRange(*s)
		for _, b := range s.Bands {
			if b.Min < lo || b.Max > hi || b.Min > b.Max {
				return nil, fmt.Errorf("score %q band %q (%g-%g) is outside its range %g-%g", s.Code, b.Label, b.Min, b.Max, lo, hi)
			}
		}
		if err := s.Reference.validate(lo, hi); err != nil {
			return nil, fmt.Errorf("score %q reference: %w", s.Code, err)
		}
	}
	return &d, nil
}

func (ref *Reference) validate(lo, hi float64) error {
	if ref == nil {
		return nil
	}
	if strings.TrimSpace(ref.Citation) == "" {
		return errors.New("needs a citation")
	}
	if ref.Cutoff == nil && ref.Mean == nil {
		return errors.New("needs a cutoff or a mean and SD")
	}
	if ref.Cutoff != nil && (*ref.Cutoff < lo || *ref.Cutoff > hi || ref.CutoffLabel == "") {
		return errors.New("cutoff must be inside the score range and have a cutoff_label")
	}
	if (ref.Mean == nil) != (ref.SD == nil) || (ref.SD != nil && *ref.SD <= 0) || (ref.Mean != nil && ref.Sample == "") {
		return errors.New("norms need a mean, a positive sd and a sample")
	}
	return nil
}

// Percentile places raw against the reference's sample norms, assuming they're
// normally distributed: an approximation, clamped to 1-99. ok is false without norms.
func (ref *Reference) Percentile(raw float64) (p int, ok bool) {
	if ref == nil || ref.Mean == nil || ref.SD == nil || *ref.SD <= 0 {
		return 0, false
	}
	cdf := 0.5 * (1 + math.Erf((raw-*ref.Mean)/(*ref.SD*math.Sqrt2)))
	return min(99, max(1, int(math.Round(cdf*100)))), true
}

func (r *Registry) Get(code string) (*Definition, bool) {
	d, ok := r.defs[code]
	return d, ok
}

func (r *Registry) All() []*Definition {
	out := make([]*Definition, len(r.order))
	for i, c := range r.order {
		out[i] = r.defs[c]
	}
	return out
}

func (d *Definition) scale(it Item) Scale {
	for _, s := range d.Scales {
		if s.Code == it.Scale {
			return s
		}
	}
	return Scale{}
}

func (d *Definition) item(id int) Item {
	for _, it := range d.Items {
		if it.ID == id {
			return it
		}
	}
	return Item{}
}

func (d *Definition) scoreRange(s ScoreDef) (lo, hi float64) {
	var los, his []float64
	for _, id := range s.Items {
		a, b := d.scale(d.item(id)).bounds()
		los, his = append(los, float64(a)), append(his, float64(b))
	}
	f := methods[s.Method]
	return f(los) * s.Multiplier, f(his) * s.Multiplier
}

// PublicItem is what a respondent sees; keying stays server-side.
type PublicItem struct {
	ID       int    `json:"id"`
	Text     string `json:"text"`
	Scale    string `json:"scale"`
	Optional bool   `json:"optional,omitempty"`
}

type Public struct {
	Code           string        `json:"code"`
	Name           string        `json:"name"`
	Citation       string        `json:"citation"`
	SourceURL      string        `json:"source_url"`
	LicenseNote    string        `json:"license_note"`
	Instructions   string        `json:"instructions"`
	Timeframe      string        `json:"timeframe"`
	Note           string        `json:"note,omitempty"`
	About          string        `json:"about,omitempty"`
	OptionalPrompt string        `json:"optional_prompt,omitempty"`
	AllowSkip      bool          `json:"allow_skip"`
	CadenceDays    int           `json:"cadence_days"`
	Scales         []Scale       `json:"scales"`
	Items          []PublicItem  `json:"items"`
	Scores         []PublicScore `json:"scores"`
}

// PublicScore describes a score's name, range and published bands, not which items feed it.
type PublicScore struct {
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	Parent      string     `json:"parent,omitempty"`
	Min         float64    `json:"min"`
	Max         float64    `json:"max"`
	Bands       []Band     `json:"bands,omitempty"`
	BandSource  string     `json:"band_source,omitempty"`
	Description string     `json:"description,omitempty"`
	HighMeans   string     `json:"high_means,omitempty"`
	LowMeans    string     `json:"low_means,omitempty"`
	Reference   *Reference `json:"reference,omitempty"`
}

// Public returns the questionnaire without keying. Instruments whose authors
// recommend mixed order get a fixed shuffle, the same on every visit.
func (d *Definition) Public() Public {
	items := make([]PublicItem, len(d.Items))
	for i, it := range d.Items {
		items[i] = PublicItem{ID: it.ID, Text: it.Text, Scale: it.Scale, Optional: it.Optional}
	}
	scales := make([]Scale, len(d.Scales))
	for i, s := range d.Scales {
		scales[i] = s.public()
	}
	if d.Shuffle {
		h := fnv.New64a()
		h.Write([]byte(d.Code))
		rng := rand.New(rand.NewPCG(h.Sum64(), 0))
		rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	}
	return Public{Code: d.Code, Name: d.Name, Citation: d.Citation, SourceURL: d.SourceURL, LicenseNote: d.LicenseNote,
		Instructions: d.Instructions, Timeframe: d.Timeframe, Note: d.Note, About: d.About, OptionalPrompt: d.OptionalPrompt,
		AllowSkip: d.AllowSkip, CadenceDays: d.CadenceDays, Scales: scales, Items: items, Scores: d.publicScores()}
}

func (d *Definition) publicScores() []PublicScore {
	out := make([]PublicScore, len(d.Scores))
	for i, s := range d.Scores {
		lo, hi := d.scoreRange(s)
		out[i] = PublicScore{Code: s.Code, Name: s.Name, Parent: s.Parent, Min: lo, Max: hi, Bands: s.Bands, BandSource: s.BandSource,
			Description: s.Description, HighMeans: s.HighMeans, LowMeans: s.LowMeans, Reference: s.Reference}
	}
	return out
}

type Scored struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Raw        float64 `json:"raw"`
	Min        float64 `json:"min"`
	Max        float64 `json:"max"`
	Band       string  `json:"band,omitempty"`
	BandSource string  `json:"band_source,omitempty"`
	Parent     string  `json:"parent,omitempty"`
}

type Result struct {
	Scores  []Scored `json:"scores"`
	Skipped int      `json:"skipped,omitempty"`
	// SafetyConcern is set when a Safety item was answered above its lowest value.
	SafetyConcern bool `json:"safety_concern,omitempty"`
}

// Score applies the instrument's published scoring. Every required item must
// be answered with one of its scale's values. A score with unanswered optional
// items is left out; with allow_skip, scores use the answered items.
func (d *Definition) Score(answers map[int]int) (Result, error) {
	for id := range answers {
		if d.item(id).ID == 0 {
			return Result{}, fmt.Errorf("unknown item %d", id)
		}
	}
	var res Result
	values := map[int]float64{}
	for _, it := range d.Items {
		a, ok := answers[it.ID]
		if !ok {
			if it.Optional || d.AllowSkip {
				res.Skipped++
				continue
			}
			return Result{}, fmt.Errorf("item %d is not answered", it.ID)
		}
		sc := d.scale(it)
		i := slices.IndexFunc(sc.Options, func(o Option) bool { return o.Value == a })
		if i < 0 {
			return Result{}, fmt.Errorf("answer %d is not an option for item %d", a, it.ID)
		}
		p := sc.Options[i].points()
		lo, hi := sc.bounds()
		if it.Safety && p > lo {
			res.SafetyConcern = true
		}
		v := float64(p)
		if it.Reverse {
			v = float64(lo + hi - p)
		}
		values[it.ID] = v
	}
	for _, s := range d.Scores {
		var vals []float64
		missing := false
		for _, id := range s.Items {
			if v, ok := values[id]; ok {
				vals = append(vals, v)
			} else {
				missing = true
			}
		}
		if len(vals) == 0 || missing && !d.AllowSkip {
			continue
		}
		raw := math.Round(methods[s.Method](vals)*s.Multiplier*100) / 100
		lo, hi := d.scoreRange(s)
		out := Scored{Code: s.Code, Name: s.Name, Raw: raw, Min: lo, Max: hi, Parent: s.Parent, BandSource: s.BandSource}
		for _, b := range s.Bands {
			if raw >= b.Min && raw <= b.Max {
				out.Band = b.Label
			}
		}
		if d.RangeThirds {
			out.Band, out.BandSource = thirds(raw, lo, hi), "thirds of the scale range, not population norms"
		}
		res.Scores = append(res.Scores, out)
	}
	return res, nil
}

func thirds(raw, lo, hi float64) string {
	third := (hi - lo) / 3
	switch {
	case raw < lo+third:
		return "low"
	case raw > hi-third:
		return "high"
	}
	return "middle"
}

// DefaultActive is the questionnaires the user does until they choose: a few
// short check-ins. Every other one, including any added later, starts off.
var DefaultActive = map[string]bool{"phq-9": true, "gad-7": true, "who-5": true}

// Background questionnaires describe who someone is rather than how things are
// changing. They are always on: there is nothing to switch, Eddy may offer them,
// and the Big Five's yearly retake still comes due.
var Background = map[string]bool{"ace": true, "ipip-neo-120": true}

// Active reports whether the user does a questionnaire, given their choices
// (see database.Store.MeasureChoices).
func Active(code string, choices map[string]bool) bool {
	if Background[code] {
		return true
	}
	if on, ok := choices[code]; ok {
		return on
	}
	return DefaultActive[code]
}

// Due reports whether an instrument should be taken again. Once-only
// instruments (cadence 0) are never due.
func (d *Definition) Due(last *time.Time, now time.Time) bool {
	if d.CadenceDays == 0 {
		return false
	}
	return last == nil || !now.Before(last.AddDate(0, 0, d.CadenceDays))
}
