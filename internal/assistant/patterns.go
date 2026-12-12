package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"eddystone/internal/database"
)

const (
	patternMonths    = 12
	patternMaxMonths = 36
	patternTopN      = 5
)

type tally struct {
	name         string
	n, sum, rate int
}

func (t tally) String() string {
	s := fmt.Sprintf("%s %d× avg %.1f", t.name, t.n, float64(t.sum)/float64(t.n))
	if t.rate > 0 {
		s += fmt.Sprintf(" (%d rated by them)", t.rate)
	}
	return s
}

// top is the n biggest tallies by count, then name.
func top(m map[string]*tally, n int) []string {
	ts := slices.Collect(maps.Values(m))
	slices.SortFunc(ts, func(a, b *tally) int {
		return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.name, b.name))
	})
	var out []string
	for _, t := range ts[:min(n, len(ts))] {
		out = append(out, t.String())
	}
	return out
}

// getPatterns is the Insights page's view for Eddy: feelings from session notes month by
// month, optionally about one person or one feeling, and the top themes by quarter.
func (s *Service) getPatterns(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		PersonID *int64 `json:"person_id"`
		Feeling  string `json:"feeling"`
		Months   int    `json:"months"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if in.Months <= 0 {
		in.Months = patternMonths
	}
	in.Months = min(in.Months, patternMaxMonths)
	in.Feeling = strings.ToLower(strings.TrimSpace(in.Feeling))
	people, err := s.store.People(ctx)
	if err != nil {
		return "", err
	}
	var who *database.Person
	if in.PersonID != nil {
		i := slices.IndexFunc(people, func(p database.Person) bool { return p.ID == *in.PersonID })
		if i < 0 {
			return "", fmt.Errorf("no person with id %d", *in.PersonID)
		}
		who = &people[i]
	}
	points, err := s.store.Feelings(ctx)
	if err != nil {
		return "", err
	}
	loc := s.store.Location(ctx)
	now := time.Now().In(loc)
	from := time.Date(now.Year(), now.Month()-time.Month(in.Months-1), 1, 0, 0, 0, 0, loc)

	type month struct{ feelings, about map[string]*tally }
	byMonth := map[string]*month{}
	add := func(m map[string]*tally, name string, p database.FeelingPoint) {
		t, ok := m[name]
		if !ok {
			t = &tally{name: name}
			m[name] = t
		}
		t.n++
		t.sum += p.Intensity
		if p.Rated {
			t.rate++
		}
	}
	for _, p := range points {
		if p.Date.Before(from) || in.Feeling != "" && !strings.Contains(p.Name, in.Feeling) {
			continue
		}
		about := ""
		if per := database.MatchPerson(people, p.About); per != nil {
			about = per.Name
		}
		if who != nil && about != who.Name {
			continue
		}
		key := p.Date.In(loc).Format("2006-01")
		m, ok := byMonth[key]
		if !ok {
			m = &month{map[string]*tally{}, map[string]*tally{}}
			byMonth[key] = m
		}
		add(m.feelings, p.Name, p)
		if about == "" {
			about = strings.ToLower(strings.TrimSpace(p.About))
		}
		if about != "" && who == nil {
			add(m.about, about, p)
		}
	}

	emit(Event{Type: "tool", Text: "Looked at your patterns"})
	var b strings.Builder
	scope := ""
	if who != nil {
		scope += " about " + who.Name
	}
	if in.Feeling != "" {
		scope += fmt.Sprintf(" matching %q", in.Feeling)
	}
	fmt.Fprintf(&b, "Feelings%s by month, from session notes since %s: intensity 0-10, estimated from their words unless rated by them.\n", scope, from.Format("2006-01"))
	if len(byMonth) == 0 {
		b.WriteString("None recorded.\n")
	}
	for _, key := range slices.Backward(slices.Sorted(maps.Keys(byMonth))) {
		m := byMonth[key]
		fmt.Fprintf(&b, "- %s: %s", key, strings.Join(top(m.feelings, patternTopN), "; "))
		if len(m.about) > 0 {
			fmt.Fprintf(&b, ". About: %s", strings.Join(top(m.about, 3), "; "))
		}
		b.WriteString("\n")
	}
	if who != nil || in.Feeling != "" {
		return b.String(), nil
	}

	themes, err := s.store.ThemeCounts(ctx, 50)
	if err != nil {
		return "", err
	}
	quarters := map[string]map[string]int{}
	for _, th := range themes {
		for m, n := range th.ByMonth {
			t, err := time.ParseInLocation("2006-01", m, loc)
			if err != nil || t.Before(from) {
				continue
			}
			q := fmt.Sprintf("%d Q%d", t.Year(), (int(t.Month())+2)/3)
			if quarters[q] == nil {
				quarters[q] = map[string]int{}
			}
			quarters[q][th.Theme] += n
		}
	}
	if len(quarters) > 0 {
		b.WriteString("Top themes by quarter (sessions and imports that named each):\n")
	}
	for _, q := range slices.Backward(slices.Sorted(maps.Keys(quarters))) {
		names := slices.SortedFunc(maps.Keys(quarters[q]), func(a, c string) int {
			return cmp.Or(cmp.Compare(quarters[q][c], quarters[q][a]), cmp.Compare(a, c))
		})
		var parts []string
		for _, name := range names[:min(patternTopN, len(names))] {
			parts = append(parts, fmt.Sprintf("%s %d", name, quarters[q][name]))
		}
		fmt.Fprintf(&b, "- %s: %s\n", q, strings.Join(parts, ", "))
	}
	return b.String(), nil
}
