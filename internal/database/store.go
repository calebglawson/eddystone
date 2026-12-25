package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"eddystone/.gen/eddystone/public/model"
	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/lib/pq"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db *sql.DB
	// Embedder adds search by meaning; nil when embed_url isn't set.
	Embedder Embedder `json:"-"`
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func notFound(err error) error {
	if errors.Is(err, qrm.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Rows are scanned straight into these API shapes via jet's alias tags.

type Profile struct {
	AboutMd   string `alias:"profile.about_md" json:"about_md"`
	Identity  `tstype:",extends"`
	UpdatedAt time.Time `alias:"profile.updated_at" json:"updated_at"`
}

// Identity is who the user is and what they call Eddy. SayAs is a sounds-like
// respelling of Name for the read-aloud voice.
type Identity struct {
	Name           string `alias:"profile.name" json:"name"`
	SayAs          string `alias:"profile.say_as" json:"say_as"`
	Pronouns       string `alias:"profile.pronouns" json:"pronouns"`
	GenderIdentity string `alias:"profile.gender_identity" json:"gender_identity"`
	AssistantName  string `alias:"profile.assistant_name" json:"assistant_name"`
}

type TimelineEvent struct {
	ID         int64 `alias:"timeline_event.id" json:"id"`
	OccurredOn *Day  `alias:"timeline_event.occurred_on" json:"occurred_on"`
	// OccurredTime refines OccurredOn when the time of day is known.
	OccurredTime *Clock `alias:"timeline_event.occurred_time" json:"occurred_time"`
	PeriodLabel  string `alias:"timeline_event.period_label" json:"period_label"`
	Title        string `alias:"timeline_event.title" json:"title"`
	BodyMd       string `alias:"timeline_event.body_md" json:"body_md"`
	Category     string `alias:"timeline_event.category" json:"category"`
}

type QuestionnaireResponse struct {
	ID                int64     `alias:"instrument_response.id" json:"id"`
	QuestionnaireCode string    `alias:"instrument_response.instrument_code" json:"questionnaire_code"`
	Scores            Scores    `alias:"instrument_response.scores" json:"scores"`
	CompletedAt       time.Time `alias:"instrument_response.completed_at" json:"completed_at"`
	ExplanationMd     *string   `alias:"instrument_response.explanation_md" json:"explanation_md"`
}

type Session struct {
	ID        int64       `alias:"session.id" json:"id"`
	Title     string      `alias:"session.title" json:"title"`
	StartedAt time.Time   `alias:"session.started_at" json:"started_at"`
	EndedAt   *time.Time  `alias:"session.ended_at" json:"ended_at"`
	Kind      SessionKind `alias:"session.kind" json:"kind"` // regular | setup
	// DocumentID is the transcript or conversation this session debriefs, if any.
	DocumentID *int64 `alias:"session.document_id" json:"document_id"`
}

type Message struct {
	ID     int64           `alias:"message.id" json:"id"`
	Role   MessageRole     `alias:"message.role" json:"role"`
	Text   string          `alias:"message.text" json:"text"`
	Blocks json.RawMessage `alias:"message.blocks" json:"-"`
	// ToolNotes are the labels of the tools this assistant turn ran, in order.
	ToolNotes pq.StringArray `alias:"message.tool_notes" json:"tool_notes"`
	// Context is the session state sent to the model right before this assistant turn; "" for none.
	Context   string    `alias:"message.context" json:"-"`
	CreatedAt time.Time `alias:"message.created_at" json:"created_at"`
	// Cue marks a turn the user didn't type, such as deciding on cards: it has no
	// text, but the reply after it answers it. Set by the session detail, not stored.
	Cue bool `json:"cue,omitempty"`
}

type Note struct {
	SessionID       int64          `alias:"session_note.session_id" json:"session_id"`
	SummaryMd       string         `alias:"session_note.summary_md" json:"summary_md"`
	Themes          pq.StringArray `alias:"session_note.themes" json:"themes"`
	Feelings        Feelings       `alias:"session_note.feelings" json:"feelings"`
	SkillsDiscussed pq.StringArray `alias:"session_note.skills_discussed" json:"skills_discussed"`
	CreatedAt       time.Time      `alias:"session_note.created_at" json:"created_at"`
}

type Commitment struct {
	ID          int64   `alias:"commitment.id" json:"id"`
	SessionID   *int64  `alias:"commitment.session_id" json:"session_id"` // nil for ones the user added
	SkillSlug   *string `alias:"commitment.skill_slug" json:"skill_slug"`
	Description string  `alias:"commitment.description" json:"description"`
	DueOn       *Day    `alias:"commitment.due_on" json:"due_on"`
	// DueTime refines DueOn: due at that time on the user's clock instead of by the end of the day.
	DueTime      *Clock           `alias:"commitment.due_time" json:"due_time"`
	Status       CommitmentStatus `alias:"commitment.status" json:"status"`
	OutcomeMd    *string          `alias:"commitment.outcome_md" json:"outcome_md"`
	Helpfulness  *int16           `alias:"commitment.helpfulness" json:"helpfulness"`
	FollowedUpAt *time.Time       `alias:"commitment.followed_up_at" json:"followed_up_at"`
	GoalID       *int64           `alias:"commitment.goal_id" json:"goal_id"`
	// TargetTimes is how many times practiced it asks for, when it names a number.
	TargetTimes *int32 `alias:"commitment.target_reps" json:"target_times"`
	// LaterReviewOn is when to look at a Later one again; the morning digest names it then.
	LaterReviewOn *Day      `alias:"commitment.someday_review_on" json:"later_review_on"`
	CreatedAt     time.Time `alias:"commitment.created_at" json:"created_at"`
}

// --- profile & timeline

var profileCols = ColumnList{tbl.Profile.AboutMd, tbl.Profile.Name, tbl.Profile.SayAs, tbl.Profile.Pronouns, tbl.Profile.GenderIdentity, tbl.Profile.AssistantName, tbl.Profile.UpdatedAt}

func (s *Store) Profile(ctx context.Context) (Profile, error) {
	var p Profile
	err := SELECT(profileCols).FROM(tbl.Profile).QueryContext(ctx, s.db, &p)
	return p, err
}

func (s *Store) UpdateProfile(ctx context.Context, about string) (Profile, error) {
	var p Profile
	err := tbl.Profile.UPDATE(tbl.Profile.AboutMd, tbl.Profile.UpdatedAt).SET(String(about), NOW()).
		WHERE(tbl.Profile.ID.EQ(Int16(1))).RETURNING(profileCols).QueryContext(ctx, s.db, &p)
	return p, err
}

// UpdateIdentity replaces the identity fields; an empty assistant name means Eddy.
func (s *Store) UpdateIdentity(ctx context.Context, id Identity) (Profile, error) {
	id = id.Clean()
	t := tbl.Profile
	var p Profile
	err := t.UPDATE(t.Name, t.SayAs, t.Pronouns, t.GenderIdentity, t.AssistantName, t.UpdatedAt).
		SET(String(id.Name), String(id.SayAs), String(id.Pronouns), String(id.GenderIdentity), String(id.AssistantName), NOW()).
		WHERE(t.ID.EQ(Int16(1))).RETURNING(profileCols).QueryContext(ctx, s.db, &p)
	return p, err
}

// Clean trims every field and defaults the assistant's name to Eddy.
func (id Identity) Clean() Identity {
	id.Name, id.SayAs, id.Pronouns, id.GenderIdentity = strings.TrimSpace(id.Name), strings.TrimSpace(id.SayAs), strings.TrimSpace(id.Pronouns), strings.TrimSpace(id.GenderIdentity)
	if id.AssistantName = strings.TrimSpace(id.AssistantName); id.AssistantName == "" {
		id.AssistantName = "Eddy"
	}
	return id
}

var timelineCols = ColumnList{tbl.TimelineEvent.ID, tbl.TimelineEvent.OccurredOn, tbl.TimelineEvent.OccurredTime, tbl.TimelineEvent.PeriodLabel, tbl.TimelineEvent.Title, tbl.TimelineEvent.BodyMd, tbl.TimelineEvent.Category}

func (s *Store) Timeline(ctx context.Context) ([]TimelineEvent, error) {
	out := []TimelineEvent{}
	err := SELECT(timelineCols).FROM(tbl.TimelineEvent).
		ORDER_BY(tbl.TimelineEvent.OccurredOn.ASC().NULLS_LAST(), tbl.TimelineEvent.OccurredTime.ASC().NULLS_LAST(), tbl.TimelineEvent.ID.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) CreateTimelineEvent(ctx context.Context, e TimelineEvent) (TimelineEvent, error) {
	var out TimelineEvent
	err := tbl.TimelineEvent.INSERT(tbl.TimelineEvent.OccurredOn, tbl.TimelineEvent.OccurredTime, tbl.TimelineEvent.PeriodLabel, tbl.TimelineEvent.Title, tbl.TimelineEvent.BodyMd, tbl.TimelineEvent.Category).
		MODEL(model.TimelineEvent{OccurredOn: timePtr(e.OccurredOn), OccurredTime: clockPtr(clockOn(e.OccurredOn, e.OccurredTime)), PeriodLabel: e.PeriodLabel, Title: e.Title, BodyMd: e.BodyMd, Category: e.Category}).
		RETURNING(timelineCols).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) UpdateTimelineEvent(ctx context.Context, e TimelineEvent) (TimelineEvent, error) {
	var out TimelineEvent
	err := tbl.TimelineEvent.UPDATE(tbl.TimelineEvent.OccurredOn, tbl.TimelineEvent.OccurredTime, tbl.TimelineEvent.PeriodLabel, tbl.TimelineEvent.Title, tbl.TimelineEvent.BodyMd, tbl.TimelineEvent.Category).
		MODEL(model.TimelineEvent{OccurredOn: timePtr(e.OccurredOn), OccurredTime: clockPtr(clockOn(e.OccurredOn, e.OccurredTime)), PeriodLabel: e.PeriodLabel, Title: e.Title, BodyMd: e.BodyMd, Category: e.Category}).
		WHERE(tbl.TimelineEvent.ID.EQ(Int64(e.ID))).RETURNING(timelineCols).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) DeleteTimelineEvent(ctx context.Context, id int64) error {
	_, err := tbl.TimelineEvent.DELETE().WHERE(tbl.TimelineEvent.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

// --- instruments

var responseCols = ColumnList{tbl.InstrumentResponse.ID, tbl.InstrumentResponse.InstrumentCode, tbl.InstrumentResponse.Scores, tbl.InstrumentResponse.CompletedAt, tbl.InstrumentResponse.ExplanationMd}

func (s *Store) SaveQuestionnaireResponse(ctx context.Context, code string, answers, scores any) (QuestionnaireResponse, error) {
	a, err := json.Marshal(answers)
	if err != nil {
		return QuestionnaireResponse{}, err
	}
	sc, err := json.Marshal(scores)
	if err != nil {
		return QuestionnaireResponse{}, err
	}
	var out QuestionnaireResponse
	err = tbl.InstrumentResponse.INSERT(tbl.InstrumentResponse.InstrumentCode, tbl.InstrumentResponse.Answers, tbl.InstrumentResponse.Scores).
		VALUES(code, string(a), string(sc)).RETURNING(responseCols).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) QuestionnaireResponses(ctx context.Context) ([]QuestionnaireResponse, error) {
	out := []QuestionnaireResponse{}
	err := SELECT(responseCols).FROM(tbl.InstrumentResponse).ORDER_BY(tbl.InstrumentResponse.CompletedAt.DESC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// QuestionnaireAnswers are the raw answers of every response, by response id.
func (s *Store) QuestionnaireAnswers(ctx context.Context) (map[int64]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, answers FROM instrument_response`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := map[int64]json.RawMessage{}
	for rows.Next() {
		var id int64
		var answers []byte
		if err := rows.Scan(&id, &answers); err != nil {
			return nil, err
		}
		out[id] = answers
	}
	return out, rows.Err()
}

func (s *Store) LatestQuestionnaireResponse(ctx context.Context, code string) (*QuestionnaireResponse, error) {
	var out QuestionnaireResponse
	err := SELECT(responseCols).FROM(tbl.InstrumentResponse).WHERE(tbl.InstrumentResponse.InstrumentCode.EQ(String(code))).
		ORDER_BY(tbl.InstrumentResponse.CompletedAt.DESC()).LIMIT(1).QueryContext(ctx, s.db, &out)
	if errors.Is(err, qrm.ErrNoRows) {
		return nil, nil
	}
	return &out, err
}

// --- sessions & messages

var sessionCols = ColumnList{tbl.Session.ID, tbl.Session.Title, tbl.Session.StartedAt, tbl.Session.EndedAt, tbl.Session.Kind, tbl.Session.DocumentID}

func (s *Store) CreateSession(ctx context.Context) (Session, error) {
	return s.CreateSessionOfKind(ctx, "regular")
}

// CreateSessionOfKind starts a regular or setup session.
func (s *Store) CreateSessionOfKind(ctx context.Context, kind string) (Session, error) {
	var out Session
	err := tbl.Session.INSERT(tbl.Session.Title, tbl.Session.Kind).VALUES("", kind).RETURNING(sessionCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// HasEndedSession reports whether any session has ended (the user is past their first).
func (s *Store) HasEndedSession(ctx context.Context) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM session WHERE ended_at IS NOT NULL)`).Scan(&ok)
	return ok, err
}

// Offer is a card Eddy showed in a session: choose a voice, take a questionnaire, or rate a feeling.
type Offer struct {
	ID        int64     `alias:"session_offer.id" json:"id"`
	Kind      OfferKind `alias:"session_offer.kind" json:"kind"`   // voice | questionnaire | rating
	Code      string    `alias:"session_offer.code" json:"code"`   // the questionnaire, or the feeling to rate
	About     string    `alias:"session_offer.about" json:"about"` // rating: the person or topic, if any
	CreatedAt time.Time `alias:"session_offer.created_at" json:"created_at"`
}

var offerCols = ColumnList{tbl.SessionOffer.ID, tbl.SessionOffer.Kind, tbl.SessionOffer.Code, tbl.SessionOffer.About, tbl.SessionOffer.CreatedAt}

func (s *Store) AddOffer(ctx context.Context, sessionID int64, kind, code, about string) (Offer, error) {
	var out Offer
	err := tbl.SessionOffer.INSERT(tbl.SessionOffer.SessionID, tbl.SessionOffer.Kind, tbl.SessionOffer.Code, tbl.SessionOffer.About).
		VALUES(sessionID, kind, code, about).RETURNING(offerCols).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Offers(ctx context.Context, sessionID int64) ([]Offer, error) {
	out := []Offer{}
	err := SELECT(offerCols).FROM(tbl.SessionOffer).WHERE(tbl.SessionOffer.SessionID.EQ(Int64(sessionID))).
		ORDER_BY(tbl.SessionOffer.ID.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// SessionListItem is a session with its note's themes and summary, when it has a note.
type SessionListItem struct {
	Session `tstype:",extends"`
	Themes  pq.StringArray `alias:"session_note.themes" json:"themes" tstype:"string[] | null"` // null without a note
	Summary *string        `alias:"session_note.summary_md" json:"summary_md"`
}

// Sessions lists every session, newest first, for browsing and filtering in the UI.
func (s *Store) Sessions(ctx context.Context) ([]SessionListItem, error) {
	out := []SessionListItem{}
	err := SELECT(sessionCols, tbl.SessionNote.Themes, tbl.SessionNote.SummaryMd).
		FROM(tbl.Session.LEFT_JOIN(tbl.SessionNote, tbl.SessionNote.SessionID.EQ(tbl.Session.ID))).
		ORDER_BY(tbl.Session.StartedAt.DESC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Session(ctx context.Context, id int64) (Session, error) {
	var out Session
	err := SELECT(sessionCols).FROM(tbl.Session).WHERE(tbl.Session.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

type NewMessage struct {
	Role      string
	Text      string
	Blocks    json.RawMessage
	ToolNotes []string
	Context   string `json:"-"`
}

var messageCols = ColumnList{tbl.Message.ID, tbl.Message.Role, tbl.Message.Text, tbl.Message.Blocks, tbl.Message.ToolNotes, tbl.Message.Context, tbl.Message.CreatedAt}

// AddMessages inserts turns in order within one transaction.
func (s *Store) AddMessages(ctx context.Context, sessionID int64, msgs ...NewMessage) ([]Message, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if err := tbl.Message.INSERT(tbl.Message.SessionID, tbl.Message.Role, tbl.Message.Text, tbl.Message.Blocks, tbl.Message.ToolNotes, tbl.Message.Context).
			VALUES(sessionID, m.Role, m.Text, string(m.Blocks), pq.StringArray(append([]string{}, m.ToolNotes...)), m.Context).
			RETURNING(messageCols).
			QueryContext(ctx, tx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

func (s *Store) Messages(ctx context.Context, sessionID int64) ([]Message, error) {
	out := []Message{}
	err := SELECT(messageCols).FROM(tbl.Message).
		WHERE(tbl.Message.SessionID.EQ(Int64(sessionID))).ORDER_BY(tbl.Message.ID.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// DeleteSession removes a session; messages, note, commitments, offers and
// suggestions cascade. hadNote reports whether a note existed, since only then
// can the client memory have drawn on it; the memory is then marked for a rebuild.
func (s *Store) DeleteSession(ctx context.Context, id int64) (hadNote bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM session_note WHERE session_id = $1)`, id).Scan(&hadNote); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM session WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	if hadNote {
		// updated_at too, so a memory being written from this session right now isn't saved.
		if _, err := tx.ExecContext(ctx, `UPDATE client_memory SET rebuild_pending = true, updated_at = now() WHERE id = 1`); err != nil {
			return false, err
		}
	}
	return hadNote, tx.Commit()
}

// EndSession stores the note, closes the session and marks it to be folded into the
// client memory in one transaction, so a retry after a failed note leaves no half-ended session.
func (s *Store) EndSession(ctx context.Context, id int64, title string, n Note) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if n.Feelings == nil {
		n.Feelings = Feelings{}
	}
	feelings, err := json.Marshal(n.Feelings)
	if err != nil {
		return err
	}
	if _, err := tbl.Session.UPDATE(tbl.Session.Title, tbl.Session.EndedAt, tbl.Session.MemoryPending).SET(String(title), NOW(), Bool(true)).
		WHERE(tbl.Session.ID.EQ(Int64(id))).ExecContext(ctx, tx); err != nil {
		return err
	}
	if _, err := tbl.SessionNote.INSERT(tbl.SessionNote.SessionID, tbl.SessionNote.SummaryMd, tbl.SessionNote.Themes, tbl.SessionNote.Feelings, tbl.SessionNote.SkillsDiscussed).
		VALUES(id, n.SummaryMd, n.Themes, string(feelings), n.SkillsDiscussed).
		ON_CONFLICT(tbl.SessionNote.SessionID).DO_UPDATE(SET(
		tbl.SessionNote.SummaryMd.SET(tbl.SessionNote.EXCLUDED.SummaryMd),
		tbl.SessionNote.Themes.SET(tbl.SessionNote.EXCLUDED.Themes),
		tbl.SessionNote.Feelings.SET(tbl.SessionNote.EXCLUDED.Feelings),
		tbl.SessionNote.SkillsDiscussed.SET(tbl.SessionNote.EXCLUDED.SkillsDiscussed),
	)).ExecContext(ctx, tx); err != nil {
		return err
	}
	// After the update, so a vector stored meanwhile for the old text goes too.
	if _, err := tx.ExecContext(ctx, `DELETE FROM passage_embedding WHERE session_note_id = $1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

var noteCols = ColumnList{tbl.SessionNote.SessionID, tbl.SessionNote.SummaryMd, tbl.SessionNote.Themes, tbl.SessionNote.Feelings, tbl.SessionNote.SkillsDiscussed, tbl.SessionNote.CreatedAt}

func (s *Store) Note(ctx context.Context, sessionID int64) (*Note, error) {
	var out Note
	err := SELECT(noteCols).FROM(tbl.SessionNote).WHERE(tbl.SessionNote.SessionID.EQ(Int64(sessionID))).QueryContext(ctx, s.db, &out)
	if errors.Is(err, qrm.ErrNoRows) {
		return nil, nil
	}
	return &out, err
}

type NoteWithSession struct {
	Session
	Note
}

// RecentNotes returns the newest n notes from sessions other than exclude.
func (s *Store) RecentNotes(ctx context.Context, exclude int64, n int64) ([]NoteWithSession, error) {
	out := []NoteWithSession{}
	err := SELECT(sessionCols, noteCols).FROM(tbl.SessionNote.INNER_JOIN(tbl.Session, tbl.Session.ID.EQ(tbl.SessionNote.SessionID))).
		WHERE(tbl.Session.ID.NOT_EQ(Int64(exclude))).ORDER_BY(tbl.Session.StartedAt.DESC()).LIMIT(n).QueryContext(ctx, s.db, &out)
	return out, err
}

// --- commitments

var commitmentCols = ColumnList{tbl.Commitment.ID, tbl.Commitment.SessionID, tbl.Commitment.SkillSlug, tbl.Commitment.Description, tbl.Commitment.DueOn,
	tbl.Commitment.DueTime, tbl.Commitment.Status, tbl.Commitment.OutcomeMd, tbl.Commitment.Helpfulness, tbl.Commitment.FollowedUpAt, tbl.Commitment.GoalID, tbl.Commitment.TargetReps, tbl.Commitment.SomedayReviewOn, tbl.Commitment.CreatedAt}

func (s *Store) CreateCommitment(ctx context.Context, sessionID int64, skill *string, description string, due *Day, dueTime *Clock, goalID *int64) (Commitment, error) {
	var out Commitment
	err := tbl.Commitment.INSERT(tbl.Commitment.SessionID, tbl.Commitment.SkillSlug, tbl.Commitment.Description, tbl.Commitment.DueOn, tbl.Commitment.DueTime, tbl.Commitment.GoalID).
		MODEL(model.Commitment{SessionID: &sessionID, SkillSlug: skill, Description: description, DueOn: timePtr(due), DueTime: clockPtr(clockOn(due, dueTime)), GoalID: goalID}).
		RETURNING(commitmentCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// AddCommitment saves one the user added themselves, tied to no session: active, or in
// Later when the active ones are at the cap.
func (s *Store) AddCommitment(ctx context.Context, skill *string, description string, due *Day, dueTime *Clock, goalID *int64) (Commitment, error) {
	var out Commitment
	status := CommitmentStatusActive
	if full, err := s.ActiveFull(ctx); err != nil {
		return out, err
	} else if full {
		status = CommitmentStatusLater
	}
	err := tbl.Commitment.INSERT(tbl.Commitment.SkillSlug, tbl.Commitment.Description, tbl.Commitment.DueOn, tbl.Commitment.DueTime, tbl.Commitment.GoalID, tbl.Commitment.Status).
		MODEL(model.Commitment{SkillSlug: skill, Description: description, DueOn: timePtr(due), DueTime: clockPtr(clockOn(due, dueTime)), GoalID: goalID, Status: string(status)}).
		RETURNING(commitmentCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// Commitments filters by any of statuses (all when empty), and optionally by session.
func (s *Store) Commitments(ctx context.Context, sessionID int64, statuses ...string) ([]Commitment, error) {
	cond := Bool(true)
	if len(statuses) > 0 {
		vals := make([]Expression, len(statuses))
		for i, st := range statuses {
			vals[i] = String(st)
		}
		cond = cond.AND(tbl.Commitment.Status.IN(vals...))
	}
	if sessionID != 0 {
		cond = cond.AND(tbl.Commitment.SessionID.EQ(Int64(sessionID)))
	}
	out := []Commitment{}
	err := SELECT(commitmentCols).FROM(tbl.Commitment).WHERE(cond).
		ORDER_BY(tbl.Commitment.DueOn.ASC().NULLS_LAST(), tbl.Commitment.DueTime.ASC().NULLS_LAST(), tbl.Commitment.CreatedAt.DESC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// The caps on commitments. They're fixed, not settings; tests may lower them.
var (
	// MaxActiveCommitments caps active commitments; past it, an accepted one goes to Later.
	MaxActiveCommitments = 5
	// MaxThisWeek caps active commitments due within the next WeekDays.
	MaxThisWeek = 3
)

// ActiveCommitments is how many commitments are active, and the cap on them.
func (s *Store) ActiveCommitments(ctx context.Context) (count, limit int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM commitment WHERE status = 'active'`).Scan(&count)
	return count, MaxActiveCommitments, err
}

// WeekDays is how far ahead "this week" reaches: due today through six days from now
// (overdue ones count too, being still to do).
const WeekDays = 7

// ThisWeek is how many active commitments are due within WeekDays of today on the user's
// clock, leaving out exclude, and the cap on them.
func (s *Store) ThisWeek(ctx context.Context, exclude int64) (count, limit int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM commitment WHERE status = 'active' AND id <> $1
			AND due_on < (now() AT TIME ZONE `+userTZ+`)::date + $2::int`, exclude, WeekDays).Scan(&count)
	return count, MaxThisWeek, err
}

// InThisWeek reports whether a due date falls within WeekDays of now (on the user's clock).
func InThisWeek(due *Day, now time.Time) bool {
	if due == nil {
		return false
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return due.Before(today.AddDate(0, 0, WeekDays))
}

// laterOnly is c's look-again date, kept only while it is in Later.
func laterOnly(c Commitment) *Day {
	if c.Status != CommitmentStatusLater {
		return nil
	}
	return c.LaterReviewOn
}

// LaterToReview lists Later commitments whose look-again date has come, on the user's clock.
func (s *Store) LaterToReview(ctx context.Context) ([]Commitment, error) {
	out := []Commitment{}
	err := SELECT(commitmentCols).FROM(tbl.Commitment).
		WHERE(tbl.Commitment.Status.EQ(String("later")).AND(RawBool("commitment.someday_review_on <= (now() AT TIME ZONE "+userTZ+")::date"))).
		ORDER_BY(tbl.Commitment.SomedayReviewOn.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// ActiveFull reports whether active commitments are at the user's cap.
func (s *Store) ActiveFull(ctx context.Context) (bool, error) {
	n, limit, err := s.ActiveCommitments(ctx)
	return n >= limit, err
}

// OpenCommitments are active ones from sessions other than exclude.
func (s *Store) OpenCommitments(ctx context.Context, exclude int64) ([]Commitment, error) {
	out := []Commitment{}
	err := SELECT(commitmentCols).FROM(tbl.Commitment).
		WHERE(tbl.Commitment.Status.EQ(String("active")).AND(tbl.Commitment.SessionID.IS_NULL().OR(tbl.Commitment.SessionID.NOT_EQ(Int64(exclude))))).
		ORDER_BY(tbl.Commitment.DueOn.ASC().NULLS_LAST(), tbl.Commitment.DueTime.ASC().NULLS_LAST()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) UpdateCommitment(ctx context.Context, c Commitment) (Commitment, error) {
	return updateCommitment(ctx, s.db, c)
}

func updateCommitment(ctx context.Context, db qrm.Queryable, c Commitment) (Commitment, error) {
	followed := tbl.Commitment.FollowedUpAt.SET(TimestampzExp(tbl.Commitment.FollowedUpAt))
	if c.Status == "done" || c.Status == "dropped" {
		followed = tbl.Commitment.FollowedUpAt.SET(TimestampzExp(COALESCE(tbl.Commitment.FollowedUpAt, NOW())))
	}
	var out Commitment
	err := tbl.Commitment.UPDATE().SET(
		tbl.Commitment.Description.SET(String(c.Description)),
		tbl.Commitment.DueOn.SET(dateOrNull(c.DueOn)),
		tbl.Commitment.DueTime.SET(clockOrNull(clockOn(c.DueOn, c.DueTime))),
		// A new due moment gets its own timed reminder.
		tbl.Commitment.DueRemindedAt.SET(TimestampzExp(Raw(
			"CASE WHEN commitment.due_on IS NOT DISTINCT FROM #on::date AND commitment.due_time IS NOT DISTINCT FROM #at::text THEN commitment.due_reminded_at END",
			RawArgs{"#on": anyOrNil(timePtr(c.DueOn)), "#at": anyOrNil(clockPtr(clockOn(c.DueOn, c.DueTime)))}))),
		tbl.Commitment.Status.SET(String(string(c.Status))),
		tbl.Commitment.OutcomeMd.SET(stringOrNull(c.OutcomeMd)),
		tbl.Commitment.Helpfulness.SET(IntExp(int16OrNull(c.Helpfulness))),
		tbl.Commitment.GoalID.SET(IntExp(int64OrNull(c.GoalID))),
		tbl.Commitment.SkillSlug.SET(stringOrNull(c.SkillSlug)),
		tbl.Commitment.SomedayReviewOn.SET(dateOrNull(laterOnly(c))),
		followed,
	).WHERE(tbl.Commitment.ID.EQ(Int64(c.ID))).RETURNING(commitmentCols).QueryContext(ctx, db, &out)
	return out, notFound(err)
}

// CommitmentChange is a suggested change to an active commitment: closing it out
// (done or dropped, with how it went) or editing it. Nil fields stay as they are.
type CommitmentChange struct {
	Status      *CommitmentStatus `json:"status"` // done | dropped
	OutcomeMd   *string           `json:"outcome_md"`
	Helpfulness *int16            `json:"helpfulness"` // 1-5
	Description *string           `json:"description"`
	DueOn       *Day              `json:"due_on"`
	DueTime     *Clock            `json:"due_time"`   // with DueOn: the new time, or none when nil
	GoalID      *int64            `json:"goal_id"`    // link it to this active goal
	SkillSlug   *string           `json:"skill_slug"` // link it to this library skill
}

// ErrCommitmentChanged means a suggested change no longer applies: the commitment
// was closed (or deleted) after the card was made.
var ErrCommitmentChanged = errors.New("this commitment is no longer open, so the change wasn't applied")

// ErrGoalNotActive means a suggested link points at a goal that was since achieved, dropped or deleted.
var ErrGoalNotActive = errors.New("that goal is no longer active, so the commitment wasn't linked")

// Validate reports what's wrong with a change, or nil.
func (ch CommitmentChange) Validate() error {
	if ch.Status == nil && ch.OutcomeMd == nil && ch.Helpfulness == nil && ch.Description == nil && ch.DueOn == nil && ch.GoalID == nil && ch.SkillSlug == nil {
		return errors.New("nothing to change")
	}
	if ch.Status != nil && *ch.Status != CommitmentStatusDone && *ch.Status != CommitmentStatusDropped && *ch.Status != CommitmentStatusLater {
		return errors.New("status must be done, dropped or later")
	}
	if ch.Helpfulness != nil && (*ch.Helpfulness < 1 || *ch.Helpfulness > 5) {
		return errors.New("helpfulness must be 1-5")
	}
	if ch.Description != nil && strings.TrimSpace(*ch.Description) == "" {
		return errors.New("description cannot be empty")
	}
	return nil
}

// applyCommitmentChange applies an accepted commitment suggestion, if the commitment is still active.
func applyCommitmentChange(ctx context.Context, tx *sql.Tx, id int64, ch CommitmentChange) error {
	if err := ch.Validate(); err != nil {
		return err
	}
	var cur Commitment
	err := SELECT(commitmentCols).FROM(tbl.Commitment).WHERE(tbl.Commitment.ID.EQ(Int64(id))).FOR(UPDATE()).QueryContext(ctx, tx, &cur)
	if errors.Is(err, qrm.ErrNoRows) {
		return ErrCommitmentChanged
	}
	if err != nil {
		return err
	}
	if cur.Status != CommitmentStatusActive {
		return ErrCommitmentChanged
	}
	if ch.Status != nil {
		cur.Status = *ch.Status
	}
	if ch.OutcomeMd != nil {
		if o := strings.TrimSpace(*ch.OutcomeMd); o != "" {
			cur.OutcomeMd = &o
		}
	}
	if ch.Helpfulness != nil {
		cur.Helpfulness = ch.Helpfulness
	}
	if ch.Description != nil {
		d := strings.TrimSpace(*ch.Description)
		cur.Description = d
	}
	if ch.DueOn != nil {
		cur.DueOn, cur.DueTime = ch.DueOn, ch.DueTime
	}
	if ch.GoalID != nil {
		var status string
		err := tx.QueryRowContext(ctx, `SELECT status FROM goal WHERE id = $1`, *ch.GoalID).Scan(&status)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if status != string(GoalStatusActive) {
			return ErrGoalNotActive
		}
		cur.GoalID = ch.GoalID
	}
	if ch.SkillSlug != nil {
		cur.SkillSlug = ch.SkillSlug
	}
	_, err = updateCommitment(ctx, tx, cur)
	return err
}

func (s *Store) Commitment(ctx context.Context, id int64) (Commitment, error) {
	var out Commitment
	err := SELECT(commitmentCols).FROM(tbl.Commitment).WHERE(tbl.Commitment.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func dateOrNull(t *Day) DateExpression {
	if t == nil {
		return DateExp(NULL)
	}
	return DateT(t.Time)
}

func clockOrNull(c *Clock) StringExpression { return stringOrNull(clockPtr(c)) }

// anyOrNil passes a nil pointer as SQL NULL.
func anyOrNil[T any](v *T) any {
	if v == nil {
		return nil
	}
	return *v
}

// TimedCommitments are active commitments with a due time whose reminder hasn't gone out.
func (s *Store) TimedCommitments(ctx context.Context) ([]Commitment, error) {
	out := []Commitment{}
	err := SELECT(commitmentCols).FROM(tbl.Commitment).
		WHERE(tbl.Commitment.Status.EQ(String("active")).AND(tbl.Commitment.DueTime.IS_NOT_NULL()).AND(tbl.Commitment.DueRemindedAt.IS_NULL())).
		QueryContext(ctx, s.db, &out)
	return out, err
}

// MarkDueReminded records that a commitment's timed reminder went out.
func (s *Store) MarkDueReminded(ctx context.Context, id int64) error {
	_, err := tbl.Commitment.UPDATE(tbl.Commitment.DueRemindedAt).SET(NOW()).WHERE(tbl.Commitment.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

func stringOrNull(v *string) StringExpression {
	if v == nil {
		return StringExp(NULL)
	}
	return String(*v)
}

func int16OrNull(v *int16) Expression {
	if v == nil {
		return NULL
	}
	return Int16(*v)
}

func int64OrNull(v *int64) Expression {
	if v == nil {
		return NULL
	}
	return Int64(*v)
}

// LastMessageID is the session's newest message id, 0 with none.
func (s *Store) LastMessageID(ctx context.Context, sessionID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(max(id), 0) FROM message WHERE session_id = $1`, sessionID).Scan(&id)
	return id, err
}

// RetractReplyText takes back what Eddy wrote in the session after message afterID,
// as if unsaid, but keeps what it did: text blocks go from those assistant turns,
// tool calls stay (their results follow them), and a turn left empty is removed.
func (s *Store) RetractReplyText(ctx context.Context, sessionID, afterID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.QueryContext(ctx, `SELECT id, blocks FROM message
		WHERE session_id = $1 AND role = 'assistant' AND id > $2 ORDER BY id FOR UPDATE`, sessionID, afterID)
	if err != nil {
		return err
	}
	type turn struct {
		id     int64
		blocks []json.RawMessage
	}
	var turns []turn
	for rows.Next() {
		var t turn
		var raw []byte
		if err := rows.Scan(&t.id, &raw); err != nil {
			rows.Close() //nolint:errcheck
			return err
		}
		if err := json.Unmarshal(raw, &t.blocks); err != nil {
			rows.Close() //nolint:errcheck
			return err
		}
		turns = append(turns, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close() //nolint:errcheck
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, t := range turns {
		var kept []json.RawMessage
		for _, b := range t.blocks {
			var head struct{ Type string }
			if err := json.Unmarshal(b, &head); err != nil {
				return err
			}
			if head.Type != "text" {
				kept = append(kept, b)
			}
		}
		if len(kept) == 0 {
			_, err = tx.ExecContext(ctx, `DELETE FROM message WHERE id = $1`, t.id)
		} else {
			blocks, merr := json.Marshal(kept)
			if merr != nil {
				return merr
			}
			_, err = tx.ExecContext(ctx, `UPDATE message SET text = '', blocks = $2 WHERE id = $1`, t.id, string(blocks))
			if err == nil {
				_, err = tx.ExecContext(ctx, `DELETE FROM passage_embedding WHERE message_id = $1`, t.id)
			}
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DiscardReply removes the reply to the newest user message, as if it was never
// said: every message after it (assistant turns and their tool results together)
// and the cards that reply proposed but the user hasn't acted on. userText must
// match that message, so a late discard can't remove an earlier exchange's reply.
// withUser also takes back what the user said: every message they sent since
// Eddy's last reply with text, so they can say it again differently.
func (s *Store) DiscardReply(ctx context.Context, sessionID int64, userText string, withUser bool) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	var id int64
	var text string
	var at time.Time
	err = tx.QueryRowContext(ctx, `SELECT id, text, created_at FROM message
		WHERE session_id = $1 AND role = 'user' AND text <> '' ORDER BY id DESC LIMIT 1 FOR UPDATE`, sessionID).Scan(&id, &text, &at)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && text != userText) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	from := id + 1
	if withUser {
		err = tx.QueryRowContext(ctx, `SELECT id, created_at FROM message WHERE session_id = $1 AND role = 'user' AND text <> ''
			AND id > COALESCE((SELECT max(id) FROM message WHERE session_id = $1 AND role = 'assistant' AND text <> '' AND id < $2), 0)
			ORDER BY id LIMIT 1`, sessionID, id).Scan(&from, &at)
		if err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM message WHERE session_id = $1 AND id >= $2`, sessionID, from)
	if err != nil {
		return 0, err
	}
	for _, table := range append([]string{"commitment", "goal"}, suggestionTables...) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE session_id = $1 AND status = 'proposed' AND created_at >= $2`, sessionID, at); err != nil {
			return 0, err
		}
	}
	n, _ := res.RowsAffected()
	return n, tx.Commit()
}

// A waiting session is open, has no user message yet and debriefs nothing: at most
// Eddy's greeting. It isn't a session yet, so it isn't listed or in progress.
const waitingWhere = `s.ended_at IS NULL AND s.document_id IS NULL
	AND NOT EXISTS (SELECT 1 FROM message m WHERE m.session_id = s.id AND m.role = 'user')`

// WaitingSessions lists waiting sessions, newest first.
func (s *Store) WaitingSessions(ctx context.Context) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id FROM session s WHERE `+waitingWhere+` ORDER BY s.started_at DESC, s.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(ids))
	for _, id := range ids {
		sess, err := s.Session(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, nil
}

// IsWaiting reports whether a session is a waiting session.
func (s *Store) IsWaiting(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM session s WHERE s.id = $1 AND `+waitingWhere+`)`, id).Scan(&ok)
	return ok, err
}

// HasSessionInProgress reports whether a session other than exceptID is open and
// has a user message.
func (s *Store) HasSessionInProgress(ctx context.Context, exceptID int64) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM session s WHERE s.id <> $1 AND s.ended_at IS NULL
		AND EXISTS (SELECT 1 FROM message m WHERE m.session_id = s.id AND m.role = 'user'))`, exceptID).Scan(&ok)
	return ok, err
}

// ClearGreeting removes a waiting session's greeting and the debrief it offered.
func (s *Store) ClearGreeting(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(ctx, `DELETE FROM message WHERE session_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM debrief_offer WHERE session_id = $1`, id); err != nil {
		return err
	}
	return tx.Commit()
}
