package handlers

import (
	"time"

	"eddystone/internal/assistant"
	"eddystone/internal/authoring"
	"eddystone/internal/database"
	"eddystone/internal/instruments"
)

// Response bodies that aren't a database row. The UI's TypeScript types are generated
// from these (make types), so every JSON shape the API sends has a Go type.

// AuthState says whether a login exists and whether this request is signed in. It's
// served signed out, so it carries the crisis resources for the Safety page too.
type AuthState struct {
	Configured bool `json:"configured"`
	SignedIn   bool `json:"signed_in"`
	// CanSignOut: signed in with this browser's cookie, not only through the API token.
	CanSignOut      bool   `json:"can_sign_out"`
	CrisisResources string `json:"crisis_resources"`
}

type AppInfo struct {
	NoticeVersion   string `json:"notice_version"`
	Acknowledged    bool   `json:"acknowledged"`
	CrisisResources string `json:"crisis_resources"`
	// APIContract identifies the API's JSON types; see contract.go.
	APIContract string `json:"api_contract"`
	// Reminders says ntfy is configured, so Settings offers the reminder times.
	Reminders bool `json:"reminders"`
}

// SessionDetail is a session with everything shown on its page.
type SessionDetail struct {
	Session     database.Session             `json:"session"`
	Messages    []database.Message           `json:"messages"`
	Note        *database.Note               `json:"note"`
	Commitments []database.Commitment        `json:"commitments"`
	Goals       []database.Goal              `json:"goals"`
	Suggestions []database.ProfileSuggestion `json:"suggestions"`
	Offers      []database.Offer             `json:"offers"`
	// Debrief is the transcript or conversation the session talks through, if any.
	Debrief *DebriefRef `json:"debrief"`
	// Context is the latest context size; null until a reply since the API started.
	Context     *assistant.ContextUse `json:"context"`
	NotePending bool                  `json:"note_pending"`
	NoteError   string                `json:"note_error"`
	// Attachments lists the notes attached to user messages, by message id.
	Attachments map[int64][]Attachment `json:"attachments"`
}

// Attachment is a note attached to a message. A deleted note is left out.
type Attachment struct {
	DocumentID int64  `json:"document_id"`
	Title      string `json:"title"`
	HasImage   bool   `json:"has_image"`
}

type DebriefRef struct {
	ID    int64                 `json:"id"`
	Title string                `json:"title"`
	Kind  database.DocumentKind `json:"kind"`
}

type DiscardResult struct {
	Removed int64 `json:"removed"`
}

type Patterns struct {
	Skills []database.SkillHelpfulness `json:"skills"`
	// SkillUse is how often the assistant read each skill, apart from how helpful the user found it.
	SkillUse database.SkillUse       `json:"skill_use"`
	Themes   []database.ThemeCount   `json:"themes"`
	Feelings []database.FeelingPoint `json:"feelings"`
	// Families counts the basic feeling families over the last FamilyDays days, to notice what rarely comes up.
	Families   []database.FamilyCount `json:"families"`
	FamilyDays int                    `json:"family_days"`
}

type Explanation struct {
	ExplanationMd string `json:"explanation_md"`
}

// Transcription is the text of a dictation or a recording segment.
type Transcription struct {
	Text string `json:"text"`
}

type TranscriptSpeakers struct {
	Speakers []string `json:"speakers"`
}

type VoiceStatus struct {
	Dictation    bool   `json:"dictation"`
	Speech       bool   `json:"speech"`
	DefaultVoice string `json:"default_voice"`
}

type BooksState struct {
	Enabled bool `json:"enabled"`
	// Hint says how to turn book drafting on; "" when it's on.
	Hint       string              `json:"hint"`
	BatchPages int                 `json:"batch_pages"`
	Books      []database.Book     `json:"books"`
	Jobs       []database.DraftJob `json:"jobs"`
}

type Estimate struct {
	Pages            int    `json:"pages"`
	EstimatedTokens  int    `json:"estimated_tokens"`
	Batches          int    `json:"batches"`
	BatchPages       int    `json:"batch_pages"`
	FirstPagePreview string `json:"first_page_preview"`
	PreviewPage      int    `json:"preview_page"`
	// ScannedPages have no text layer; OCR says whether the server can read them.
	ScannedPages int  `json:"scanned_pages"`
	OCR          bool `json:"ocr"`
}

type TidyTagsPreview struct {
	Map     authoring.TagMap      `json:"map"`
	Changes []authoring.TagChange `json:"changes"`
}

type TidyTagsResult struct {
	Changed int `json:"changed"`
}

// TidyThemesPreview is the proposed theme -> canonical map, with how often
// each theme in it comes up, for the user to review before saving.
type TidyThemesPreview struct {
	Aliases map[string]string `json:"aliases"`
	Counts  map[string]int    `json:"counts"`
}

type TidyThemesResult struct {
	Saved int `json:"saved"`
}

// RetiredSkill is the 410 body for a skill that was removed; MergedInto is "" unless it was merged.
type RetiredSkill struct {
	Error      string `json:"error"`
	MergedInto string `json:"merged_into"`
}

type QuestionnaireSummary struct {
	Code          string     `json:"code"`
	Name          string     `json:"name"`
	CadenceDays   int        `json:"cadence_days"`
	LastCompleted *time.Time `json:"last_completed"`
	// About says what the questionnaire measures, so it can be read before taking it.
	About     string `json:"about"`
	ItemCount int    `json:"item_count"`
	// Active is whether the user does this questionnaire; one that is off is never due.
	Active bool `json:"active"`
	Due    bool `json:"due"`
	// History is each past result's top-level scores, oldest first, for the Insights charts.
	History []ScorePoint `json:"history"`
}

type ScorePoint struct {
	Date   time.Time            `json:"date"`
	Scores []instruments.Scored `json:"scores"`
}

// TimeUse is time spent in sessions: the 7 days ending today and the 7 before.
type TimeUse struct {
	ThisWeek database.WeekUse `json:"this_week"`
	LastWeek database.WeekUse `json:"last_week"`
}
