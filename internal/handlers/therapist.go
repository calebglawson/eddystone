package handlers

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"eddystone/internal/database"
)

// summaryParts are the sections a therapist summary can hold. The first four are on by default;
// memory, people and measures are added only when asked for.
var summaryParts = []string{"notes", "commitments", "therapy", "feelings", "memory", "people", "measures"}

// summaryData is what a therapist summary is written from, already limited to its date range.
type summaryData struct {
	From, To    database.Day
	Name        string
	Notes       []database.NoteWithSession
	Commitments []database.Commitment
	Practices   map[int64][]database.Practice
	Therapy     []database.TherapyItem
	Feelings    []database.FeelingPoint // the user's own ratings only
	Memory      string
	People      []database.Person
	Measures    []database.QuestionnaireResponse
	Loc         *time.Location
}

// therapistSummary writes the summary as Markdown: session notes (never transcripts), commitments
// with times practiced, the bring-to-therapy list, self-rated feelings, and whatever else include names.
func therapistSummary(d summaryData, include map[string]bool) string {
	var b strings.Builder
	day := func(t time.Time) string { return t.In(d.Loc).Format("Jan 2, 2006") }
	title := "Reflection summary"
	if d.Name != "" {
		title += " for " + d.Name
	}
	fmt.Fprintf(&b, "# %s\n\n%s to %s. Written from Eddystone, a reflection journal; the session notes are summaries an AI wrote after each session, not a clinical record.\n\n",
		title, day(d.From.Time), day(d.To.Time))

	if include["therapy"] {
		b.WriteString("## To bring to therapy\n\n")
		if len(d.Therapy) == 0 {
			b.WriteString("Nothing on the list.\n\n")
		}
		for _, t := range d.Therapy {
			fmt.Fprintf(&b, "- %s (added %s)\n", oneLine(t.BodyMd), day(t.CreatedAt))
		}
		if len(d.Therapy) > 0 {
			b.WriteString("\n")
		}
	}
	if include["notes"] {
		b.WriteString("## Sessions\n\n")
		if len(d.Notes) == 0 {
			b.WriteString("No sessions with notes in this period.\n\n")
		}
		for _, n := range d.Notes {
			fmt.Fprintf(&b, "### %s: %s\n\n%s\n\n", day(n.StartedAt), cmp.Or(n.Title, "Session"), strings.TrimSpace(n.SummaryMd))
			if len(n.Themes) > 0 {
				fmt.Fprintf(&b, "Themes: %s\n\n", strings.Join(n.Themes, ", "))
			}
		}
	}
	if include["commitments"] {
		b.WriteString("## Things tried\n\n")
		if len(d.Commitments) == 0 {
			b.WriteString("None in this period.\n\n")
		}
		for _, c := range d.Commitments {
			fmt.Fprintf(&b, "- **%s** (%s)", oneLine(c.Description), c.Status)
			if c.OutcomeMd != nil && *c.OutcomeMd != "" {
				fmt.Fprintf(&b, ": %s", oneLine(*c.OutcomeMd))
			}
			if c.Helpfulness != nil {
				fmt.Fprintf(&b, " Helpfulness %d/5.", *c.Helpfulness)
			}
			b.WriteString("\n")
			done := d.Practices[c.ID]
			if len(done) > 0 || c.TargetTimes != nil {
				count := fmt.Sprint(len(done))
				if c.TargetTimes != nil {
					count += fmt.Sprintf(" of %d", *c.TargetTimes)
				}
				fmt.Fprintf(&b, "  - Practised %s times\n", count)
			}
			for _, r := range done {
				if r.NoteMd != "" {
					fmt.Fprintf(&b, "  - %s: %s\n", day(r.DoneOn.Time), oneLine(r.NoteMd))
				}
			}
		}
		if len(d.Commitments) > 0 {
			b.WriteString("\n")
		}
	}
	if include["feelings"] {
		b.WriteString("## Feelings, as rated by me (0-10)\n\n")
		writeFeelings(&b, d.Feelings, day)
	}
	if include["measures"] {
		b.WriteString("## Questionnaires\n\n")
		if len(d.Measures) == 0 {
			b.WriteString("None taken in this period.\n\n")
		}
		for _, m := range d.Measures {
			for _, s := range m.Scores.Scores {
				if s.Parent != "" {
					continue
				}
				fmt.Fprintf(&b, "- %s, %s: %g (range %g-%g)", s.Name, day(m.CompletedAt), s.Raw, s.Min, s.Max)
				if s.Band != "" {
					fmt.Fprintf(&b, ", %s", s.Band)
				}
				b.WriteString("\n")
			}
		}
		if len(d.Measures) > 0 {
			b.WriteString("\n")
		}
	}
	if include["people"] && len(d.People) > 0 {
		b.WriteString("## People\n\n")
		for _, p := range d.People {
			fmt.Fprintf(&b, "- **%s**", p.Name)
			if p.Relationship != "" {
				fmt.Fprintf(&b, " (%s)", p.Relationship)
			}
			if notes := oneLine(p.NotesMd); notes != "" {
				fmt.Fprintf(&b, ": %s", notes)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if include["memory"] && strings.TrimSpace(d.Memory) != "" {
		// Its own ## headings move down a level to sit under this one.
		mem := strings.TrimSpace(strings.ReplaceAll("\n"+d.Memory, "\n## ", "\n### "))
		b.WriteString("## What the reflection work is tracking\n\n")
		b.WriteString(mem)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// writeFeelings lists each self-rated feeling: how often, its range and the latest rating.
func writeFeelings(b *strings.Builder, points []database.FeelingPoint, day func(time.Time) string) {
	if len(points) == 0 {
		b.WriteString("No feelings rated in this period.\n\n")
		return
	}
	byName := map[string][]database.FeelingPoint{}
	for _, p := range points {
		byName[p.Name] = append(byName[p.Name], p)
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, c string) int { return cmp.Or(len(byName[c])-len(byName[a]), strings.Compare(a, c)) })
	for _, n := range names {
		ps := byName[n]
		slices.SortFunc(ps, func(a, c database.FeelingPoint) int { return a.Date.Compare(c.Date) })
		lo, hi := ps[0].Intensity, ps[0].Intensity
		for _, p := range ps {
			lo, hi = min(lo, p.Intensity), max(hi, p.Intensity)
		}
		last := ps[len(ps)-1]
		fmt.Fprintf(b, "- %s: rated %d %s", n, len(ps), map[bool]string{true: "time", false: "times"}[len(ps) == 1])
		if len(ps) > 1 {
			fmt.Fprintf(b, ", from %d to %d", lo, hi)
		}
		fmt.Fprintf(b, "; latest %d on %s", last.Intensity, day(last.Date))
		if last.About != "" {
			fmt.Fprintf(b, " (about %s)", last.About)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// therapistSummaryFile answers the summary as a Markdown download, or inline with ?view=1 for printing.
// from and to are YYYY-MM-DD (default: the last 30 days); include lists summaryParts (default: the first four).
func (h *Handler) therapistSummaryFile(c *gin.Context) {
	loc := h.Store.Location(c)
	to := database.NewDay(time.Now().In(loc))
	from := database.NewDay(to.AddDate(0, 0, -29))
	for _, p := range []struct {
		key string
		dst *database.Day
	}{{"from", &from}, {"to", &to}} {
		if v := c.Query(p.key); v != "" {
			d, err := database.ParseDay(v)
			if err != nil {
				badRequest(c, p.key+" must be YYYY-MM-DD")
				return
			}
			*p.dst = d
		}
	}
	if to.Before(from.Time) {
		badRequest(c, "to is before from")
		return
	}
	include := map[string]bool{}
	parts := summaryParts[:4]
	if v := c.Query("include"); v != "" {
		parts = strings.Split(v, ",")
	}
	for _, p := range parts {
		if !slices.Contains(summaryParts, p) {
			badRequest(c, fmt.Sprintf("unknown section %q", p))
			return
		}
		include[p] = true
	}
	d, err := h.gatherSummary(c, from, to, loc, include)
	if err != nil {
		fail(c, err)
		return
	}
	disposition := "attachment"
	if c.Query("view") != "" {
		disposition = "inline"
	}
	c.Header("Content-Disposition", fmt.Sprintf(`%s; filename="reflection-summary-%s-to-%s.md"`, disposition, from, to))
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(therapistSummary(d, include)))
}

// gatherSummary loads what include asks for, limited to from..to (whole days, on the user's clock).
func (h *Handler) gatherSummary(ctx context.Context, from, to database.Day, loc *time.Location, include map[string]bool) (summaryData, error) {
	s := h.Store
	start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)
	end := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	in := func(t time.Time) bool { return !t.Before(start) && t.Before(end) }
	d := summaryData{From: from, To: to, Loc: loc, Practices: map[int64][]database.Practice{}}
	if p, err := s.Profile(ctx); err == nil {
		d.Name = p.Name
	} else {
		return d, err
	}
	if include["notes"] {
		notes, err := s.RecentNotes(ctx, 0, 10000)
		if err != nil {
			return d, err
		}
		for i := len(notes) - 1; i >= 0; i-- { // oldest first
			if in(notes[i].StartedAt) {
				d.Notes = append(d.Notes, notes[i])
			}
		}
	}
	if include["commitments"] {
		cs, err := s.Commitments(ctx, 0, "active", "done", "dropped")
		if err != nil {
			return d, err
		}
		practices, err := s.Practices(ctx)
		if err != nil {
			return d, err
		}
		practised := map[int64]bool{}
		for _, r := range practices {
			if !r.DoneOn.Before(from.Time) && !r.DoneOn.After(to.Time) {
				d.Practices[r.CommitmentID] = append(d.Practices[r.CommitmentID], r)
				practised[r.CommitmentID] = true
			}
		}
		// Open ones, plus closed ones made or practised in the period.
		for _, c := range cs {
			if c.Status == database.CommitmentStatusActive || in(c.CreatedAt) || practised[c.ID] || (c.FollowedUpAt != nil && in(*c.FollowedUpAt)) {
				d.Commitments = append(d.Commitments, c)
			}
		}
	}
	if include["therapy"] {
		items, err := s.TherapyItems(ctx, false)
		if err != nil {
			return d, err
		}
		d.Therapy = items
	}
	if include["feelings"] {
		fs, err := s.Feelings(ctx)
		if err != nil {
			return d, err
		}
		for _, f := range fs {
			if f.Rated && in(f.Date) {
				d.Feelings = append(d.Feelings, f)
			}
		}
	}
	if include["memory"] {
		m, err := s.Memory(ctx)
		if err != nil {
			return d, err
		}
		d.Memory = m.BodyMd
	}
	if include["people"] {
		ps, err := s.People(ctx)
		if err != nil {
			return d, err
		}
		d.People = ps
	}
	if include["measures"] {
		for _, def := range h.Instruments.All() {
			rs, err := s.Responses(ctx, def.Code)
			if err != nil {
				return d, err
			}
			for _, r := range rs {
				if in(r.CompletedAt) {
					d.Measures = append(d.Measures, r)
				}
			}
		}
		slices.SortFunc(d.Measures, func(a, b database.QuestionnaireResponse) int { return a.CompletedAt.Compare(b.CompletedAt) })
	}
	return d, nil
}
