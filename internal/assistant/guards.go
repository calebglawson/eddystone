package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"eddystone/internal/database"
)

// Rules the prompt used to ask the model to keep, checked here instead. Each
// refusal says why, so the model can adjust within the same reply.

// waitingCaps is how many cards of a kind from this session may wait unanswered
// before another is refused: the user hasn't had a chance to decide the last ones.
// Answered cards don't count, so a user asking for several in turn gets them.
var waitingCaps = map[string]int{"commitment": 2, "about": 2, "timeline": 2, "person": 3}

// cardTools make a card the user sees.
var cardTools = map[string]bool{
	"propose_commitment": true, "propose_goal": true, "suggest_profile_update": true, "suggest_person_update": true,
	"suggest_identity_update": true, "suggest_term": true, "suggest_commitment_update": true,
	"offer_voice_choice": true, "offer_measure": true, "offer_rating": true,
}

// similarAt is the share of content words two cards must have in common to be the same card.
const similarAt = 0.6

// turn records the tool calls one reply has made so far.
type turn struct {
	mu    sync.Mutex
	calls map[string]bool
}

type turnKey struct{}

func withTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, turnKey{}, &turn{calls: map[string]bool{}})
}

// noteCall records that key (a tool name, or a tool and what it acted on) succeeded in this reply.
func noteCall(ctx context.Context, key string) {
	if t, ok := ctx.Value(turnKey{}).(*turn); ok {
		t.mu.Lock()
		t.calls[key] = true
		t.mu.Unlock()
	}
}

func calledThisTurn(ctx context.Context, match func(string) bool) bool {
	t, ok := ctx.Value(turnKey{}).(*turn)
	if !ok {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.calls {
		if match(k) {
			return true
		}
	}
	return false
}

// checkWaiting refuses a card when this session already has its cap of that kind waiting.
func checkWaiting(kind string, waiting int) error {
	if limit := waitingCaps[kind]; limit > 0 && waiting >= limit {
		return fmt.Errorf("%d %s cards from this session are still waiting for the user; don't add another until they've answered those", waiting, kind)
	}
	return nil
}

// checkRatingOffer refuses a rating card in a reply that already showed a card.
// (How often per session stays the model's call: the user may ask to rate again.)
func checkRatingOffer(ctx context.Context) error {
	if calledThisTurn(ctx, func(k string) bool { return cardTools[k] }) {
		return errors.New("this reply already shows a card; offer the rating in a later reply if it still fits")
	}
	return nil
}

// similar reports whether two card texts say the same thing: equal content
// words, or at least similarAt of them shared.
func similar(a, b string) bool {
	wa, wb := contentWords(a), contentWords(b)
	if len(wa) == 0 || len(wb) == 0 {
		return false
	}
	shared := 0
	for w := range wa {
		if wb[w] {
			shared++
		}
	}
	union := len(wa) + len(wb) - shared
	return float64(shared)/float64(union) >= similarAt
}

var stopWords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "to": true, "of": true, "in": true, "on": true, "for": true,
	"with": true, "at": true, "by": true, "my": true, "your": true, "their": true, "i": true, "you": true, "it": true,
	"is": true, "be": true, "when": true, "about": true, "more": true, "this": true, "that": true,
}

func contentWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '\'' }) {
		if !stopWords[w] {
			out[w] = true
		}
	}
	return out
}

// checkCommitment refuses a commitment card past the waiting cap, or like one
// the user dismissed or is still deciding on this session.
func (s *Service) checkCommitment(ctx context.Context, sessionID int64, description string) error {
	ours, err := s.store.Commitments(ctx, sessionID)
	if err != nil {
		return err
	}
	waiting := 0
	for _, c := range ours {
		switch {
		case c.Status == database.CommitmentStatusProposed && similar(c.Description, description):
			return fmt.Errorf("commitment #%d, much like this, is already waiting for the user; change it with decide_card and revise if needed", c.ID)
		case c.Status == database.CommitmentStatusDropped && similar(c.Description, description):
			return fmt.Errorf("the user dismissed a commitment much like this one (#%d) this session; don't offer it again", c.ID)
		case c.Status == database.CommitmentStatusProposed:
			waiting++
		}
	}
	return checkWaiting("commitment", waiting)
}

// checkGoal refuses a goal like an active one, or like one this session proposed
// or the user dismissed this session.
func (s *Service) checkGoal(ctx context.Context, sessionID int64, title string) error {
	active, err := s.store.Goals(ctx, 0, string(database.GoalStatusActive))
	if err != nil {
		return err
	}
	ours, err := s.store.Goals(ctx, sessionID, string(database.GoalStatusProposed), string(database.GoalStatusDropped))
	if err != nil {
		return err
	}
	for _, g := range append(active, ours...) {
		if !similar(g.Title, title) {
			continue
		}
		switch g.Status {
		case database.GoalStatusDropped:
			return fmt.Errorf("the user dismissed a goal much like this (%q) this session; don't offer it again", g.Title)
		case database.GoalStatusProposed:
			return fmt.Errorf("goal #%d %q is already waiting for the user; change it with decide_card and revise if needed", g.ID, g.Title)
		default:
			return fmt.Errorf("goal #%d %q is already active; link to it or change it instead", g.ID, g.Title)
		}
	}
	return nil
}

// checkSuggestion refuses a suggestion card the user dismissed this session
// (same reports a match), or past its kind's waiting cap.
func (s *Service) checkSuggestion(ctx context.Context, sessionID int64, kind string, same func(database.Suggestion) bool) error {
	ours, err := s.store.Suggestions(ctx, database.SuggestionFilter{SessionID: sessionID})
	if err != nil {
		return err
	}
	waiting := 0
	for _, o := range ours {
		if o.Status == database.SuggestionStatusDismissed && same(o) {
			return errors.New("the user dismissed a card like this one this session; don't suggest it again")
		}
		if o.Status == database.SuggestionStatusProposed && string(o.Kind) == kind {
			waiting++
		}
	}
	return checkWaiting(kind, waiting)
}
