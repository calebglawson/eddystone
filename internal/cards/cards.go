// Package cards holds the decisions a user makes on Eddy's cards (goals, commitments, profile
// suggestions, feeling ratings), shared by the HTTP handlers and the assistant's tools, so a tap
// and a spoken "keep that one" go through the same checks.
package cards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/library"
)

// Invalid is a request the user (or Eddy) can fix: a bad field, a status change that isn't allowed.
type Invalid string

func (e Invalid) Error() string { return string(e) }

func invalid(format string, args ...any) error { return Invalid(fmt.Sprintf(format, args...)) }

// Conflict reports whether err means the card changed underneath the request: already decided,
// its commitment changed, or its goal is no longer active.
func Conflict(err error) bool {
	return errors.Is(err, database.ErrResolved) || errors.Is(err, database.ErrCommitmentChanged) || errors.Is(err, database.ErrGoalNotActive)
}

// Optional is a PATCH field. A key that is absent leaves the field as it is
// (Set is false); null clears it (Set, Value nil); a value replaces it.
type Optional[T any] struct {
	Set   bool
	Value *T
}

func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

// Apply writes the field to dst when it was sent.
func (o Optional[T]) Apply(dst **T) {
	if o.Set {
		*dst = o.Value
	}
}

// --- goals

// goalTransitions is the goal lifecycle; any other status change is rejected.
var goalTransitions = map[database.GoalStatus][]database.GoalStatus{
	"proposed": {"proposed", "active", "dropped"},
	"active":   {"active", "achieved", "dropped"},
	"achieved": {"achieved", "active"},
	"dropped":  {"dropped", "active"},
}

// GoalPatch is a change to a goal, as the goal card's Edit form and buttons send it.
type GoalPatch struct {
	Title      *string                  `json:"title"`
	WhyMd      *string                  `json:"why_md"`
	TargetOn   Optional[database.Day]   `json:"target_on"`
	TargetTime Optional[database.Clock] `json:"target_time"`
	Status     *database.GoalStatus     `json:"status"`
	// LinkCommitmentIDs, when accepting a suggested goal, are the offered commitments the user kept ticked.
	LinkCommitmentIDs *[]int64 `json:"link_commitment_ids"`
}

// Apply copies the set fields onto g, checking the status transition from g's current status.
func (in GoalPatch) Apply(g *database.Goal) error {
	if in.Title != nil {
		if strings.TrimSpace(*in.Title) == "" {
			return invalid("title cannot be empty")
		}
		g.Title = strings.TrimSpace(*in.Title)
	}
	if in.WhyMd != nil {
		g.WhyMd = *in.WhyMd
	}
	in.TargetOn.Apply(&g.TargetOn)
	in.TargetTime.Apply(&g.TargetTime)
	if in.Status != nil {
		if !slices.Contains(goalTransitions[g.Status], *in.Status) {
			return invalid("cannot change status from %s to %s", g.Status, *in.Status)
		}
		g.Status = *in.Status
	}
	return nil
}

// PatchGoal changes a goal. Accepting a suggested goal also links the offered commitments the user kept.
func PatchGoal(ctx context.Context, s *database.Store, id int64, in GoalPatch) (database.Goal, error) {
	g, err := s.Goal(ctx, id)
	if err != nil {
		return database.Goal{}, err
	}
	wasProposed := g.Status == database.GoalStatusProposed
	if err := in.Apply(&g); err != nil {
		return database.Goal{}, err
	}
	if wasProposed && g.Status == database.GoalStatusActive && len(g.LinkCommitmentIDs) > 0 {
		return s.AcceptGoal(ctx, g, keptLinks(g.LinkCommitmentIDs, in.LinkCommitmentIDs))
	}
	return s.UpdateGoal(ctx, g)
}

// keptLinks is the offered commitments the user kept: all of them unless kept is given, and never one
// that wasn't offered.
func keptLinks(offered []int64, kept *[]int64) []int64 {
	if kept == nil {
		return offered
	}
	out := []int64{}
	for _, id := range *kept {
		if slices.Contains(offered, id) {
			out = append(out, id)
		}
	}
	return out
}

// --- commitments

// commitmentTransitions is the commitment lifecycle; any other status change is rejected.
var commitmentTransitions = map[database.CommitmentStatus][]database.CommitmentStatus{
	"proposed": {"proposed", "active", "later", "dropped"},
	"active":   {"active", "done", "dropped", "later"},
	"later":    {"later", "active", "done", "dropped"},
	"done":     {"done"},
	"dropped":  {"dropped", "active"},
}

// CommitmentPatch is a change to a commitment, as its card's Edit form and buttons send it.
type CommitmentPatch struct {
	Description *string                    `json:"description"`
	DueOn       Optional[database.Day]     `json:"due_on"`
	DueTime     Optional[database.Clock]   `json:"due_time"`
	Status      *database.CommitmentStatus `json:"status"`
	OutcomeMd   Optional[string]           `json:"outcome_md"`
	Helpfulness Optional[int16]            `json:"helpfulness"`
	GoalID      Optional[int64]            `json:"goal_id"`
	// SkillSlug links a library skill, or unlinks with null; callers check it with CheckSkill.
	SkillSlug Optional[string] `json:"skill_slug"`
	// LaterReviewOn sets when to look at a Later one again; it's cleared when it leaves Later.
	LaterReviewOn Optional[database.Day] `json:"later_review_on"`
}

// CheckSkill refuses a patch's skill_slug that isn't a library skill: unknown, or an idea, which has no steps to practice.
func CheckSkill(lib *library.Library, p CommitmentPatch) error {
	if p.SkillSlug.Value == nil {
		return nil
	}
	sk, ok := lib.Get(*p.SkillSlug.Value)
	if !ok {
		return invalid("unknown skill")
	}
	if sk.Idea {
		return invalid("that's an idea, with no steps to practice")
	}
	return nil
}

// ErrWeekFull refuses making a commitment active and due this week when this week is at its
// limit; the card then offers a later date or Later.
var ErrWeekFull = Invalid("Your week ahead is full. Give it a later date, or move it to Later.")

// PatchCommitment changes a commitment, following its lifecycle.
func PatchCommitment(ctx context.Context, s *database.Store, id int64, in CommitmentPatch) (database.Commitment, error) {
	cur, err := s.Commitment(ctx, id)
	if err != nil {
		return database.Commitment{}, err
	}
	if in.Description != nil {
		if strings.TrimSpace(*in.Description) == "" {
			return database.Commitment{}, invalid("description cannot be empty")
		}
		cur.Description = *in.Description
	}
	wasActive, oldDue := cur.Status == database.CommitmentStatusActive, cur.DueOn
	in.DueOn.Apply(&cur.DueOn)
	in.DueTime.Apply(&cur.DueTime)
	in.LaterReviewOn.Apply(&cur.LaterReviewOn)
	if in.GoalID.Value != nil {
		if _, err := s.Goal(ctx, *in.GoalID.Value); err != nil {
			return database.Commitment{}, invalid("unknown goal")
		}
	}
	in.GoalID.Apply(&cur.GoalID)
	in.SkillSlug.Apply(&cur.SkillSlug)
	if in.Status != nil {
		if !slices.Contains(commitmentTransitions[cur.Status], *in.Status) {
			return database.Commitment{}, invalid("cannot change status from %s to %s", cur.Status, *in.Status)
		}
		if *in.Status == database.CommitmentStatusActive && cur.Status != database.CommitmentStatusActive {
			full, err := s.ActiveFull(ctx)
			if err != nil {
				return database.Commitment{}, err
			}
			switch {
			case full && cur.Status == database.CommitmentStatusLater:
				return database.Commitment{}, invalid("You're at your limit of active commitments. Finish, drop or park one first.")
			case full:
				// Accepting or reviving past the cap parks it in Later; the response shows where it went.
				in.Status = new(database.CommitmentStatus)
				*in.Status = database.CommitmentStatusLater
			}
		}
		cur.Status = *in.Status
	}
	in.OutcomeMd.Apply(&cur.OutcomeMd)
	if v := in.Helpfulness.Value; v != nil && (*v < 1 || *v > 5) {
		return database.Commitment{}, invalid("helpfulness must be 1-5")
	}
	in.Helpfulness.Apply(&cur.Helpfulness)
	if err := checkWeek(ctx, s, cur, wasActive, oldDue); err != nil {
		return database.Commitment{}, err
	}
	return s.UpdateCommitment(ctx, cur)
}

// AddCommitment saves one the user added themselves: active, or in Later at the cap on active ones.
func AddCommitment(ctx context.Context, s *database.Store, skill *string, description string, due *database.Day, dueTime *database.Clock, goalID *int64) (database.Commitment, error) {
	full, err := s.ActiveFull(ctx)
	if err != nil {
		return database.Commitment{}, err
	}
	if !full {
		if err := checkWeek(ctx, s, database.Commitment{Status: database.CommitmentStatusActive, DueOn: due}, false, nil); err != nil {
			return database.Commitment{}, err
		}
	}
	return s.AddCommitment(ctx, skill, description, due, dueTime, goalID)
}

// checkMove refuses an accepted change that moves a commitment into a full week.
func checkMove(ctx context.Context, s *database.Store, p database.Suggestion) error {
	var ch database.CommitmentChange
	if p.CommitmentID == nil || json.Unmarshal(p.Fields, &ch) != nil || ch.DueOn == nil {
		return nil
	}
	c, err := s.Commitment(ctx, *p.CommitmentID)
	if errors.Is(err, database.ErrNotFound) {
		return nil // resolving the card says so
	}
	if err != nil {
		return err
	}
	wasActive, oldDue := c.Status == database.CommitmentStatusActive, c.DueOn
	c.DueOn = ch.DueOn
	if ch.Status != nil {
		c.Status = *ch.Status
	}
	return checkWeek(ctx, s, c, wasActive, oldDue)
}

// checkWeek refuses a change that puts one more active commitment into this week when it's
// at its limit: one becoming active, or an active one's due date moving into this week.
func checkWeek(ctx context.Context, s *database.Store, c database.Commitment, wasActive bool, oldDue *database.Day) error {
	now := time.Now().In(s.Location(ctx))
	if c.Status != database.CommitmentStatusActive || !database.InThisWeek(c.DueOn, now) {
		return nil
	}
	if wasActive && database.InThisWeek(oldDue, now) {
		return nil // already counted this week
	}
	n, limit, err := s.ThisWeek(ctx, c.ID)
	if err != nil {
		return err
	}
	if n >= limit {
		return ErrWeekFull
	}
	return nil
}

// --- profile suggestions

// SuggestionDecision accepts (optionally with edits) or dismisses a suggestion card.
type SuggestionDecision struct {
	Status       database.SuggestionStatus `json:"status"`
	AboutText    *string                   `json:"about_text"`
	OccurredOn   Optional[database.Day]    `json:"occurred_on"`
	OccurredTime Optional[database.Clock]  `json:"occurred_time"`
	PeriodLabel  *string                   `json:"period_label"`
	Title        *string                   `json:"title"`
	BodyMd       *string                   `json:"body_md"`
	Category     *string                   `json:"category"`
	// Fields replaces an identity, person, term or commitment-change suggestion's proposed values (edited by the user).
	Fields json.RawMessage `json:"fields"`
}

// ResolveSuggestion applies the decision. An accepted suggestion must still be complete after its edits.
func ResolveSuggestion(ctx context.Context, s *database.Store, id int64, in SuggestionDecision) (database.Suggestion, error) {
	none := database.Suggestion{}
	if in.Status != "accepted" && in.Status != "dismissed" {
		return none, invalid("status must be accepted or dismissed")
	}
	p, err := s.Suggestion(ctx, id)
	if err != nil {
		return none, err
	}
	p.Status = in.Status
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&p.AboutText, in.AboutText)
	set(&p.PeriodLabel, in.PeriodLabel)
	set(&p.Title, in.Title)
	set(&p.BodyMd, in.BodyMd)
	set(&p.Category, in.Category)
	in.OccurredOn.Apply(&p.OccurredOn)
	in.OccurredTime.Apply(&p.OccurredTime)
	if len(in.Fields) > 0 && string(in.Fields) != "null" {
		var obj map[string]any
		if json.Unmarshal(in.Fields, &obj) != nil {
			return none, invalid("fields must be an object")
		}
		p.Fields = in.Fields
	}
	if p.Status == "accepted" {
		if err := complete(p); err != nil {
			return none, err
		}
		if p.Kind == database.SuggestionKindCommitment {
			if err := checkMove(ctx, s, p); err != nil {
				return none, err
			}
		}
	}
	return s.ResolveSuggestion(ctx, p)
}

// complete checks that an accepted suggestion has what its kind needs.
func complete(p database.Suggestion) error {
	switch {
	case p.Kind == "person" && p.PersonID == nil:
		var f database.PersonFields
		if json.Unmarshal(p.Fields, &f) != nil || strings.TrimSpace(f.Name) == "" {
			return invalid("a new person needs a name")
		}
	case p.Kind == database.SuggestionKindTerm:
		var f database.TermFields
		if json.Unmarshal(p.Fields, &f) != nil || !f.Clean().Complete() {
			return Invalid(database.ErrTermIncomplete.Error())
		}
	case p.Kind == database.SuggestionKindCommitment:
		var ch database.CommitmentChange
		if json.Unmarshal(p.Fields, &ch) != nil {
			return invalid("fields must be a commitment change")
		}
		if err := ch.Validate(); err != nil {
			return Invalid(err.Error())
		}
	case (p.Kind == "about" && p.AboutText == "") || (p.Kind == "timeline" && p.Title == ""):
		return invalid("an accepted suggestion needs its text")
	}
	return nil
}

// --- feeling ratings

// AddRating saves a feeling rated during an open session, with who it's about spelled as in people.
func AddRating(ctx context.Context, s *database.Store, sessionID int64, name, about string, intensity *int) (database.FeelingRating, error) {
	name, about = strings.TrimSpace(name), strings.TrimSpace(about)
	if name == "" || intensity == nil || *intensity < 0 || *intensity > 10 {
		return database.FeelingRating{}, invalid("a feeling and an intensity from 0 to 10 are required")
	}
	sess, err := s.Session(ctx, sessionID)
	if err != nil {
		return database.FeelingRating{}, err
	}
	if sess.EndedAt != nil {
		return database.FeelingRating{}, invalid("the session has ended")
	}
	if people, err := s.People(ctx); err == nil {
		if p := database.MatchPerson(people, about); p != nil {
			about = p.Name
		}
	}
	return s.AddFeelingRating(ctx, sessionID, name, about, *intensity)
}
