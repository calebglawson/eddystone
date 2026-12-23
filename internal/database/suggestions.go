package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"eddystone/.gen/eddystone/public/model"
	tbl "eddystone/.gen/eddystone/public/table"
	"eddystone/.gen/eddystone/public/view"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/lib/pq"
)

// ErrResolved means a suggestion was already accepted or dismissed.
var ErrResolved = errors.New("suggestion was already resolved")

// Suggestion is a card Eddy proposes for the user to accept, edit or dismiss. Each kind has
// its own table; this is the row as the suggestion view reads it back, in one shape.
type Suggestion struct {
	ID           int64          `alias:"suggestion.id" json:"id"`
	SessionID    *int64         `alias:"suggestion.session_id" json:"session_id"`
	DocumentID   *int64         `alias:"suggestion.document_id" json:"document_id"`
	Kind         SuggestionKind `alias:"suggestion.kind" json:"kind"`
	AboutText    string         `alias:"suggestion.about_text" json:"about_text"`
	OccurredOn   *Day           `alias:"suggestion.occurred_on" json:"occurred_on"`
	OccurredTime *Clock         `alias:"suggestion.occurred_time" json:"occurred_time"` // refines OccurredOn
	PeriodLabel  string         `alias:"suggestion.period_label" json:"period_label"`
	Title        string         `alias:"suggestion.title" json:"title"`
	BodyMd       string         `alias:"suggestion.body_md" json:"body_md"`
	Category     string         `alias:"suggestion.category" json:"category"`
	// Fields holds an identity, person, term or commitment suggestion's proposed values
	// (Identity, PersonFields, TermFields or CommitmentChange).
	Fields   json.RawMessage `alias:"suggestion.fields" json:"fields"`
	PersonID *int64          `alias:"suggestion.person_id" json:"person_id"` // nil: a new person
	// CommitmentID is the commitment a commitment suggestion changes.
	CommitmentID *int64 `alias:"suggestion.commitment_id" json:"commitment_id"`
	// TimelineEventID is the event a timeline suggestion changes; nil adds a new one.
	TimelineEventID *int64           `alias:"suggestion.timeline_event_id" json:"timeline_event_id"`
	Reason          string           `alias:"suggestion.reason" json:"reason"`
	Status          SuggestionStatus `alias:"suggestion.status" json:"status"`
	CreatedAt       time.Time        `alias:"suggestion.created_at" json:"created_at"`
}

// suggestionTables are the tables behind the suggestion view, one per kind.
var suggestionTables = []string{"about_suggestion", "timeline_suggestion", "identity_suggestion", "person_suggestion", "term_suggestion", "commitment_suggestion"}

// kindRow is a suggestion's own columns in its kind's table, and how accepting it applies.
type kindRow struct {
	table string
	cols  []string
	vals  []any
	apply func(ctx context.Context, tx *sql.Tx) error
}

// suggestionRow reads p's kind-specific values (its Fields, for the kinds that use them).
func suggestionRow(p Suggestion) (kindRow, error) {
	fields := p.Fields
	if len(fields) == 0 || string(fields) == "null" {
		fields = json.RawMessage("{}")
	}
	switch p.Kind {
	case SuggestionKindAbout:
		return kindRow{table: "about_suggestion", cols: []string{"about_text"}, vals: []any{p.AboutText},
			apply: func(ctx context.Context, tx *sql.Tx) error { return applyAbout(ctx, tx, p.AboutText) }}, nil
	case SuggestionKindTimeline:
		at := clockOn(p.OccurredOn, p.OccurredTime)
		return kindRow{table: "timeline_suggestion",
			cols: []string{"occurred_on", "occurred_time", "period_label", "title", "body_md", "category", "timeline_event_id"},
			vals: []any{p.OccurredOn, at, p.PeriodLabel, p.Title, p.BodyMd, p.Category, p.TimelineEventID},
			apply: func(ctx context.Context, tx *sql.Tx) error {
				e := model.TimelineEvent{OccurredOn: timePtr(p.OccurredOn), OccurredTime: clockPtr(at), PeriodLabel: p.PeriodLabel, Title: p.Title, BodyMd: p.BodyMd, Category: p.Category}
				cols := ColumnList{tbl.TimelineEvent.OccurredOn, tbl.TimelineEvent.OccurredTime, tbl.TimelineEvent.PeriodLabel, tbl.TimelineEvent.Title, tbl.TimelineEvent.BodyMd, tbl.TimelineEvent.Category}
				if p.TimelineEventID == nil {
					_, err := tbl.TimelineEvent.INSERT(cols).MODEL(e).ExecContext(ctx, tx)
					return err
				}
				return affected(tbl.TimelineEvent.UPDATE(cols).MODEL(e).WHERE(tbl.TimelineEvent.ID.EQ(Int64(*p.TimelineEventID))).ExecContext(ctx, tx))
			}}, nil
	case SuggestionKindIdentity:
		var f Identity
		if err := json.Unmarshal(fields, &f); err != nil {
			return kindRow{}, err
		}
		return kindRow{table: "identity_suggestion",
			cols:  []string{"name", "say_as", "pronouns", "gender_identity", "assistant_name"},
			vals:  []any{f.Name, f.SayAs, f.Pronouns, f.GenderIdentity, f.AssistantName},
			apply: func(ctx context.Context, tx *sql.Tx) error { return applyIdentity(ctx, tx, f) }}, nil
	case SuggestionKindPerson:
		var f PersonFields
		if err := json.Unmarshal(fields, &f); err != nil {
			return kindRow{}, err
		}
		mode := ""
		if f.NotesMode == "replace" {
			mode = "replace"
		}
		return kindRow{table: "person_suggestion",
			cols:  []string{"person_id", "name", "aliases", "heard_as", "say_as", "relationship", "pronouns", "gender_identity", "notes", "notes_mode"},
			vals:  []any{p.PersonID, f.Name, textArray(f.Aliases), textArray(f.HeardAs), f.SayAs, f.Relationship, f.Pronouns, f.GenderIdentity, f.Notes, mode},
			apply: func(ctx context.Context, tx *sql.Tx) error { return applyPerson(ctx, tx, p.PersonID, f) }}, nil
	case SuggestionKindTerm:
		var f TermFields
		if err := json.Unmarshal(fields, &f); err != nil {
			return kindRow{}, err
		}
		return kindRow{table: "term_suggestion", cols: []string{"term", "say_as", "heard_as"}, vals: []any{f.Term, f.SayAs, textArray(f.HeardAs)},
			apply: func(ctx context.Context, tx *sql.Tx) error { return applyTerm(ctx, tx, f) }}, nil
	case SuggestionKindCommitment:
		var ch CommitmentChange
		if p.CommitmentID == nil || json.Unmarshal(fields, &ch) != nil {
			return kindRow{}, errors.New("malformed commitment suggestion")
		}
		return kindRow{table: "commitment_suggestion",
			cols: []string{"commitment_id", "new_status", "outcome_md", "helpfulness", "description", "due_on", "due_time", "goal_id", "skill_slug"},
			vals: []any{*p.CommitmentID, ch.Status, ch.OutcomeMd, ch.Helpfulness, ch.Description, ch.DueOn, ch.DueTime, ch.GoalID, ch.SkillSlug},
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return applyCommitmentChange(ctx, tx, *p.CommitmentID, ch)
			}}, nil
	}
	return kindRow{}, fmt.Errorf("unknown suggestion kind %q", p.Kind)
}

// textArray keeps a nil list from becoming NULL in a NOT NULL text[] column.
func textArray(list []string) pq.StringArray {
	if list == nil {
		return pq.StringArray{}
	}
	return list
}

// assignments is "a = $n, b = $n+1, ..." for cols, numbering from first.
func assignments(cols []string, first int) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = fmt.Sprintf("%s = $%d", c, first+i)
	}
	return strings.Join(parts, ", ")
}

func (s *Store) CreateSuggestion(ctx context.Context, p Suggestion) (Suggestion, error) {
	row, err := suggestionRow(p)
	if err != nil {
		return Suggestion{}, err
	}
	cols := append([]string{"session_id", "document_id", "reason"}, row.cols...)
	vals := append([]any{p.SessionID, p.DocumentID, p.Reason}, row.vals...)
	marks := make([]string, len(cols))
	for i := range marks {
		marks[i] = fmt.Sprintf("$%d", i+1)
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `INSERT INTO `+row.table+` (`+strings.Join(cols, ", ")+`) VALUES (`+strings.Join(marks, ", ")+`) RETURNING id`, vals...).Scan(&id)
	if err != nil {
		return Suggestion{}, err
	}
	return s.Suggestion(ctx, id)
}

// SuggestionFilter narrows Suggestions; zero fields don't filter.
type SuggestionFilter struct {
	Status    string
	SessionID int64
}

func (s *Store) Suggestions(ctx context.Context, f SuggestionFilter) ([]Suggestion, error) {
	v := view.Suggestion
	cond := Bool(true)
	if f.Status != "" {
		cond = cond.AND(v.Status.EQ(String(f.Status)))
	}
	if f.SessionID != 0 {
		cond = cond.AND(v.SessionID.EQ(Int64(f.SessionID)))
	}
	out := []Suggestion{}
	err := SELECT(v.AllColumns).FROM(v).WHERE(cond).ORDER_BY(v.CreatedAt.ASC(), v.ID.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Suggestion(ctx context.Context, id int64) (Suggestion, error) {
	return suggestionIn(ctx, s.db, id)
}

func suggestionIn(ctx context.Context, q qrm.Queryable, id int64) (Suggestion, error) {
	var out Suggestion
	err := SELECT(view.Suggestion.AllColumns).FROM(view.Suggestion).WHERE(view.Suggestion.ID.EQ(Int64(id))).QueryContext(ctx, q, &out)
	return out, notFound(err)
}

// ResolveSuggestion records the user's decision on a proposed suggestion, saving p's
// (possibly edited) values. Accepting applies it (About me, the timeline, a person, ...)
// in the same transaction, so a suggestion is applied at most once.
func (s *Store) ResolveSuggestion(ctx context.Context, p Suggestion) (Suggestion, error) {
	cur, err := s.Suggestion(ctx, p.ID)
	if err != nil {
		return Suggestion{}, err
	}
	// The kind and what it points at are the card's own; only its values can be edited.
	p.Kind, p.PersonID, p.CommitmentID, p.TimelineEventID = cur.Kind, cur.PersonID, cur.CommitmentID, cur.TimelineEventID
	row, err := suggestionRow(p)
	if err != nil {
		return Suggestion{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Suggestion{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	n := len(row.cols)
	res, err := tx.ExecContext(ctx, `UPDATE `+row.table+` SET `+assignments(row.cols, 1)+fmt.Sprintf(`, status = $%d WHERE id = $%d AND status = 'proposed'`, n+1, n+2),
		append(row.vals, string(p.Status), p.ID)...)
	if err != nil {
		return Suggestion{}, err
	}
	if changed, _ := res.RowsAffected(); changed == 0 {
		return Suggestion{}, ErrResolved
	}
	if p.Status == SuggestionStatusAccepted {
		if err := row.apply(ctx, tx); err != nil {
			return Suggestion{}, err
		}
	}
	out, err := suggestionIn(ctx, tx, p.ID)
	if err != nil {
		return Suggestion{}, err
	}
	return out, tx.Commit()
}

// applyAbout appends an accepted line to About me.
func applyAbout(ctx context.Context, tx *sql.Tx, text string) error {
	var cur Profile
	if err := SELECT(tbl.Profile.AboutMd).FROM(tbl.Profile).WHERE(tbl.Profile.ID.EQ(Int16(1))).FOR(UPDATE()).QueryContext(ctx, tx, &cur); err != nil {
		return err
	}
	about := strings.TrimSpace(text)
	if prev := strings.TrimRight(cur.AboutMd, "\n "); prev != "" {
		about = prev + "\n\n" + about
	}
	_, err := tbl.Profile.UPDATE(tbl.Profile.AboutMd, tbl.Profile.UpdatedAt).SET(String(about), NOW()).
		WHERE(tbl.Profile.ID.EQ(Int16(1))).ExecContext(ctx, tx)
	return err
}

// RefreshSuggestion replaces a still-pending card's proposed values and shows it in
// sessionID, so a revised suggestion updates the card instead of stacking a second.
func (s *Store) RefreshSuggestion(ctx context.Context, id, sessionID int64, fields json.RawMessage, reason string) (Suggestion, error) {
	cur, err := s.Suggestion(ctx, id)
	if err != nil {
		return Suggestion{}, err
	}
	cur.Fields = fields
	row, err := suggestionRow(cur)
	if err != nil {
		return Suggestion{}, err
	}
	n := len(row.cols)
	res, err := s.db.ExecContext(ctx, `UPDATE `+row.table+` SET `+assignments(row.cols, 1)+fmt.Sprintf(`, session_id = $%d, reason = $%d WHERE id = $%d AND status = 'proposed'`, n+1, n+2, n+3),
		append(row.vals, sessionID, reason, id)...)
	if err != nil {
		return Suggestion{}, err
	}
	if changed, _ := res.RowsAffected(); changed == 0 {
		return Suggestion{}, ErrNotFound
	}
	return s.Suggestion(ctx, id)
}

// MoveSuggestion shows a still-pending suggestion in another session, so a card the
// user never saw (made elsewhere) appears where they are.
func (s *Store) MoveSuggestion(ctx context.Context, id, sessionID int64) (Suggestion, error) {
	cur, err := s.Suggestion(ctx, id)
	if err != nil {
		return Suggestion{}, err
	}
	row, err := suggestionRow(cur)
	if err != nil {
		return Suggestion{}, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE `+row.table+` SET session_id = $1 WHERE id = $2 AND status = 'proposed'`, sessionID, id)
	if err != nil {
		return Suggestion{}, err
	}
	if changed, _ := res.RowsAffected(); changed == 0 {
		return Suggestion{}, ErrNotFound
	}
	return s.Suggestion(ctx, id)
}
