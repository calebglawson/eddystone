package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/instruments"
	"eddystone/internal/library"
)

var (
	ErrSessionEnded = errors.New("session has ended")
	ErrEmptySession = errors.New("session has no messages to summarize")
)

// maxToolRounds bounds one user message's tool loop.
const maxToolRounds = 4

type Event struct {
	// text | text_end | commitment | goal | suggestion | offer | tool | usage | error | done, and for talk-overs:
	// joined (Text is what the user said mid-reply) and rewind (Text is text to take back from the end of the reply:
	// the cut-short round's, or all of it when the words came before any was heard).
	Type       string               `json:"type"`
	Text       string               `json:"text,omitempty"`
	Commitment *database.Commitment `json:"commitment,omitempty"`
	Goal       *database.Goal       `json:"goal,omitempty"`
	Suggestion *database.Suggestion `json:"suggestion,omitempty"`
	Offer      *database.Offer      `json:"offer,omitempty"`
	// Context and Window (type usage) are the reply's context size and the model's limit, in tokens.
	Context int64 `json:"context,omitempty"`
	Window  int64 `json:"window,omitempty"`
}

// ContextUse is a session's latest context size against the model's window.
type ContextUse struct {
	Tokens int64 `json:"tokens"`
	Window int64 `json:"window"`
}

// noteContext remembers a session's latest context size (in memory only) and tells the page.
func (s *Service) noteContext(sessionID, tokens int64, emit func(Event)) {
	if tokens <= 0 {
		return
	}
	w := s.Window
	if w <= 0 {
		w = DefaultWindow
	}
	s.ctxMu.Lock()
	if s.contexts == nil {
		s.contexts = map[int64]ContextUse{}
	}
	s.contexts[sessionID] = ContextUse{Tokens: tokens, Window: w}
	s.ctxMu.Unlock()
	emit(Event{Type: "usage", Context: tokens, Window: w})
}

// Context returns a session's latest context size, if a reply since the API started measured it.
func (s *Service) Context(sessionID int64) (ContextUse, bool) {
	s.ctxMu.Lock()
	defer s.ctxMu.Unlock()
	c, ok := s.contexts[sessionID]
	return c, ok
}

type Service struct {
	store *database.Store
	lib   *library.Store
	instr *instruments.Registry
	model Model
	now   func() time.Time
	locks sync.Map // session id -> *sync.Mutex
	joins sync.Map // session id -> *joinQueue
	memMu sync.Mutex
	// Crisis is the crisis-resources text the safety prompt tells Claude to share.
	Crisis string
	// Debriefs reads a transcript's or conversation's full text for a debrief session.
	Debriefs DebriefSource
	// Voices lists the read-aloud voices, for set_voice; nil when reading aloud isn't set up.
	Voices func(context.Context) ([]string, error)
	// Window is the model's context window in tokens (DefaultWindow when unset).
	Window int64
	// TimeLimits say when to reflect back time spent in sessions; zero fields use DefaultTimeLimits.
	TimeLimits TimeLimits
	ctxMu      sync.Mutex
	contexts   map[int64]ContextUse
	webMu      sync.Mutex
	webRound   map[int64]int // web lookups run in a session's current round
	profMu     sync.Mutex
	profiles   map[int64]shownProfile
}

// shownProfile is the profile block a session started with, and when it was last used.
type shownProfile struct {
	text string
	used time.Time
}

// profileShown returns the profile block the session first sent, saving current
// if this is its first request. Entries unused for a day are dropped.
func (s *Service) profileShown(sessionID int64, current string) string {
	if sessionID == 0 {
		return ""
	}
	s.profMu.Lock()
	defer s.profMu.Unlock()
	now := s.now()
	if s.profiles == nil {
		s.profiles = map[int64]shownProfile{}
	}
	p, ok := s.profiles[sessionID]
	if !ok {
		for id, e := range s.profiles {
			if now.Sub(e.used) > 24*time.Hour {
				delete(s.profiles, id)
			}
		}
		p.text = current
	}
	p.used = now
	s.profiles[sessionID] = p
	return p.text
}

func NewService(store *database.Store, lib *library.Store, instr *instruments.Registry, model Model) *Service {
	return &Service{store: store, lib: lib, instr: instr, model: model, now: time.Now}
}

func (s *Service) lock(id int64) func() {
	m, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (s *Service) request(ctx context.Context, sessionID int64, voice bool) (Request, error) {
	var c Context
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return Request{}, err
	}
	c.Setup = sess.Kind == "setup"
	c.SessionID = sessionID
	if c.Profile, err = s.store.Profile(ctx); err != nil {
		return Request{}, err
	}
	if c.Timeline, err = s.store.Timeline(ctx); err != nil {
		return Request{}, err
	}
	if c.BigFive, err = s.store.LatestQuestionnaireResponse(ctx, instruments.IPIPNEO120); err != nil {
		return Request{}, err
	}
	if c.ACE, err = s.store.LatestQuestionnaireResponse(ctx, instruments.ACE); err != nil {
		return Request{}, err
	}
	// Only the last session's note: client_memory already folds in every note, and search_history finds older ones.
	if c.RecentNotes, err = s.store.RecentNotes(ctx, sessionID, 1); err != nil {
		return Request{}, err
	}
	if c.People, err = s.store.People(ctx); err != nil {
		return Request{}, err
	}
	if c.PersonMentions, err = s.store.PersonMentions(ctx, sessionID); err != nil {
		return Request{}, err
	}
	if c.Glossary, err = s.store.GlossaryTerms(ctx); err != nil {
		return Request{}, err
	}
	mem, err := s.store.Memory(ctx)
	if err != nil {
		return Request{}, err
	}
	c.Memory = mem.BodyMd
	c.Voice = voice
	if c.OpenCommitments, err = s.store.OpenCommitments(ctx, sessionID); err != nil {
		return Request{}, err
	}
	if c.Later, err = s.store.Commitments(ctx, 0, string(database.CommitmentStatusLater)); err != nil {
		return Request{}, err
	}
	if c.ActiveCount, c.ActiveLimit, err = s.store.ActiveCommitments(ctx); err != nil {
		return Request{}, err
	}
	if c.WeekCount, c.WeekLimit, err = s.store.ThisWeek(ctx, 0); err != nil {
		return Request{}, err
	}
	if c.CommitmentsThisSession, err = s.store.Commitments(ctx, sessionID); err != nil {
		return Request{}, err
	}
	if c.Practices, err = s.store.PracticeCounts(ctx); err != nil {
		return Request{}, err
	}
	if c.TimeWithEddy, err = s.timeNote(ctx, sess); err != nil {
		return Request{}, err
	}
	if c.SessionLength, err = s.sessionLength(ctx, sess); err != nil {
		return Request{}, err
	}
	if c.RatingsThisSession, err = s.store.FeelingRatings(ctx, sessionID); err != nil {
		return Request{}, err
	}
	feelings, err := s.store.Feelings(ctx)
	if err != nil {
		return Request{}, err
	}
	now := s.now().In(s.store.Location(ctx))
	c.BuildingUp, c.FeelingBalance = buildingUp(feelings, now), feelingBalance(feelings, now)
	if c.TherapyItems, err = s.store.TherapyItems(ctx, false); err != nil {
		return Request{}, err
	}
	if c.Goals, err = s.store.Goals(ctx, 0, "active"); err != nil {
		return Request{}, err
	}
	if c.PendingSuggestions, err = s.store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed"}); err != nil {
		return Request{}, err
	}
	if c.WaitingGoals, err = s.store.Goals(ctx, 0, "proposed"); err != nil {
		return Request{}, err
	}
	proposed, err := s.store.Commitments(ctx, 0, "proposed")
	if err != nil {
		return Request{}, err
	}
	for _, cm := range proposed {
		if cm.SessionID == nil || *cm.SessionID != sessionID {
			c.WaitingCommitments = append(c.WaitingCommitments, cm)
		}
	}
	if c.Offers, err = s.store.Offers(ctx, sessionID); err != nil {
		return Request{}, err
	}
	ours, err := s.store.Suggestions(ctx, database.SuggestionFilter{SessionID: sessionID})
	if err != nil {
		return Request{}, err
	}
	for _, p := range ours {
		if p.Status != database.SuggestionStatusProposed {
			c.ResolvedThisSession = append(c.ResolvedThisSession, p)
		}
	}
	if c.Imports, err = s.store.DocumentIndex(ctx); err != nil {
		return Request{}, err
	}
	if err := s.debriefContext(ctx, &c, sess); err != nil {
		return Request{}, err
	}
	c.Today = s.now().In(s.store.Location(ctx))
	c.ProfileShown = s.profileShown(sessionID, ProfileText(c))

	msgs, err := s.store.Messages(ctx, sessionID)
	if err != nil {
		return Request{}, err
	}
	for i, m := range msgs {
		if m.Role == "user" && strings.TrimSpace(m.Text) != "" {
			c.ReplyStarted = m.CreatedAt
		}
		if msgs[i].Blocks, err = s.withNoteImages(ctx, m.Blocks); err != nil {
			return Request{}, err
		}
	}
	turns := mergeTurns(msgs, cue(c.Setup))
	tools, err := s.toolsFor(ctx, sessionID)
	if err != nil {
		return Request{}, err
	}
	return Request{Kind: "chat", SessionID: sessionID, System: BuildSystem(librarySummary(s.lib.Get()), c, s.Crisis), Turns: turns, Tools: tools}, nil
}

// mergeTurns joins consecutive same-role messages into one turn. A discarded
// reply leaves two user messages in a row, and the API needs roles to alternate.
// A session that opened with a greeting starts with the assistant, so the cue
// that asked for it goes first.
func mergeTurns(msgs []database.Message, opening string) []Turn {
	turns := []Turn{}
	if len(msgs) > 0 && msgs[0].Role == "assistant" {
		turns = append(turns, userText(opening))
	}
	for _, m := range msgs {
		if n := len(turns); n > 0 && turns[n-1].Role == string(m.Role) {
			var a, b []json.RawMessage
			if json.Unmarshal(turns[n-1].Blocks, &a) == nil && json.Unmarshal(m.Blocks, &b) == nil {
				joined, _ := json.Marshal(append(a, b...))
				turns[n-1].Blocks = joined
				continue
			}
		}
		turns = append(turns, Turn{Role: string(m.Role), Blocks: m.Blocks})
	}
	return turns
}

// Discard removes the reply to the user's latest message (userText), after any
// reply still being written has stopped. withUser takes back everything the user said since Eddy last replied too (undo).
func (s *Service) Discard(ctx context.Context, sessionID int64, userText string, withUser bool) (int64, error) {
	defer s.lock(sessionID)()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	if sess.EndedAt != nil {
		return 0, ErrSessionEnded
	}
	return s.store.DiscardReply(ctx, sessionID, userText, withUser)
}

// Send adds the user's message and streams the assistant's reply through emit,
// running propose_commitment calls until the model stops asking for tools.
// voice means replies are read aloud.
func (s *Service) Send(ctx context.Context, sessionID int64, text string, attachments []int64, voice bool, emit func(Event)) error {
	defer s.lock(sessionID)()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess.EndedAt != nil {
		return ErrSessionEnded
	}
	if len(attachments) > MaxAttachments {
		return fmt.Errorf("%w: at most %d", ErrBadAttachment, MaxAttachments)
	}
	user, text, err := s.userTurn(ctx, text, attachments)
	if err != nil {
		return err
	}
	if _, err := s.store.AddMessages(ctx, sessionID, database.NewMessage{Role: "user", Text: text, Blocks: user}); err != nil {
		return err
	}
	return s.reply(ctx, sessionID, voice, emit)
}

// React stores what the user just did on cards (see CardEvent) as a turn they didn't
// type, then streams the reply, so Eddy answers a tap without waiting for a message.
func (s *Service) React(ctx context.Context, sessionID int64, events []CardEvent, voice bool, emit func(Event)) error {
	defer s.lock(sessionID)()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess.EndedAt != nil {
		return ErrSessionEnded
	}
	cue, err := s.describeCardEvents(ctx, sessionID, events)
	if err != nil {
		return err
	}
	// No Text: the cue stays out of the visible transcript, like tool results.
	if _, err := s.store.AddMessages(ctx, sessionID, database.NewMessage{Role: "user", Blocks: userText(cue).Blocks}); err != nil {
		return err
	}
	return s.reply(ctx, sessionID, voice, emit)
}

// reply streams the assistant's answer to the latest user turn, running tool calls
// until the model stops asking for them. The caller holds the session lock.
func (s *Service) reply(ctx context.Context, sessionID int64, voice bool, emit func(Event)) error {
	ctx = withTurn(ctx)
	from, err := s.store.LastMessageID(ctx, sessionID)
	if err != nil {
		return err
	}
	q := s.joinQueue(sessionID)
	q.mu.Lock()
	q.open, q.from = true, from
	q.mu.Unlock()
	said := "" // the reply's text so far, as streamed, for a talk-over to take back
	defer func() {
		q.mu.Lock()
		q.open, q.cancel = false, nil
		q.mu.Unlock()
		// Words that came too late for this reply (it was stopped, or out of rounds) are
		// still kept, so the next reply answers them.
		_, _ = s.takeJoins(context.WithoutCancel(ctx), sessionID, q, &said, emit)
	}()
	wroteText := false
	extra := 0      // rounds talk-overs and withdrawn drafts added
	withdrawn := "" // the rule a withdrawn draft broke, told to the model for the rest of this reply
	for round := 0; round < maxToolRounds+extra; round++ {
		// Registered before the joined words are taken, so a join from here on cuts the call short.
		roundCtx, cancelRound := context.WithCancel(ctx)
		q.mu.Lock()
		q.cancel = cancelRound
		q.mu.Unlock()
		retracted, err := s.takeJoins(ctx, sessionID, q, &said, emit)
		if err != nil {
			cancelRound()
			return err
		}
		if retracted {
			wroteText = false
		}
		start := time.Now()
		req, err := s.request(ctx, sessionID, voice)
		if err != nil {
			cancelRound()
			return err
		}
		if withdrawn != "" {
			req.System = append(req.System, SystemBlock{Text: retryNote(withdrawn), Label: "reply_check", Tail: true})
		}
		built := time.Since(start)
		var firstText time.Duration
		deltas := 0
		separated, wroteBefore := !wroteText, wroteText
		var partial strings.Builder // this round's text, taken back if a join cuts it short
		reply, err := s.model.Chat(roundCtx, req, func(t string) {
			deltas++
			if firstText == 0 {
				firstText = time.Since(start)
			}
			if !separated {
				// Separates text written before a tool call from text written after it.
				emit(Event{Type: "text", Text: "\n\n"})
				partial.WriteString("\n\n")
				said += "\n\n"
				separated = true
			}
			wroteText = true
			partial.WriteString(t)
			said += t
			emit(Event{Type: "text", Text: t})
		})
		cutShort := roundCtx.Err() != nil && ctx.Err() == nil
		cancelRound()
		if err != nil && cutShort && extra < maxJoinRounds {
			// The user spoke while this call streamed: take its text back and ask again with their words.
			if partial.Len() > 0 {
				emit(Event{Type: "rewind", Text: partial.String()})
				said = strings.TrimSuffix(said, partial.String())
			}
			wroteText = wroteBefore
			extra++
			continue
		}
		if err != nil {
			return err
		}
		// Timing only, never content: where a spoken reply's wait goes.
		slog.Info("reply round", "session", sessionID, "round", round, "voice", voice, "context_build", built.Round(time.Millisecond),
			"first_text", firstText.Round(time.Millisecond), "total", time.Since(start).Round(time.Millisecond),
			"deltas", deltas, "tools", len(reply.ToolCalls), "tool_names", callNames(reply.ToolCalls))
		if reply.Text != "" {
			if rule := s.checkReply(ctx, sessionID, lastUserText(req.Turns), reply.Text); rule != "" {
				// Taken back like a talk-over; its tool calls don't run, so it leaves no card behind.
				slog.Info("reply withdrawn", "session", sessionID, "rule", rule)
				emit(Event{Type: "rewind", Text: partial.String()})
				said = strings.TrimSuffix(said, partial.String())
				wroteText = wroteBefore
				if withdrawn == "" {
					withdrawn = rule
					extra++
					continue
				}
				fallback := s.fallbackReply(rule)
				if wroteText {
					fallback = "\n\n" + fallback
				}
				emit(Event{Type: "text", Text: fallback})
				emit(Event{Type: "text_end"})
				_, err := s.store.AddMessages(ctx, sessionID, database.NewMessage{Role: "assistant", Text: strings.TrimSpace(fallback), Blocks: assistantText(strings.TrimSpace(fallback)).Blocks})
				return err
			}
		}
		if deltas > 0 || reply.StopReason != "tool_use" {
			// The text so far is complete: read-aloud speaks its last sentence now, before
			// any tools run or the reply is stored, instead of waiting for more text.
			emit(Event{Type: "text_end"})
		}
		s.noteContext(sessionID, reply.ContextTokens, emit)
		if reply.StopReason == "refusal" {
			emit(Event{Type: "error", Text: "The model declined to continue this reply."})
		}

		var results []toolResult
		var notes []string
		s.newRound(sessionID)
		noting := func(e Event) {
			if e.Type == "tool" {
				notes = append(notes, e.Text)
			}
			emit(e)
		}
		for _, call := range reply.ToolCalls {
			results = append(results, s.runTool(ctx, sessionID, req.Tools, call, noting))
		}
		turns := []database.NewMessage{{Role: "assistant", Text: reply.Text, Blocks: reply.Blocks, ToolNotes: notes}}
		if len(results) > 0 {
			turns = append(turns, database.NewMessage{Role: "user", Blocks: toolResults(results).Blocks})
		}
		// The assistant turn and its tool results land together: a stored tool_use
		// without its result would make every later request invalid.
		if _, err := s.store.AddMessages(ctx, sessionID, turns...); err != nil {
			return err
		}
		if reply.StopReason != "tool_use" {
			// Words that arrived while this round ran get one more round, so they're answered in this reply.
			// Closing the queue in the same step as the check, so a join can't land in between unanswered.
			q.mu.Lock()
			more := len(q.texts) > 0 && extra < maxJoinRounds
			if !more {
				q.open = false
			}
			q.mu.Unlock()
			if !more {
				return nil
			}
			extra++
		}
	}
	return nil
}

func callNames(calls []ToolCall) string {
	names := make([]string, len(calls))
	for i, c := range calls {
		names[i] = c.Name
	}
	return strings.Join(names, ",")
}

// Greet streams the assistant's opening message into a session that has none
// yet; on a session with messages it does nothing. The greeting is stored as
// text only, without thinking blocks, since the cue it answered isn't stored.
func (s *Service) Greet(ctx context.Context, sessionID int64, voice bool, emit func(Event)) error {
	defer s.lock(sessionID)()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess.EndedAt != nil {
		return ErrSessionEnded
	}
	// No greeting while another session is in progress: that one is where the person is.
	if busy, err := s.store.HasSessionInProgress(ctx, sessionID); err != nil || busy {
		return err
	}
	if msgs, err := s.store.Messages(ctx, sessionID); err != nil {
		return err
	} else if len(msgs) == 0 {
		if err := s.offerDebrief(ctx, sess); err != nil {
			return err
		}
	}
	req, err := s.request(ctx, sessionID, voice)
	if err != nil {
		return err
	}
	if len(req.Turns) > 0 {
		return nil
	}
	req.Kind = "greeting"
	req.Turns = []Turn{userText(cue(sess.Kind == "setup"))}
	// Keep the chat's tools so the chat reads the system prompt this caches.
	req.NoToolCalls = true
	reply, err := s.model.Chat(ctx, req, func(t string) { emit(Event{Type: "text", Text: t}) })
	if err != nil {
		return err
	}
	s.noteContext(sessionID, reply.ContextTokens, emit)
	if reply.Text == "" {
		return nil
	}
	_, err = s.store.AddMessages(ctx, sessionID, database.NewMessage{Role: "assistant", Text: reply.Text, Blocks: assistantText(reply.Text).Blocks})
	return err
}

func (s *Service) runTool(ctx context.Context, sessionID int64, tools []Tool, call ToolCall, emit func(Event)) toolResult {
	for _, t := range tools {
		if t.Name == call.Name {
			out, err := t.Run(ctx, sessionID, call.Input, emit)
			if err != nil {
				return toolResult{Type: "tool_result", ToolUseID: call.ID, Content: err.Error(), IsError: true}
			}
			noteCall(ctx, call.Name)
			return toolResult{Type: "tool_result", ToolUseID: call.ID, Content: out}
		}
	}
	return toolResult{Type: "tool_result", ToolUseID: call.ID, Content: "unknown tool " + call.Name, IsError: true}
}

// End writes the session note and closes the session. Calling it again on an
// ended session regenerates the note.
func (s *Service) End(ctx context.Context, sessionID int64) (*database.Note, error) {
	defer s.lock(sessionID)()
	req, err := s.request(ctx, sessionID, false)
	if err != nil {
		return nil, err
	}
	msgs, err := s.store.Messages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// A greeting the user never answered is not a session.
	if !slices.ContainsFunc(msgs, func(m database.Message) bool { return m.Role == "user" && m.Text != "" }) {
		return nil, ErrEmptySession
	}
	req.Kind = "note"
	themes, err := s.store.ThemeCounts(ctx, 50)
	if err != nil {
		return nil, err
	}
	raw, err := s.model.Structured(ctx, req, "[Session ended] Write the session note for this conversation now. Use only what was actually said."+ThemesInUse(themes), noteSchema)
	if err != nil {
		return nil, err
	}
	var draft NoteDraft
	if err := json.Unmarshal(raw, &draft); err != nil {
		return nil, fmt.Errorf("parse note: %w", err)
	}
	people, err := s.store.People(ctx)
	if err != nil {
		return nil, err
	}
	ratings, err := s.store.FeelingRatings(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	draft.Feelings = withRatings(draft.Feelings, ratings)
	for i := range draft.Feelings {
		draft.Feelings[i].Intensity = min(max(draft.Feelings[i].Intensity, 0), 10)
		// Store who a feeling was about exactly as people spells them, so Insights groups it.
		if p := database.MatchPerson(people, draft.Feelings[i].About); p != nil {
			draft.Feelings[i].About = p.Name
		}
	}
	n := database.Note{
		SessionID: sessionID, SummaryMd: draft.SummaryMd, Themes: nonNil(draft.Themes),
		Feelings: database.Feelings(nonNil(draft.Feelings)), SkillsDiscussed: s.librarySlugs(draft.SkillsDiscussed),
	}
	if err := s.store.EndSession(ctx, sessionID, draft.Title, n); err != nil {
		return nil, err
	}
	return s.store.Note(ctx, sessionID)
}

// librarySlugs keeps the slugs the library has: the note links each one, so a technique
// from outside the library would read as one of its skills.
func (s *Service) librarySlugs(slugs []string) []string {
	lib := s.lib.Get()
	out := []string{}
	for _, slug := range slugs {
		if _, ok := lib.Get(slug); ok {
			out = append(out, slug)
		}
	}
	return out
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// ThemesInUse lists the most common existing themes for a note or digest
// request, so a recurring pattern keeps one wording.
func ThemesInUse(themes []database.ThemeCount) string {
	if len(themes) == 0 {
		return ""
	}
	names := make([]string, len(themes))
	for i, t := range themes {
		names[i] = t.Theme
	}
	return "\n\nThemes already used: " + strings.Join(names, "; ") + ". When one fits, reuse its exact wording; add a new theme only for something different."
}

// withRatings puts the user's own ratings from rating cards into a note's feelings: the
// latest rating of a feeling about the same person or topic replaces Eddy's number, and a
// feeling the note missed is added.
func withRatings(fs []database.Feeling, ratings []database.FeelingRating) []database.Feeling {
	for _, r := range ratings { // oldest first, so the latest wins
		i := slices.IndexFunc(fs, func(f database.Feeling) bool {
			return strings.EqualFold(f.Name, r.Name) && strings.EqualFold(strings.TrimSpace(f.About), strings.TrimSpace(r.About))
		})
		if i < 0 {
			fs = append(fs, database.Feeling{Name: r.Name, About: r.About})
			i = len(fs) - 1
		}
		fs[i].Intensity, fs[i].Rated = r.Intensity, true
	}
	return fs
}
