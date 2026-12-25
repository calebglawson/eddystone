package handlers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"eddystone/internal/assistant"
	"eddystone/internal/authoring"
	"eddystone/internal/cards"
	"eddystone/internal/database"
	"eddystone/internal/instruments"
	"eddystone/internal/library"
	"eddystone/internal/worker"

	"github.com/gin-gonic/gin"
)

type Handler struct {
	Store        *database.Store
	Library      *library.Store
	Assistant    *assistant.Service
	ImportWorker *worker.Worker
	DraftWorker  *worker.Worker
	Drafter      *authoring.Drafter
	BooksEnabled bool
	Instruments  *instruments.Registry
	Voice        Voice
	// UsageLog is set when debug_usage is on.
	UsageLog *assistant.UsageLog
	// Crisis is the crisis-resources text the app shows.
	Crisis string
	// Reminders is set when ntfy is configured; ReminderDefault is the config's
	// reminder_time, shown and used while the morning time isn't set.
	Reminders       bool
	ReminderDefault string

	runs  runs
	notes noteJobs
	vocab spokenVocab
	// starting serializes POST /sessions so a double tap reuses one waiting session.
	starting sync.Mutex
}

func (h *Handler) Register(r gin.IRouter) {
	r.GET("/debug/usage", h.debugUsage)
	r.GET("/app", h.getApp)
	r.POST("/app/acknowledge", h.acknowledge)
	r.GET("/settings", h.getSettings)
	r.PATCH("/settings", h.patchSettings)
	r.GET("/profile", h.getProfile)
	r.PUT("/profile", h.putProfile)
	r.GET("/export", h.exportData)
	r.GET("/export/therapist", h.therapistSummaryFile)
	r.GET("/memory", h.getMemory)
	r.PUT("/memory", h.putMemory)
	r.GET("/timeline", h.listTimeline)
	r.POST("/timeline", h.createTimeline)
	r.PUT("/timeline/:id", h.updateTimeline)
	r.DELETE("/timeline/:id", h.deleteTimeline)
	r.GET("/questionnaires", h.listQuestionnaires)
	r.GET("/questionnaires/:code", h.getQuestionnaire)
	r.PUT("/questionnaires/:code/active", h.setQuestionnaireActive)
	r.POST("/questionnaires/:code/responses", h.submitResponse)
	r.GET("/questionnaires/:code/responses", h.listResponses)
	r.POST("/questionnaires/:code/responses/:id/explain", h.explainResponse)
	r.GET("/insights/time", h.timeUse)
	r.GET("/insights/patterns", h.patterns)
	r.POST("/insights/tidy-themes/preview", h.previewTidyThemes)
	r.POST("/insights/tidy-themes/apply", h.applyTidyThemes)
	r.GET("/voice/status", h.voiceStatus)
	r.POST("/voice/warm", h.warmVoice)
	r.POST("/transcribe", h.transcribe)
	r.POST("/speak", h.speak)
	r.GET("/voices", h.voices)
	r.GET("/library", h.listLibrary)
	r.GET("/library/overlaps", h.listOverlaps)
	r.POST("/library/overlaps", h.findOverlaps)
	r.POST("/library/overlaps/:id/dismiss", h.dismissOverlap)
	r.POST("/library/merge", h.mergeSkills)
	r.POST("/library/tidy-tags/preview", h.previewTidyTags)
	r.POST("/library/tidy-tags/apply", h.applyTidyTags)
	r.GET("/library/:slug", h.getSkill)
	r.PUT("/library/:slug", h.editSkill)
	r.DELETE("/library/:slug", h.retireSkill)
	r.POST("/library/:slug/restore", h.restoreSkill)
	r.GET("/sessions", h.listSessions)
	r.GET("/sessions/search", h.searchSessions)
	r.POST("/sessions", h.createSession)
	r.GET("/sessions/:id", h.getSession)
	r.POST("/sessions/:id/messages", h.sendMessage)
	r.POST("/sessions/:id/react", h.react)
	r.POST("/sessions/:id/greet", h.greet)
	r.GET("/sessions/:id/stream", h.resumeStream)
	r.POST("/sessions/:id/stop", h.stopReply)
	r.POST("/sessions/:id/discard-reply", h.discardReply)
	r.POST("/sessions/:id/end", h.endSession)
	r.DELETE("/sessions/:id", h.deleteSession)
	r.GET("/commitments", h.listCommitments)
	r.POST("/commitments", h.createCommitment)
	r.PATCH("/commitments/:id", h.patchCommitment)
	r.PUT("/commitments/:id/target-times", h.setTargetTimes)
	r.POST("/commitments/:id/practices", h.addPractice)
	r.GET("/practices", h.listPractices)
	r.DELETE("/practices/:id", h.deletePractice)
	r.GET("/therapy-items", h.listTherapyItems)
	r.POST("/therapy-items", h.addTherapyItem)
	r.PUT("/therapy-items/:id", h.updateTherapyItem)
	r.GET("/sessions/:id/ratings", h.listFeelingRatings)
	r.POST("/sessions/:id/ratings", h.addFeelingRating)
	r.DELETE("/ratings/:id", h.deleteFeelingRating)
	r.GET("/goals", h.listGoals)
	r.POST("/goals", h.createGoal)
	r.PATCH("/goals/:id", h.patchGoal)
	r.PUT("/profile/identity", h.putIdentity)
	r.POST("/profile/tidy", h.tidyAbout)
	r.POST("/people/find", h.findPeople)
	r.GET("/people", h.listPeople)
	r.POST("/people", h.createPerson)
	r.PUT("/people/:id", h.updatePerson)
	r.DELETE("/people/:id", h.deletePerson)
	r.GET("/glossary", h.listGlossary)
	r.POST("/glossary", h.addTerm)
	r.PUT("/glossary/:id", h.updateTerm)
	r.DELETE("/glossary/:id", h.deleteTerm)
	r.GET("/profile/suggestions", h.listSuggestions)
	r.PATCH("/profile/suggestions/:id", h.patchSuggestion)
	r.POST("/documents", h.createDocuments)
	r.POST("/documents/speakers", h.transcriptSpeakers)
	r.GET("/documents", h.listDocuments)
	r.GET("/documents/:id", h.getDocument)
	r.GET("/documents/:id/image", h.documentImage)
	r.POST("/documents/:id/summarize", h.resummarizeDocument)
	r.DELETE("/documents/:id", h.deleteDocument)
	r.POST("/recordings", h.createRecording)
	r.POST("/recordings/:id/segments", h.addSegment)
	r.POST("/recordings/:id/finish", h.finishRecording)
	r.GET("/books", h.listBooks)
	r.POST("/books", h.createBook)
	r.DELETE("/books/:id", h.deleteBook)
	r.POST("/books/:id/estimate", h.estimateBook)
	r.POST("/books/:id/jobs", h.createDraftJob)
	r.POST("/books/jobs/:id/retry", h.retryDraftJob)
	r.GET("/skill-drafts", h.listDrafts)
	r.PUT("/skill-drafts/:slug", h.saveDraft)
	r.POST("/skill-drafts/:slug/approve", h.approveDraft)
	r.DELETE("/skill-drafts/:slug", h.deleteDraft)
	r.GET("/library/:slug/markdown", h.skillMarkdown)
}

// fail maps domain errors to statuses; message content is never logged.
func fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, database.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, assistant.ErrSessionEnded):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, assistant.ErrEmptySession):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		slog.Error("request failed", "path", c.FullPath(), "error", err)
		if p := assistant.Problem(err); p != "" {
			c.JSON(http.StatusBadGateway, gin.H{"error": p})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// cardResult answers a card decision's error: 400 for a fixable request, 409 when the card changed
// underneath it. It reports whether there was no error.
func cardResult(c *gin.Context, err error) bool {
	var bad cards.Invalid
	switch {
	case err == nil:
		return true
	case errors.Is(err, cards.ErrWeekFull):
		// The code lets the card offer a later date or Later in place of the message alone.
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "week_full"})
	case errors.As(err, &bad):
		badRequest(c, bad.Error())
	case cards.Conflict(err):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		fail(c, err)
	}
	return false
}

func badRequest(c *gin.Context, msg string) {
	c.JSON(http.StatusBadRequest, gin.H{"error": msg})
}

func idParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		badRequest(c, "invalid id")
		return 0, false
	}
	return id, true
}

// --- profile & timeline

func (h *Handler) getMemory(c *gin.Context) {
	m, err := h.Store.Memory(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *Handler) putMemory(c *gin.Context) {
	var in struct {
		BodyMd string `json:"body_md"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	m, err := h.Store.SaveMemory(c, in.BodyMd, nil)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *Handler) getProfile(c *gin.Context) {
	p, err := h.Store.Profile(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *Handler) putProfile(c *gin.Context) {
	var in struct {
		AboutMd string `json:"about_md"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	p, err := h.Store.UpdateProfile(c, in.AboutMd)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *Handler) listTimeline(c *gin.Context) {
	ev, err := h.Store.Timeline(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ev)
}

type timelineInput struct {
	OccurredOn   *database.Day   `json:"occurred_on"`
	OccurredTime *database.Clock `json:"occurred_time"`
	PeriodLabel  string          `json:"period_label"`
	Title        string          `json:"title"`
	BodyMd       string          `json:"body_md"`
	Category     string          `json:"category"`
}

func (in timelineInput) event(id int64) (database.TimelineEvent, error) {
	if strings.TrimSpace(in.Title) == "" {
		return database.TimelineEvent{}, errors.New("title is required")
	}
	return database.TimelineEvent{ID: id, OccurredOn: in.OccurredOn, OccurredTime: in.OccurredTime, PeriodLabel: in.PeriodLabel, Title: in.Title, BodyMd: in.BodyMd, Category: in.Category}, nil
}

func (h *Handler) createTimeline(c *gin.Context) {
	var in timelineInput
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	e, err := in.event(0)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := h.Store.CreateTimelineEvent(c, e)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) updateTimeline(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in timelineInput
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	e, err := in.event(id)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := h.Store.UpdateTimelineEvent(c, e)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) deleteTimeline(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteTimelineEvent(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// --- questionnaires

func (h *Handler) listQuestionnaires(c *gin.Context) {
	history, err := h.Store.ScoreHistory(c)
	if err != nil {
		fail(c, err)
		return
	}
	choices, err := h.Store.MeasureChoices(c)
	if err != nil {
		fail(c, err)
		return
	}
	out := []QuestionnaireSummary{}
	for _, d := range h.Instruments.All() {
		s := QuestionnaireSummary{Code: d.Code, Name: d.Name, CadenceDays: d.CadenceDays, About: d.About, ItemCount: len(d.Items), History: []ScorePoint{}}
		for _, p := range history[d.Code] {
			top := []instruments.Scored{}
			for _, sc := range p.Scores.Scores {
				if sc.Parent == "" {
					top = append(top, sc)
				}
			}
			s.History = append(s.History, ScorePoint{Date: p.Date, Scores: top})
			s.LastCompleted = &p.Date
		}
		s.Active = instruments.Active(d.Code, choices)
		s.Due = s.Active && d.Due(s.LastCompleted, time.Now())
		out = append(out, s)
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) setQuestionnaireActive(c *gin.Context) {
	d, ok := h.questionnaire(c)
	if !ok {
		return
	}
	if instruments.Background[d.Code] {
		c.JSON(http.StatusBadRequest, gin.H{"error": d.Name + " is a background questionnaire and is always on"})
		return
	}
	var in struct {
		Active *bool `json:"active"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Active == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "active is required"})
		return
	}
	if err := h.Store.SetMeasureActive(c, d.Code, *in.Active); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) questionnaire(c *gin.Context) (*instruments.Definition, bool) {
	d, ok := h.Instruments.Get(c.Param("code"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown questionnaire"})
	}
	return d, ok
}

func (h *Handler) getQuestionnaire(c *gin.Context) {
	if d, ok := h.questionnaire(c); ok {
		c.JSON(http.StatusOK, d.Public())
	}
}

func (h *Handler) submitResponse(c *gin.Context) {
	d, ok := h.questionnaire(c)
	if !ok {
		return
	}
	var in struct {
		Answers map[int]int `json:"answers"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	res, err := d.Score(in.Answers)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := h.Store.SaveQuestionnaireResponse(c, d.Code, in.Answers, res)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) listResponses(c *gin.Context) {
	d, ok := h.questionnaire(c)
	if !ok {
		return
	}
	rs, err := h.Store.Responses(c, d.Code)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rs)
}

// explainResponse has Claude write (or rewrite) a plain-language reading of one result.
func (h *Handler) explainResponse(c *gin.Context) {
	d, ok := h.questionnaire(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	md, err := h.Assistant.Explain(c, d, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, Explanation{ExplanationMd: md})
}

func (h *Handler) patterns(c *gin.Context) {
	skills, err := h.Store.SkillHelpfulness(c)
	if err != nil {
		fail(c, err)
		return
	}
	use, err := h.Store.SkillUse(c)
	if err != nil {
		fail(c, err)
		return
	}
	lib := h.Library.Get()
	known := use.Skills[:0]
	for _, r := range use.Skills {
		if sk, ok := lib.Get(r.Slug); ok { // a mistyped slug read nothing
			r.Title = sk.Title
			known = append(known, r)
		}
	}
	use.Skills = known
	themes, err := h.Store.ThemeCounts(c, 10)
	if err != nil {
		fail(c, err)
		return
	}
	feelings, err := h.Store.Feelings(c)
	if err != nil {
		fail(c, err)
		return
	}
	people, err := h.Store.People(c)
	if err != nil {
		fail(c, err)
		return
	}
	for i := range feelings {
		if p := database.MatchPerson(people, feelings[i].About); p != nil {
			feelings[i].PersonID = &p.ID
		}
	}
	const familyDays = 60
	families := database.FeelingFamilies(feelings, time.Now().AddDate(0, 0, -familyDays))
	c.JSON(http.StatusOK, Patterns{Skills: skills, SkillUse: use, Themes: themes, Feelings: feelings, Families: families, FamilyDays: familyDays})
}

// --- library

func (h *Handler) listLibrary(c *gin.Context) {
	all := h.Library.Get().All()
	if all == nil {
		all = []library.Skill{} // the library starts empty; send [] rather than null
	}
	c.JSON(http.StatusOK, all)
}

func (h *Handler) getSkill(c *gin.Context) {
	s, ok := h.Library.Get().Get(c.Param("slug"))
	if !ok {
		if into, retired := h.Library.Get().Retired(c.Param("slug")); retired {
			c.JSON(http.StatusGone, RetiredSkill{Error: "removed from the library", MergedInto: into})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, s)
}

// --- sessions

func (h *Handler) listSessions(c *gin.Context) {
	ss, err := h.Store.Sessions(c)
	if err != nil {
		fail(c, err)
		return
	}
	waiting, err := h.Store.WaitingSessions(c)
	if err != nil {
		fail(c, err)
		return
	}
	ss = slices.DeleteFunc(ss, func(s database.SessionListItem) bool {
		return slices.ContainsFunc(waiting, func(w database.Session) bool { return w.ID == s.ID })
	})
	c.JSON(http.StatusOK, ss)
}

// createSession starts a session: a setup session when asked for, or when the user is
// new (no ended sessions, nothing in their profile yet). A regular start reuses the newest
// waiting session of that kind still under greetingTTL, so starting twice writes one
// greeting, and deletes the other waiting sessions.
func (h *Handler) createSession(c *gin.Context) {
	var in struct {
		Setup bool `json:"setup"`
	}
	_ = c.ShouldBindJSON(&in)
	h.starting.Lock()
	defer h.starting.Unlock()
	kind := "setup"
	if !in.Setup {
		var err error
		if kind, err = h.newSessionKind(c); err != nil {
			fail(c, err)
			return
		}
		waiting, err := h.Store.WaitingSessions(c)
		if err != nil {
			fail(c, err)
			return
		}
		var keep *database.Session
		for _, w := range waiting {
			if keep == nil && string(w.Kind) == kind && time.Since(w.StartedAt) < greetingTTL {
				keep = &w
				continue
			}
			if _, err := h.Store.DeleteSession(c, w.ID); err != nil {
				fail(c, err)
				return
			}
		}
		if keep != nil {
			c.JSON(http.StatusOK, keep)
			return
		}
	}
	s, err := h.Store.CreateSessionOfKind(c, kind)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, s)
}

// newSessionKind is setup for a new user (no ended sessions, nothing in their profile), else regular.
func (h *Handler) newSessionKind(ctx context.Context) (string, error) {
	ended, err := h.Store.HasEndedSession(ctx)
	if err != nil {
		return "", err
	}
	p, err := h.Store.Profile(ctx)
	if err != nil {
		return "", err
	}
	if !ended && strings.TrimSpace(p.AboutMd) == "" && p.Name == "" {
		return "setup", nil
	}
	return "regular", nil
}

// greetingTTL is how long a greeting nobody answered stays fresh.
const greetingTTL = time.Hour

// dropStaleGreeting clears the greeting of a waiting session older than greetingTTL, so
// nobody answers or continues from a greeting that no longer fits the moment.
func (h *Handler) dropStaleGreeting(ctx context.Context, s database.Session) error {
	if time.Since(s.StartedAt) < greetingTTL {
		return nil
	}
	if waiting, err := h.Store.IsWaiting(ctx, s.ID); err != nil || !waiting {
		return err
	}
	return h.Store.ClearGreeting(ctx, s.ID)
}

func (h *Handler) getSession(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	s, err := h.Store.Session(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	if _, err := h.expireIfOver(c, s); err != nil {
		fail(c, err)
		return
	}
	msgs, err := h.Store.Messages(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	visible := []database.Message{}
	attachments := map[int64][]Attachment{}
	for _, m := range msgs {
		// A turn that only ran tools still shows, as its tool lines.
		if m.Text != "" || len(m.ToolNotes) > 0 {
			visible = append(visible, m)
		} else if m.Role == "user" && !bytes.Contains(m.Blocks, []byte(`"tool_result"`)) {
			// A card decision: no bubble, but it ends the exchange so its replies follow the decided cards.
			m.Cue = true
			visible = append(visible, m)
		}
		if m.Role != "user" {
			continue
		}
		for _, docID := range assistant.AttachedNotes(m.Blocks) {
			if d, err := h.Store.Document(c, docID); err == nil {
				attachments[m.ID] = append(attachments[m.ID], Attachment{DocumentID: d.ID, Title: d.Title, HasImage: d.HasImage})
			}
		}
	}
	note, err := h.Store.Note(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	commitments, err := h.Store.Commitments(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	goals, err := h.Store.Goals(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	suggestions, err := h.Store.Suggestions(c, database.SuggestionFilter{SessionID: id})
	if err != nil {
		fail(c, err)
		return
	}
	offers, err := h.Store.Offers(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	notePending, noteError := h.notes.status(id)
	out := SessionDetail{NotePending: notePending, NoteError: noteError, Session: s, Messages: visible, Note: note, Commitments: commitments, Goals: goals, Suggestions: suggestions, Offers: offers, Attachments: attachments}
	if s.DocumentID != nil {
		if d, err := h.Store.Document(c, *s.DocumentID); err == nil {
			out.Debrief = &DebriefRef{ID: d.ID, Title: d.Title, Kind: d.Kind}
		}
	}
	if h.Assistant != nil {
		if use, ok := h.Assistant.Context(id); ok {
			out.Context = &use
		}
	}
	c.JSON(http.StatusOK, out)
}

// debugUsage lists recent model calls with what filled their context, newest first.
func (h *Handler) debugUsage(c *gin.Context) {
	if h.UsageLog == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "debug_usage is off; set it in the config and restart"})
		return
	}
	c.JSON(http.StatusOK, h.UsageLog.Recent())
}

// sendMessage streams the reply as server-sent events.
func (h *Handler) sendMessage(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Text string `json:"text"`
		// Voice means the reply will be read aloud.
		Voice bool `json:"voice"`
		// DocumentIDs are personal notes, already uploaded, to attach to the message.
		DocumentIDs []int64 `json:"document_ids"`
		// Join adds Text to the reply already running (a talk-over) instead of starting one:
		// 202 when it joined, 409 when no reply is running to join.
		Join bool `json:"join"`
		// Retract, with Join: none of the running reply was heard yet, so its text so far is
		// taken back and the reply answers after these words.
		Retract bool `json:"retract"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || (strings.TrimSpace(in.Text) == "" && len(in.DocumentIDs) == 0) {
		badRequest(c, "write something or attach a note")
		return
	}
	if len(in.DocumentIDs) > assistant.MaxAttachments {
		badRequest(c, fmt.Sprintf("attach at most %d notes", assistant.MaxAttachments))
		return
	}
	for _, docID := range in.DocumentIDs {
		if d, err := h.Store.Document(c, docID); err != nil || d.Kind != "personal_note" {
			badRequest(c, "attachments must be personal notes")
			return
		}
	}
	if sess, err := h.Store.Session(c, id); err != nil {
		fail(c, err)
		return
	} else if ending, err := h.expireIfOver(c, sess); err != nil || ending {
		fail(c, cmp.Or(err, assistant.ErrSessionEnded))
		return
	} else if err := h.dropStaleGreeting(c, sess); err != nil {
		fail(c, err)
		return
	}
	if in.Join {
		if len(in.DocumentIDs) == 0 && h.Assistant.Join(id, in.Text, in.Retract) {
			c.JSON(http.StatusAccepted, gin.H{"joined": true})
		} else {
			c.JSON(http.StatusConflict, gin.H{"error": "no reply is running to join"})
		}
		return
	}
	h.stream(c, id, "Something went wrong getting a reply. Your message was saved; try again.", func(ctx context.Context, emit func(assistant.Event)) error {
		return h.Assistant.Send(ctx, id, in.Text, in.DocumentIDs, in.Voice, emit)
	})
}

// react streams Eddy's reply to what the user just did on cards, with no message from them.
func (h *Handler) react(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Events []assistant.CardEvent `json:"events"`
		Voice  bool                  `json:"voice"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Events) == 0 || len(in.Events) > 20 {
		badRequest(c, "send 1 to 20 card events")
		return
	}
	for _, e := range in.Events {
		if !slices.Contains(assistant.CardEventKinds, e.Kind) {
			badRequest(c, "unknown card event kind")
			return
		}
	}
	if sess, err := h.Store.Session(c, id); err != nil {
		fail(c, err)
		return
	} else if ending, err := h.expireIfOver(c, sess); err != nil || ending {
		fail(c, cmp.Or(err, assistant.ErrSessionEnded))
		return
	} else if sess.EndedAt != nil {
		fail(c, assistant.ErrSessionEnded)
		return
	}
	h.stream(c, id, "Eddy couldn't reply to that. Say something to carry on.", func(ctx context.Context, emit func(assistant.Event)) error {
		err := h.Assistant.React(ctx, id, in.Events, in.Voice, emit)
		if errors.Is(err, assistant.ErrNoCardEvents) {
			return nil // undone before the reply started: nothing to say
		}
		return err
	})
}

// greet streams the opening message of a session that has no messages yet.
func (h *Handler) greet(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Voice bool `json:"voice"`
	}
	_ = c.ShouldBindJSON(&in)
	if sess, err := h.Store.Session(c, id); err != nil {
		fail(c, err)
		return
	} else if err := h.dropStaleGreeting(c, sess); err != nil {
		fail(c, err)
		return
	}
	h.stream(c, id, "Eddy couldn't open the session. Start wherever you like.", func(ctx context.Context, emit func(assistant.Event)) error {
		return h.Assistant.Greet(ctx, id, in.Voice, emit)
	})
}

// stream starts fn as the session's run (see runs.go) and follows it as server-sent events.
// The client going away doesn't stop the reply; stop and discard-reply do.
func (h *Handler) stream(c *gin.Context, id int64, failMsg string, fn func(context.Context, func(assistant.Event)) error) {
	if _, err := h.Store.Session(c, id); err != nil {
		fail(c, err)
		return
	}
	// busy waits briefly for a reply that is just finishing; start refuses a live one.
	if h.runs.busy(id, runWait) {
		c.JSON(http.StatusConflict, gin.H{"error": "Eddy is still replying; try again when it's done"})
		return
	}
	r, ok := h.runs.start(id, func(ctx context.Context, emit func(assistant.Event)) {
		if err := fn(ctx, emit); err != nil {
			if ctx.Err() == context.Canceled {
				return // stopped on purpose
			}
			slog.Error("stream failed", "session", id, "error", err)
			msg := failMsg
			if errors.Is(err, assistant.ErrSessionEnded) {
				msg = err.Error()
			} else if p := assistant.Problem(err); p != "" {
				msg = p
			}
			emit(assistant.Event{Type: "error", Text: msg})
		}
		emit(assistant.Event{Type: "done"})
	})
	if !ok {
		c.JSON(http.StatusConflict, gin.H{"error": "Eddy is still replying; try again when it's done"})
		return
	}
	h.follow(c, r)
}

func (h *Handler) follow(c *gin.Context, r *run) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.Flush()
	r.follow(c.Request.Context(), func(ev assistant.Event) {
		b, _ := json.Marshal(ev)
		fmt.Fprintf(c.Writer, "data: %s\n\n", b)
		c.Writer.Flush()
	})
}

// resumeStream replays the session's current reply from the start and follows it;
// 204 when there is none, so a client that lost its connection can pick up where it was.
func (h *Handler) resumeStream(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	r := h.runs.current(id)
	if r == nil {
		c.Status(http.StatusNoContent)
		return
	}
	h.follow(c, r)
}

// stopReply stops the reply being written, keeping whatever was already stored.
func (h *Handler) stopReply(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	h.runs.stop(id)
	c.Status(http.StatusNoContent)
}

// discardReply drops the reply to the user's latest message, which must be text.
func (h *Handler) discardReply(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Text string `json:"text"`
		// Undo also takes back everything the user said since Eddy last replied, as if never sent.
		Undo bool `json:"undo"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Text) == "" {
		badRequest(c, "text is required")
		return
	}
	h.runs.stop(id)
	n, err := h.Assistant.Discard(c, id, in.Text, in.Undo)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, DiscardResult{Removed: n})
}

// endSession writes the session note in the background and answers 202 at once, so
// leaving the page can't lose it; the session's note_pending and note_error report progress.
func (h *Handler) endSession(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	msgs, err := h.Store.Messages(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	if !slices.ContainsFunc(msgs, func(m database.Message) bool { return m.Role == "user" && m.Text != "" }) {
		fail(c, assistant.ErrEmptySession)
		return
	}
	h.beginEnd(id)
	c.Status(http.StatusAccepted)
}

// beginEnd stops any reply and writes the session note (then memory) in the background, once.
func (h *Handler) beginEnd(id int64) {
	h.runs.stop(id)
	if h.notes.begin(id) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			if _, err := h.Assistant.End(ctx, id); err != nil {
				slog.Error("session note failed", "session", id, "error", err)
				h.notes.finish(id, "Eddy couldn't write the session note. Try ending the session again.")
				return
			}
			h.notes.finish(id, "")
			// Memory is a second model call; the note shouldn't wait for it.
			if err := h.Assistant.FinishMemory(ctx); err != nil {
				slog.Error("memory update failed; it runs again after the next session or restart", "session", id, "error", err)
			}
		}()
	}
}

// sessionIdleEnd is how long a session past assistant.OverAt can sit idle before it ends for good.
const sessionIdleEnd = 10 * time.Minute

// expireIfOver ends a session that ran past assistant.OverAt and then went idle, so
// coming back to it later finds it closed. It reports whether the session is ending.
func (h *Handler) expireIfOver(ctx context.Context, s database.Session) (bool, error) {
	if s.EndedAt != nil {
		return false, nil
	}
	last, err := h.Store.LastMessageAt(ctx, s.ID)
	if err != nil || last == nil || time.Since(*last) < sessionIdleEnd {
		return false, err
	}
	m, err := h.Store.SessionActiveMinutes(ctx, s.ID)
	if err != nil || m < assistant.OverAt {
		return false, err
	}
	// Pages poll while a note is pending, so starting again by itself after a failure would
	// repeat a paid call forever. The user retries by ending the session.
	if _, failed := h.notes.status(s.ID); failed == "" {
		h.beginEnd(s.ID)
	}
	return true, nil
}

// deleteSession removes a session for good. If it had a note, the client memory
// is rebuilt from the remaining notes in the background, since it may quote it.
func (h *Handler) deleteSession(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if pending, _ := h.notes.status(id); pending {
		c.JSON(http.StatusConflict, gin.H{"error": "the session note is still being written"})
		return
	}
	h.runs.stop(id)
	hadNote, err := h.Store.DeleteSession(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	h.notes.finish(id, "")
	if hadNote {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			if err := h.Assistant.FinishMemory(ctx); err != nil {
				slog.Error("memory rebuild after delete failed; it runs again after the next session or restart", "session", id, "error", err)
			}
		}()
	}
	c.Status(http.StatusNoContent)
}

// --- commitments

func (h *Handler) listCommitments(c *gin.Context) {
	var statuses []string
	if s := c.Query("status"); s != "" {
		statuses = strings.Split(s, ",")
	}
	cs, err := h.Store.Commitments(c, 0, statuses...)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, cs)
}

// createCommitment adds one the user typed in; it starts active.
func (h *Handler) createCommitment(c *gin.Context) {
	var in struct {
		Description string          `json:"description"`
		DueOn       *database.Day   `json:"due_on"`
		DueTime     *database.Clock `json:"due_time"`
		GoalID      *int64          `json:"goal_id"`
		SkillSlug   *string         `json:"skill_slug"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		badRequest(c, "description is required")
		return
	}
	if in.GoalID != nil {
		if _, err := h.Store.Goal(c, *in.GoalID); err != nil {
			badRequest(c, "unknown goal")
			return
		}
	}
	if in.SkillSlug != nil && *in.SkillSlug == "" {
		in.SkillSlug = nil
	}
	if in.SkillSlug != nil {
		sk, known := h.Library.Get().Get(*in.SkillSlug)
		if !known {
			badRequest(c, "unknown skill")
			return
		}
		if sk.Idea {
			badRequest(c, "that's an idea, with no steps to practice")
			return
		}
	}
	out, err := cards.AddCommitment(c, h.Store, in.SkillSlug, desc, in.DueOn, in.DueTime, in.GoalID)
	if !cardResult(c, err) {
		return
	}
	c.JSON(http.StatusCreated, out)
}

// searchSessions finds sessions by what was said in them or their note; q of 3+ characters.
func (h *Handler) searchSessions(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if len([]rune(q)) < 3 {
		c.JSON(http.StatusOK, []database.SessionMatch{})
		return
	}
	out, err := h.Store.SearchSessions(c, q, 50)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) patchCommitment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in cards.CommitmentPatch
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if !cardResult(c, cards.CheckSkill(h.Library.Get(), in)) {
		return
	}
	out, err := cards.PatchCommitment(c, h.Store, id, in)
	if !cardResult(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}
