package database

// String enums matching the database's CHECK constraints. The UI gets them as unions.

type SessionKind string

const (
	SessionKindRegular SessionKind = "regular"
	SessionKindSetup   SessionKind = "setup"
)

type OfferKind string

const (
	OfferKindVoice         OfferKind = "voice"
	OfferKindQuestionnaire OfferKind = "questionnaire"
	OfferKindRating        OfferKind = "rating"
)

type MessageRole string

const (
	MessageRoleUser      MessageRole = "user"
	MessageRoleAssistant MessageRole = "assistant"
)

type CommitmentStatus string

const (
	CommitmentStatusProposed CommitmentStatus = "proposed"
	CommitmentStatusActive   CommitmentStatus = "active"
	CommitmentStatusDone     CommitmentStatus = "done"
	CommitmentStatusDropped  CommitmentStatus = "dropped"
	// CommitmentStatusSomeday is parked: not active, waiting for a free slot under the cap.
	CommitmentStatusSomeday CommitmentStatus = "someday"
)

type GoalStatus string

const (
	GoalStatusProposed GoalStatus = "proposed"
	GoalStatusActive   GoalStatus = "active"
	GoalStatusAchieved GoalStatus = "achieved"
	GoalStatusDropped  GoalStatus = "dropped"
)

type SuggestionKind string

const (
	SuggestionKindAbout      SuggestionKind = "about"
	SuggestionKindTimeline   SuggestionKind = "timeline"
	SuggestionKindIdentity   SuggestionKind = "identity"
	SuggestionKindPerson     SuggestionKind = "person"
	SuggestionKindCommitment SuggestionKind = "commitment"
	SuggestionKindTerm       SuggestionKind = "term"
)

type SuggestionStatus string

const (
	SuggestionStatusProposed  SuggestionStatus = "proposed"
	SuggestionStatusAccepted  SuggestionStatus = "accepted"
	SuggestionStatusDismissed SuggestionStatus = "dismissed"
)

type DocumentKind string

const (
	DocumentKindTranscript   DocumentKind = "transcript"
	DocumentKindPersonalNote DocumentKind = "personal_note"
	DocumentKindConversation DocumentKind = "conversation"
)

type DocumentStatus string

const (
	DocumentStatusRecording DocumentStatus = "recording"
	DocumentStatusPending   DocumentStatus = "pending"
	DocumentStatusDigested  DocumentStatus = "digested"
	DocumentStatusFailed    DocumentStatus = "failed"
)

type DraftJobStatus string

const (
	DraftJobStatusPending DraftJobStatus = "pending"
	DraftJobStatusDone    DraftJobStatus = "done"
	DraftJobStatusFailed  DraftJobStatus = "failed"
)

type SkillStatus string

const (
	SkillStatusDraft    SkillStatus = "draft"
	SkillStatusApproved SkillStatus = "approved"
	SkillStatusRetired  SkillStatus = "retired"
)

type TherapyItemStatus string

const (
	TherapyItemStatusOpen    TherapyItemStatus = "open"
	TherapyItemStatusBrought TherapyItemStatus = "brought"
	TherapyItemStatusDropped TherapyItemStatus = "dropped"
)
