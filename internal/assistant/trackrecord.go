package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"eddystone/internal/database"
)

// What the user finished or let go of, which the session context leaves out: the record
// arrives only through find_skills, read_skill and read_track_record.

const (
	trackRecordLimit    = 15
	trackRecordMaxLimit = 40
	outcomeChars        = 200
)

// finishedOn is when a finished commitment was marked done or dropped, as near as is stored.
func finishedOn(c database.Commitment) time.Time {
	if c.FollowedUpAt != nil {
		return *c.FollowedUpAt
	}
	return c.CreatedAt
}

func (s *Service) finishedCommitments(ctx context.Context) ([]database.Commitment, error) {
	cs, err := s.store.Commitments(ctx, 0, string(database.CommitmentStatusDone), string(database.CommitmentStatusDropped))
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(cs, func(a, b database.Commitment) int { return finishedOn(b).Compare(finishedOn(a)) })
	return cs, nil
}

// skillRecords is one line per slug the user has finished or dropped a commitment for:
// counts, their average helpfulness rating, and how the latest one went.
func (s *Service) skillRecords(ctx context.Context, slugs []string) (map[string]string, error) {
	cs, err := s.finishedCommitments(ctx)
	if err != nil {
		return nil, err
	}
	loc := s.store.Location(ctx)
	out := map[string]string{}
	for _, slug := range slugs {
		var done, dropped, rated, sum int
		var last *database.Commitment
		for i, c := range cs {
			if c.SkillSlug == nil || *c.SkillSlug != slug {
				continue
			}
			if last == nil {
				last = &cs[i]
			}
			if c.Status == database.CommitmentStatusDone {
				done++
			} else {
				dropped++
			}
			if c.Helpfulness != nil {
				rated++
				sum += int(*c.Helpfulness)
			}
		}
		if last == nil {
			continue
		}
		l := fmt.Sprintf("Their record with this skill: done %d, dropped %d", done, dropped)
		if rated > 0 {
			l += fmt.Sprintf("; helpfulness %.1f/5 from %d rating", float64(sum)/float64(rated), rated)
			if rated > 1 {
				l += "s"
			}
		}
		l += fmt.Sprintf("; latest %s on %s", last.Status, finishedOn(*last).In(loc).Format("2006-01-02"))
		if last.OutcomeMd != nil && strings.TrimSpace(*last.OutcomeMd) != "" {
			l += fmt.Sprintf(": %q", clipWords(oneLine(*last.OutcomeMd), outcomeChars))
		}
		out[slug] = l
	}
	return out, nil
}

func (s *Service) readTrackRecord(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Kind      string  `json:"kind"`
		SkillSlug *string `json:"skill_slug"`
		GoalID    *int64  `json:"goal_id"`
		Query     string  `json:"query"`
		Limit     int     `json:"limit"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if in.Limit <= 0 {
		in.Limit = trackRecordLimit
	}
	in.Limit = min(in.Limit, trackRecordMaxLimit)
	words := strings.Fields(strings.ToLower(in.Query))
	matches := func(texts ...string) bool {
		all := strings.ToLower(strings.Join(texts, " "))
		for _, w := range words {
			if !strings.Contains(all, w) {
				return false
			}
		}
		return true
	}
	loc := s.store.Location(ctx)
	day := func(t time.Time) string { return t.In(loc).Format("2006-01-02") }
	cs, err := s.finishedCommitments(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	n := 0
	switch in.Kind {
	case "commitments":
		goals, err := s.store.Goals(ctx, 0)
		if err != nil {
			return "", err
		}
		goalTitle := map[int64]string{}
		for _, g := range goals {
			goalTitle[g.ID] = g.Title
		}
		for _, c := range cs {
			if in.SkillSlug != nil && (c.SkillSlug == nil || *c.SkillSlug != *in.SkillSlug) ||
				in.GoalID != nil && (c.GoalID == nil || *c.GoalID != *in.GoalID) ||
				!matches(c.Description, deref(c.OutcomeMd)) {
				continue
			}
			if n++; n > in.Limit {
				break
			}
			fmt.Fprintf(&b, "- %s %s: %s", day(finishedOn(c)), c.Status, oneLine(c.Description))
			if c.SkillSlug != nil {
				fmt.Fprintf(&b, " [skill: %s]", *c.SkillSlug)
			}
			if c.GoalID != nil && goalTitle[*c.GoalID] != "" {
				fmt.Fprintf(&b, " [goal: %s]", goalTitle[*c.GoalID])
			}
			if c.Helpfulness != nil {
				fmt.Fprintf(&b, "; helpfulness %d/5", *c.Helpfulness)
			}
			if o := strings.TrimSpace(deref(c.OutcomeMd)); o != "" {
				fmt.Fprintf(&b, "; how it went: %q", clipWords(oneLine(o), outcomeChars))
			}
			b.WriteString("\n")
		}
	case "goals":
		goals, err := s.store.Goals(ctx, 0, string(database.GoalStatusAchieved), string(database.GoalStatusDropped))
		if err != nil {
			return "", err
		}
		slices.SortStableFunc(goals, func(a, b database.Goal) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
		for _, g := range goals {
			if in.GoalID != nil && g.ID != *in.GoalID || !matches(g.Title, g.WhyMd) {
				continue
			}
			if n++; n > in.Limit {
				break
			}
			var done, dropped int
			for _, c := range cs {
				if c.GoalID != nil && *c.GoalID == g.ID {
					if c.Status == database.CommitmentStatusDone {
						done++
					} else {
						dropped++
					}
				}
			}
			fmt.Fprintf(&b, "- %s %s: %s (goal %d; set %s; commitments done %d, dropped %d)", day(g.UpdatedAt), g.Status, g.Title, g.ID, day(g.CreatedAt), done, dropped)
			if w := strings.TrimSpace(g.WhyMd); w != "" {
				fmt.Fprintf(&b, "; why: %q", clipWords(oneLine(w), outcomeChars))
			}
			b.WriteString("\n")
		}
	case "therapy_items":
		items, err := s.store.TherapyItems(ctx, true)
		if err != nil {
			return "", err
		}
		slices.SortStableFunc(items, func(a, b database.TherapyItem) int {
			return cmp.Compare(resolvedOn(b).Unix(), resolvedOn(a).Unix())
		})
		for _, it := range items {
			if it.Status == database.TherapyItemStatusOpen || !matches(it.BodyMd) {
				continue
			}
			if n++; n > in.Limit {
				break
			}
			fmt.Fprintf(&b, "- %s %s (raised %s): %s\n", day(resolvedOn(it)), it.Status, day(it.CreatedAt), clipWords(oneLine(it.BodyMd), outcomeChars))
		}
	default:
		return "", fmt.Errorf("kind must be commitments, goals or therapy_items")
	}
	emit(Event{Type: "tool", Text: "Looked at what you've tried"})
	if n == 0 {
		return "Nothing finished matches.", nil
	}
	if n > in.Limit {
		fmt.Fprintf(&b, "(more match; narrow the query or raise limit, up to %d)\n", trackRecordMaxLimit)
	}
	return b.String(), nil
}

func resolvedOn(it database.TherapyItem) time.Time {
	if it.ResolvedAt != nil {
		return *it.ResolvedAt
	}
	return it.CreatedAt
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
