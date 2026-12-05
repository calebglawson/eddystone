package database

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"eddystone/.gen/eddystone/public/model"
	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/lib/pq"
)

// ErrResolved means a suggestion was already accepted or dismissed.
var ErrResolved = errors.New("suggestion was already resolved")

// --- goals

type Goal struct {
	ID         int64      `alias:"goal.id" json:"id"`
	SessionID  *int64     `alias:"goal.session_id" json:"session_id"`
	Title      string     `alias:"goal.title" json:"title"`
	WhyMd      string     `alias:"goal.why_md" json:"why_md"`
	Status     GoalStatus `alias:"goal.status" json:"status"`
	TargetOn   *Day       `alias:"goal.target_on" json:"target_on"`
	TargetTime *Clock     `alias:"goal.target_time" json:"target_time"` // refines TargetOn
	// LinkCommitmentIDs are open commitments a suggested goal offers to link; accepting the goal links them.
	LinkCommitmentIDs pq.Int64Array `alias:"goal.link_commitment_ids" json:"link_commitment_ids"`
	CreatedAt         time.Time     `alias:"goal.created_at" json:"created_at"`
	UpdatedAt         time.Time     `alias:"goal.updated_at" json:"updated_at"`
}

var goalCols = ColumnList{tbl.Goal.ID, tbl.Goal.SessionID, tbl.Goal.Title, tbl.Goal.WhyMd, tbl.Goal.Status, tbl.Goal.TargetOn, tbl.Goal.TargetTime, tbl.Goal.LinkCommitmentIds, tbl.Goal.CreatedAt, tbl.Goal.UpdatedAt}

// CreateGoal stores a goal; status is "proposed" when a session suggests it, "active" when the user adds it.
func (s *Store) CreateGoal(ctx context.Context, g Goal) (Goal, error) {
	var out Goal
	links := g.LinkCommitmentIDs
	if links == nil {
		links = pq.Int64Array{}
	}
	err := tbl.Goal.INSERT(tbl.Goal.SessionID, tbl.Goal.Title, tbl.Goal.WhyMd, tbl.Goal.Status, tbl.Goal.TargetOn, tbl.Goal.TargetTime, tbl.Goal.LinkCommitmentIds).
		MODEL(model.Goal{SessionID: g.SessionID, Title: g.Title, WhyMd: g.WhyMd, Status: string(g.Status), TargetOn: timePtr(g.TargetOn), TargetTime: clockPtr(clockOn(g.TargetOn, g.TargetTime)), LinkCommitmentIds: links}).
		RETURNING(goalCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// Goals filters by any of statuses (all when empty) and optionally by the session that proposed them.
func (s *Store) Goals(ctx context.Context, sessionID int64, statuses ...string) ([]Goal, error) {
	cond := Bool(true)
	if len(statuses) > 0 {
		vals := make([]Expression, len(statuses))
		for i, st := range statuses {
			vals[i] = String(st)
		}
		cond = cond.AND(tbl.Goal.Status.IN(vals...))
	}
	if sessionID != 0 {
		cond = cond.AND(tbl.Goal.SessionID.EQ(Int64(sessionID)))
	}
	out := []Goal{}
	err := SELECT(goalCols).FROM(tbl.Goal).WHERE(cond).
		ORDER_BY(tbl.Goal.TargetOn.ASC().NULLS_LAST(), tbl.Goal.CreatedAt.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Goal(ctx context.Context, id int64) (Goal, error) {
	var out Goal
	err := SELECT(goalCols).FROM(tbl.Goal).WHERE(tbl.Goal.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) UpdateGoal(ctx context.Context, g Goal) (Goal, error) {
	var out Goal
	err := tbl.Goal.UPDATE().SET(
		tbl.Goal.Title.SET(String(g.Title)),
		tbl.Goal.WhyMd.SET(String(g.WhyMd)),
		tbl.Goal.Status.SET(String(string(g.Status))),
		tbl.Goal.TargetOn.SET(dateOrNull(g.TargetOn)),
		tbl.Goal.TargetTime.SET(clockOrNull(clockOn(g.TargetOn, g.TargetTime))),
		tbl.Goal.UpdatedAt.SET(TimestampzExp(NOW())),
	).WHERE(tbl.Goal.ID.EQ(Int64(g.ID))).RETURNING(goalCols).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

// LinkGoalCommitments links those of ids that are still open and have no goal to the goal, and clears
// the goal's offered links. It returns how many it linked.
func (s *Store) LinkGoalCommitments(ctx context.Context, goalID int64, ids []int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.ExecContext(ctx, `UPDATE commitment SET goal_id = $1 WHERE id = ANY($2) AND status = 'active' AND goal_id IS NULL`, goalID, pq.Int64Array(ids))
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE goal SET link_commitment_ids = '{}' WHERE id = $1`, goalID); err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), tx.Commit()
}

func (s *Store) DeleteGoal(ctx context.Context, id int64) error {
	_, err := tbl.Goal.DELETE().WHERE(tbl.Goal.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

// --- profile suggestions

type ProfileSuggestion struct {
	ID           int64          `alias:"profile_suggestion.id" json:"id"`
	SessionID    *int64         `alias:"profile_suggestion.session_id" json:"session_id"`
	DocumentID   *int64         `alias:"profile_suggestion.document_id" json:"document_id"`
	Kind         SuggestionKind `alias:"profile_suggestion.kind" json:"kind"` // about | timeline | identity | person
	AboutText    string         `alias:"profile_suggestion.about_text" json:"about_text"`
	OccurredOn   *Day           `alias:"profile_suggestion.occurred_on" json:"occurred_on"`
	OccurredTime *Clock         `alias:"profile_suggestion.occurred_time" json:"occurred_time"` // refines OccurredOn
	PeriodLabel  string         `alias:"profile_suggestion.period_label" json:"period_label"`
	Title        string         `alias:"profile_suggestion.title" json:"title"`
	BodyMd       string         `alias:"profile_suggestion.body_md" json:"body_md"`
	Category     string         `alias:"profile_suggestion.category" json:"category"`
	// Fields holds an identity or person suggestion's proposed values (Identity or PersonFields).
	Fields   json.RawMessage `alias:"profile_suggestion.fields" json:"fields"`
	PersonID *int64          `alias:"profile_suggestion.person_id" json:"person_id"` // nil: a new person
	// CommitmentID is the commitment a commitment suggestion changes (its Fields are a CommitmentChange).
	CommitmentID *int64           `alias:"profile_suggestion.commitment_id" json:"commitment_id"`
	Reason       string           `alias:"profile_suggestion.reason" json:"reason"`
	Status       SuggestionStatus `alias:"profile_suggestion.status" json:"status"`
	CreatedAt    time.Time        `alias:"profile_suggestion.created_at" json:"created_at"`
}

var suggestionCols = ColumnList{tbl.ProfileSuggestion.ID, tbl.ProfileSuggestion.SessionID, tbl.ProfileSuggestion.DocumentID, tbl.ProfileSuggestion.Kind,
	tbl.ProfileSuggestion.AboutText, tbl.ProfileSuggestion.OccurredOn, tbl.ProfileSuggestion.OccurredTime, tbl.ProfileSuggestion.PeriodLabel, tbl.ProfileSuggestion.Title,
	tbl.ProfileSuggestion.BodyMd, tbl.ProfileSuggestion.Category, tbl.ProfileSuggestion.Fields, tbl.ProfileSuggestion.PersonID, tbl.ProfileSuggestion.CommitmentID, tbl.ProfileSuggestion.Reason, tbl.ProfileSuggestion.Status, tbl.ProfileSuggestion.CreatedAt}

func (s *Store) CreateSuggestion(ctx context.Context, p ProfileSuggestion) (ProfileSuggestion, error) {
	t := tbl.ProfileSuggestion
	var out ProfileSuggestion
	fields := string(p.Fields)
	if fields == "" {
		fields = "{}"
	}
	err := t.INSERT(t.SessionID, t.DocumentID, t.Kind, t.AboutText, t.OccurredOn, t.OccurredTime, t.PeriodLabel, t.Title, t.BodyMd, t.Category, t.Fields, t.PersonID, t.CommitmentID, t.Reason).
		MODEL(model.ProfileSuggestion{SessionID: p.SessionID, DocumentID: p.DocumentID, Kind: string(p.Kind), AboutText: p.AboutText, OccurredOn: timePtr(p.OccurredOn), OccurredTime: clockPtr(clockOn(p.OccurredOn, p.OccurredTime)),
			PeriodLabel: p.PeriodLabel, Title: p.Title, BodyMd: p.BodyMd, Category: p.Category, Fields: fields, PersonID: p.PersonID, CommitmentID: p.CommitmentID, Reason: p.Reason}).
		RETURNING(suggestionCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// SuggestionFilter narrows Suggestions; zero fields don't filter.
type SuggestionFilter struct {
	Status    string
	SessionID int64
}

func (s *Store) Suggestions(ctx context.Context, f SuggestionFilter) ([]ProfileSuggestion, error) {
	t := tbl.ProfileSuggestion
	cond := Bool(true)
	if f.Status != "" {
		cond = cond.AND(t.Status.EQ(String(f.Status)))
	}
	if f.SessionID != 0 {
		cond = cond.AND(t.SessionID.EQ(Int64(f.SessionID)))
	}
	out := []ProfileSuggestion{}
	err := SELECT(suggestionCols).FROM(t).WHERE(cond).ORDER_BY(t.CreatedAt.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Suggestion(ctx context.Context, id int64) (ProfileSuggestion, error) {
	var out ProfileSuggestion
	err := SELECT(suggestionCols).FROM(tbl.ProfileSuggestion).WHERE(tbl.ProfileSuggestion.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

// ResolveSuggestion records the user's decision on a proposed suggestion, saving p's
// (possibly edited) fields. Accepting appends to About me or adds a timeline event in
// the same transaction, so a suggestion is applied at most once.
func (s *Store) ResolveSuggestion(ctx context.Context, p ProfileSuggestion) (ProfileSuggestion, error) {
	t := tbl.ProfileSuggestion
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProfileSuggestion{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	var out ProfileSuggestion
	err = t.UPDATE().SET(
		t.AboutText.SET(String(p.AboutText)),
		t.OccurredOn.SET(dateOrNull(p.OccurredOn)),
		t.OccurredTime.SET(clockOrNull(clockOn(p.OccurredOn, p.OccurredTime))),
		t.PeriodLabel.SET(String(p.PeriodLabel)),
		t.Title.SET(String(p.Title)),
		t.BodyMd.SET(String(p.BodyMd)),
		t.Category.SET(String(p.Category)),
		t.Fields.SET(Json(string(p.Fields))),
		t.Status.SET(String(string(p.Status))),
	).WHERE(t.ID.EQ(Int64(p.ID)).AND(t.Status.EQ(String("proposed")))).RETURNING(suggestionCols).QueryContext(ctx, tx, &out)
	if err != nil {
		if errors.Is(notFound(err), ErrNotFound) {
			if _, err := s.Suggestion(ctx, p.ID); err != nil {
				return ProfileSuggestion{}, err
			}
			return ProfileSuggestion{}, ErrResolved
		}
		return ProfileSuggestion{}, err
	}
	if out.Status == "accepted" {
		switch out.Kind {
		case "about":
			var cur Profile
			if err := SELECT(tbl.Profile.AboutMd).FROM(tbl.Profile).WHERE(tbl.Profile.ID.EQ(Int16(1))).FOR(UPDATE()).QueryContext(ctx, tx, &cur); err != nil {
				return ProfileSuggestion{}, err
			}
			about := strings.TrimSpace(out.AboutText)
			if prev := strings.TrimRight(cur.AboutMd, "\n "); prev != "" {
				about = prev + "\n\n" + about
			}
			if _, err := tbl.Profile.UPDATE(tbl.Profile.AboutMd, tbl.Profile.UpdatedAt).SET(String(about), NOW()).
				WHERE(tbl.Profile.ID.EQ(Int16(1))).ExecContext(ctx, tx); err != nil {
				return ProfileSuggestion{}, err
			}
		case "identity":
			if err := applyIdentity(ctx, tx, out.Fields); err != nil {
				return ProfileSuggestion{}, err
			}
		case "person":
			if err := applyPerson(ctx, tx, out.PersonID, out.Fields); err != nil {
				return ProfileSuggestion{}, err
			}
		case "term":
			if err := applyTerm(ctx, tx, out.Fields); err != nil {
				return ProfileSuggestion{}, err
			}
		case "commitment":
			if err := applyCommitmentChange(ctx, tx, out.CommitmentID, out.Fields); err != nil {
				return ProfileSuggestion{}, err
			}
		case "timeline":
			if _, err := tbl.TimelineEvent.INSERT(tbl.TimelineEvent.OccurredOn, tbl.TimelineEvent.OccurredTime, tbl.TimelineEvent.PeriodLabel, tbl.TimelineEvent.Title, tbl.TimelineEvent.BodyMd, tbl.TimelineEvent.Category).
				MODEL(model.TimelineEvent{OccurredOn: timePtr(out.OccurredOn), OccurredTime: clockPtr(out.OccurredTime), PeriodLabel: out.PeriodLabel, Title: out.Title, BodyMd: out.BodyMd, Category: out.Category}).
				ExecContext(ctx, tx); err != nil {
				return ProfileSuggestion{}, err
			}
		}
	}
	return out, tx.Commit()
}

// RefreshSuggestion replaces a still-pending card's proposed values and shows it in
// sessionID, so a revised suggestion updates the card instead of stacking a second.
func (s *Store) RefreshSuggestion(ctx context.Context, id, sessionID int64, fields json.RawMessage, reason string) (ProfileSuggestion, error) {
	t := tbl.ProfileSuggestion
	var out ProfileSuggestion
	err := t.UPDATE(t.SessionID, t.Fields, t.Reason).SET(Int64(sessionID), Json(string(fields)), String(reason)).
		WHERE(t.ID.EQ(Int64(id)).AND(t.Status.EQ(String("proposed")))).RETURNING(suggestionCols).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

// MoveSuggestion shows a still-pending suggestion in another session, so a card the
// user never saw (made elsewhere) appears where they are.
func (s *Store) MoveSuggestion(ctx context.Context, id, sessionID int64) (ProfileSuggestion, error) {
	t := tbl.ProfileSuggestion
	var out ProfileSuggestion
	err := t.UPDATE(t.SessionID).SET(Int64(sessionID)).WHERE(t.ID.EQ(Int64(id)).AND(t.Status.EQ(String("proposed")))).
		RETURNING(suggestionCols).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}
