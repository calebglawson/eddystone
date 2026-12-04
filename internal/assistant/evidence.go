package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"eddystone/internal/database"
)

func (s *Service) logEvidence(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Moment     string  `json:"moment"`
		Pattern    *string `json:"pattern"`
		OccurredOn *string `json:"occurred_on"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if strings.TrimSpace(in.Moment) == "" {
		return "", errors.New("moment is required")
	}
	today := database.NewDay(s.now().In(s.store.Location(ctx)))
	on := today
	if d, err := parseDay(in.OccurredOn, "occurred_on"); err != nil {
		return "", err
	} else if d != nil {
		if d.After(today.Time) {
			return "", errors.New("occurred_on is in the future; use the day it happened")
		}
		on = *d
	}
	var patternID *int64
	created := false
	if in.Pattern != nil && strings.TrimSpace(*in.Pattern) != "" {
		id, made, err := s.store.EnsureOldPattern(ctx, *in.Pattern)
		if err != nil {
			return "", errors.New("could not save the pattern")
		}
		patternID, created = &id, made
	}
	if _, err := s.store.AddEvidence(ctx, patternID, in.Moment, on, &sessionID); err != nil {
		return "", errors.New("could not save the moment")
	}
	emit(Event{Type: "tool", Text: "Saved a moment for the new way"})
	msg := "Saved to their evidence log; they can see and edit it under Evidence on their Trying page."
	if created {
		msg += fmt.Sprintf(" %q is a new old pattern there; use that name next time.", strings.TrimSpace(*in.Pattern))
	}
	return msg, nil
}

func (s *Service) readEvidence(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Pattern *string `json:"pattern"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	patterns, err := s.store.OldPatterns(ctx)
	if err != nil {
		return "", err
	}
	names := map[int64]string{}
	var filter *int64
	for _, p := range patterns {
		names[p.ID] = p.Name
		if in.Pattern != nil && strings.EqualFold(strings.TrimSpace(*in.Pattern), p.Name) {
			id := p.ID
			filter = &id
		}
	}
	if in.Pattern != nil && strings.TrimSpace(*in.Pattern) != "" && filter == nil {
		return "", fmt.Errorf("no old pattern named %q; use a name from old_patterns, or null for all", *in.Pattern)
	}
	list, err := s.store.EvidenceList(ctx, filter)
	if err != nil {
		return "", err
	}
	emit(Event{Type: "tool", Text: "Looked at the evidence log"})
	if len(list) == 0 {
		return "Nothing logged yet.", nil
	}
	var b strings.Builder
	for i, e := range list {
		if i == 40 {
			fmt.Fprintf(&b, "(%d older moments not shown)\n", len(list)-40)
			break
		}
		fmt.Fprintf(&b, "- %s: %s", e.OccurredOn.Format(time.DateOnly), oneLine(e.BodyMd))
		if e.PatternID != nil && filter == nil {
			fmt.Fprintf(&b, " [against: %s]", names[*e.PatternID])
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// oldPatternsBlock lists the old patterns by name, so Eddy reuses them, with how much evidence each has.
func oldPatternsBlock(ps []database.OldPattern) string {
	var b strings.Builder
	b.WriteString("\n\n<old_patterns>\n")
	if len(ps) == 0 {
		b.WriteString("(None yet.)\n")
	}
	for _, p := range ps {
		fmt.Fprintf(&b, "- %s (%d %s logged against it)\n", p.Name, p.Evidence, plural(p.Evidence, "moment", "moments"))
	}
	b.WriteString("</old_patterns>")
	return b.String()
}
