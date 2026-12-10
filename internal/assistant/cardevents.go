package assistant

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"eddystone/internal/database"
)

// CardEvent is something the user just did on a card: Kind names the card and ID its row
// (Code the questionnaire, for kind questionnaire; nothing for voice). What they did is read
// from the row's current state, never taken from the client.
type CardEvent struct {
	Kind string `json:"kind"` // rating | commitment | goal | suggestion | voice | questionnaire
	ID   int64  `json:"id"`
	Code string `json:"code"`
}

// CardEventKinds are the kinds React accepts.
var CardEventKinds = []string{"rating", "commitment", "goal", "suggestion", "voice", "questionnaire"}

// ErrNoCardEvents means none of a reaction's events described anything that still exists.
var ErrNoCardEvents = errors.New("nothing to react to")

// describeCardEvents is the card_actions cue for events in this session, one line each.
// Events whose row is gone (an undone rating, a deleted card) are left out.
func (s *Service) describeCardEvents(ctx context.Context, sessionID int64, events []CardEvent) (string, error) {
	var lines []string
	add := func(l string) {
		if l != "" && !slices.Contains(lines, l) {
			lines = append(lines, l)
		}
	}
	for _, e := range events {
		l, err := s.describeCardEvent(ctx, sessionID, e)
		if errors.Is(err, database.ErrNotFound) {
			continue
		} else if err != nil {
			return "", err
		}
		add(l)
	}
	if len(lines) == 0 {
		return "", ErrNoCardEvents
	}
	return "<card_actions>\nNo message from them: they just did this on the cards.\n- " + strings.Join(lines, "\n- ") +
		"\nRespond briefly to what they did, and don't offer the same card again. If your last message also asked them something they haven't answered, acknowledge this in a sentence and leave that question open for them.\n</card_actions>", nil
}

func (s *Service) describeCardEvent(ctx context.Context, sessionID int64, e CardEvent) (string, error) {
	switch e.Kind {
	case "rating":
		rs, err := s.store.FeelingRatings(ctx, sessionID)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(rs, func(r database.FeelingRating) bool { return r.ID == e.ID })
		if i < 0 {
			return "", database.ErrNotFound
		}
		r := rs[i]
		if r.About != "" {
			return fmt.Sprintf("rated %q about %s: %d/10", r.Name, r.About, r.Intensity), nil
		}
		return fmt.Sprintf("rated %q: %d/10", r.Name, r.Intensity), nil
	case "commitment":
		c, err := s.store.Commitment(ctx, e.ID)
		if err != nil {
			return "", err
		}
		switch c.Status {
		case database.CommitmentStatusActive:
			return fmt.Sprintf("accepted the commitment %q", c.Description), nil
		case database.CommitmentStatusDropped:
			return fmt.Sprintf("dropped the commitment %q", c.Description), nil
		case database.CommitmentStatusSomeday:
			return fmt.Sprintf("put the commitment %q in Someday: parked, not active for now (it goes there when they accept one at their limit of active commitments)", c.Description), nil
		case database.CommitmentStatusDone:
			l := fmt.Sprintf("recorded how the commitment %q went", c.Description)
			if c.Helpfulness != nil {
				l += fmt.Sprintf(" (helpfulness %d/5)", *c.Helpfulness)
			}
			if c.OutcomeMd != nil && strings.TrimSpace(*c.OutcomeMd) != "" {
				l += fmt.Sprintf(": %q", strings.TrimSpace(*c.OutcomeMd))
			}
			return l, nil
		}
	case "goal":
		g, err := s.store.Goal(ctx, e.ID)
		if err != nil {
			return "", err
		}
		switch g.Status {
		case database.GoalStatusActive:
			l := fmt.Sprintf("accepted the goal %q", g.Title)
			if n := len(g.LinkCommitmentIDs); n > 0 {
				l += fmt.Sprintf(" and linked %d %s to it", n, plural(n, "open commitment", "open commitments"))
			}
			return l, nil
		case database.GoalStatusAchieved:
			return fmt.Sprintf("marked the goal %q achieved", g.Title), nil
		case database.GoalStatusDropped:
			return fmt.Sprintf("dropped the goal %q", g.Title), nil
		}
	case "suggestion":
		p, err := s.store.Suggestion(ctx, e.ID)
		if err != nil {
			return "", err
		}
		what := string(p.Kind) + " suggestion"
		if t := cmp.Or(strings.TrimSpace(p.Title), strings.TrimSpace(p.AboutText)); t != "" {
			what += fmt.Sprintf(" %q", truncate(t, 80))
		}
		switch p.Status {
		case database.SuggestionStatusAccepted:
			return "saved the " + what, nil
		case database.SuggestionStatusDismissed:
			return "dismissed the " + what, nil
		}
	case "voice":
		set, err := s.store.Settings(ctx)
		if err != nil || set.Voice == "" {
			return "", err
		}
		return fmt.Sprintf("picked the voice %q for reading replies aloud", set.Voice), nil
	case "questionnaire":
		r, err := s.store.LatestQuestionnaireResponse(ctx, e.Code)
		if err != nil || r == nil {
			return "", err
		}
		name := e.Code
		if s.instr != nil {
			if d, ok := s.instr.Get(e.Code); ok {
				name = d.Name
			}
		}
		l := "finished the " + name + " questionnaire"
		for _, sc := range r.Scores.Scores {
			if sc.Parent == "" {
				l += fmt.Sprintf(" (%s %g on %g-%g", sc.Name, sc.Raw, sc.Min, sc.Max)
				if sc.Band != "" {
					l += ", " + sc.Band
				}
				l += ")"
				break
			}
		}
		if r.Scores.SafetyConcern {
			l += "; a safety item was answered above its lowest value"
		}
		return l + "; get_measures has the details", nil
	}
	return "", nil // a state with nothing to say, such as a card still proposed
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
