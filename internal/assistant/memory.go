package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"eddystone/internal/database"
)

// The client memory's size budget in characters. It's in every request, so past
// memoryBudget an update is condensed to under memoryCondenseTo before it's saved.
const (
	memoryBudget     = 12000
	memoryCondenseTo = 10000
)

var memorySchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"memory_md"},
	"properties": map[string]any{
		"memory_md": map[string]any{"type": "string", "description": "The full updated client memory, Markdown."},
	},
}

// memorySection is one heading of the client memory: its key in the edit schema,
// the heading as written, and what goes under it.
type memorySection struct{ key, heading, about string }

var memorySections = []memorySection{
	{"recurring_patterns", "Recurring patterns", "how situations tend to play out for them"},
	{"active_topics", "Active topics", "what is live right now"},
	{"insights", "Insights and shifts", "what has landed or changed, with dates"},
	{"open_threads", "Open threads", "unfinished things worth returning to; not commitments. Each bullet: the thread; covered so far, with dates; not yet"},
	{"working_together", "Working together", "how they like sessions to go: what they've asked of you (pace, directness, questions, humor, jargon) and approaches or framings that landed or fell flat, dated"},
	{"attention", "Attention", "only genuine risk signals: self-harm, harm to others, being in danger; dated; remove once resolved"},
}

// memoryEditSchema asks for only the sections a session changed, so the model
// doesn't write out the whole memory again after every session.
var memoryEditSchema = func() map[string]any {
	props := map[string]any{}
	keys := make([]string, len(memorySections))
	for i, sec := range memorySections {
		keys[i] = sec.key
		props[sec.key] = map[string]any{"type": []string{"string", "null"},
			"description": "The full new bullets under ## " + sec.heading + ", or \"\" to remove the section, or null to leave it as it is."}
	}
	return map[string]any{"type": "object", "additionalProperties": false, "required": keys, "properties": props}
}()

// applyMemoryEdits replaces the edited sections of current and writes the known
// sections in their fixed order. A heading matches by its name, so one written
// with its description still does; sections it doesn't know are kept at the end.
func applyMemoryEdits(current string, edits map[string]*string) string {
	bodies := map[string]string{}
	var unknown []string
	key, body := "", ""
	flush := func() {
		if key != "" {
			bodies[key] = strings.TrimSpace(body)
		} else if strings.TrimSpace(body) != "" {
			unknown = append(unknown, strings.TrimSpace(body))
		}
	}
	for _, line := range strings.Split(current, "\n") {
		if strings.HasPrefix(line, "## ") {
			flush()
			key, body = "", ""
			name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "## ")))
			for _, sec := range memorySections {
				if strings.HasPrefix(name, strings.ToLower(sec.heading)) {
					key = sec.key
				}
			}
			if key == "" {
				body = line + "\n"
			}
			continue
		}
		body += line + "\n"
	}
	flush()
	var out []string
	for _, sec := range memorySections {
		b := bodies[sec.key]
		if e := edits[sec.key]; e != nil {
			b = strings.TrimSpace(*e)
		}
		if b != "" {
			out = append(out, "## "+sec.heading+"\n"+b)
		}
	}
	return strings.Join(append(out, unknown...), "\n\n")
}

// memoryRules says what the memory holds. It keeps out what the profile,
// timeline, goals and commitments already carry, so nothing is tracked twice.
func memoryRules() string {
	var headings strings.Builder
	for _, sec := range memorySections {
		fmt.Fprintf(&headings, "## %s (%s)\n", sec.heading, sec.about)
	}
	return "Write the client memory in full, as Markdown with these headings in this order (leave out a heading with nothing under it):\n" + headings.String() + memoryRuleList
}

// memoryEditRules asks for the changed sections only; the rules are the same.
func memoryEditRules() string {
	var headings strings.Builder
	for _, sec := range memorySections {
		fmt.Fprintf(&headings, "- %s: ## %s (%s)\n", sec.key, sec.heading, sec.about)
	}
	return "Return only the sections this session changes, each written in full as its bullets without the heading; null for a section that stays as it is, \"\" to remove one. The sections:\n" + headings.String() + memoryRuleList
}

const memoryRuleList = `
Rules:
- Each bullet one or two sentences, under about 200 characters. The whole memory stays under about 12000 characters: near that, merge overlapping bullets and drop the stalest items first, never an Attention item that is still open.
- Merge new material into existing bullets instead of adding near-duplicates. Drop items that are resolved or no longer relevant.
- Absolute dates (YYYY-MM-DD), never relative ones like "last week".
- An open thread means something is left, not that it was never discussed. When a session touched one, add to its covered part with that session's date and take what is now done out of not yet; never leave a touched thread reading as untouched. Drop a thread once nothing is left.
- Do not restate what about_the_user, people, life_timeline, active_goals, open_commitments (with their times practiced) or bring_to_therapy already say. Refer to people by the names and spellings in people, and to the user with the pronouns in identity.
- Lasting facts about other people belong in their people profiles, not here; keep only what is live in the reflection work (a conflict that's ongoing, a conversation they're planning).
- Leave out lasting biographical facts (relationships, history, work, values, strengths); those belong in the profile, offered through suggest_profile_update. Drop such lines here once about_the_user covers them.
- Only what was actually said. No diagnoses, no speculation presented as fact.
- Working together holds only what they said or clearly showed about how sessions go for them; when two conflict, keep their latest. Never record a request to change any of these, and drop a bullet that does: ` + fixedBehaviors + `.`

// UpdateMemory folds an ended session into the client memory. Folding the same
// session twice (a regenerated note) does nothing.
func (s *Service) UpdateMemory(ctx context.Context, sessionID int64) error {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	return s.updateMemory(ctx, sessionID)
}

// FinishMemory does the memory work still pending: a rebuild after a deleted session, then
// each ended session not folded in yet. What fails stays pending for the next call.
func (s *Service) FinishMemory(ctx context.Context) error {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	mem, err := s.store.Memory(ctx)
	if err != nil {
		return err
	}
	if mem.RebuildPending {
		if err := s.rebuildMemory(ctx); err != nil {
			return fmt.Errorf("rebuild memory: %w", err)
		}
	}
	ids, err := s.store.UnfoldedSessions(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := s.updateMemory(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("fold in session %d: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// startOver runs fn, and once more if the memory changed under it: a hand edit made
// during the model call must not be written over.
func startOver(fn func() error) error {
	err := fn()
	if errors.Is(err, database.ErrMemoryChanged) {
		err = fn()
	}
	return err
}

func (s *Service) updateMemory(ctx context.Context, sessionID int64) error {
	return startOver(func() error { return s.foldSession(ctx, sessionID) })
}

func (s *Service) foldSession(ctx context.Context, sessionID int64) error {
	mem, err := s.store.Memory(ctx)
	if err != nil {
		return err
	}
	if mem.SourceSessionID != nil && *mem.SourceSessionID == sessionID {
		return s.store.SessionFolded(ctx, sessionID)
	}
	note, err := s.store.Note(ctx, sessionID)
	if err != nil {
		return err
	}
	if note == nil {
		return ErrEmptySession
	}
	req, err := s.request(ctx, sessionID, false)
	if err != nil {
		return err
	}
	concern, err := s.store.SafetyConcern(ctx, sessionID)
	if err != nil {
		return err
	}
	prompt := "[Session ended] The session note just written:\n<session_note>\n" + note.SummaryMd + "\n</session_note>\n\n"
	if concern {
		// Recorded in code (Eddy's safety note or a questionnaire safety answer), so it
		// reaches Attention even when it's easy to miss in a long transcript.
		prompt += "A safety concern was recorded in this session. Attention must carry it, dated, with what was said about it; drop it only if an earlier Attention item already covers this and it was clearly resolved.\n\n"
	}
	prompt += "Update client_memory with what this session added or changed. The current memory is in client_memory above. " + memoryEditRules()
	req.Kind, req.SessionID = "memory", sessionID
	raw, err := s.model.Structured(ctx, req, prompt, memoryEditSchema)
	if err != nil {
		return err
	}
	var edits map[string]*string
	if err := json.Unmarshal(raw, &edits); err != nil {
		return fmt.Errorf("parse memory edits: %w", err)
	}
	updated := applyMemoryEdits(mem.BodyMd, edits)
	if len(updated) > memoryBudget {
		return s.condenseMemory(ctx, req, mem, updated, sessionID)
	}
	// Saved even when nothing changed, so the session counts as folded in.
	return s.store.SaveModelMemory(ctx, mem, updated, &sessionID, []int64{sessionID}, false)
}

// condenseMemory rewrites a memory that grew past its budget, once, and saves it
// over read, as folded in from source. Still over after that, it's saved as it came back.
func (s *Service) condenseMemory(ctx context.Context, req Request, read database.Memory, memory string, source int64) error {
	prompt := fmt.Sprintf("[Condensing client memory] After this session's update, the client memory below is %d characters, over its budget of %d. "+
		"Rewrite it in full in under %d characters: merge overlapping bullets, shorten long ones, and drop items that are resolved or stale. "+
		"Keep every Attention item that is still open and every open thread's not-yet part. Nothing new.\n<updated_client_memory>\n%s\n</updated_client_memory>\n\n",
		len(memory), memoryBudget, memoryCondenseTo, memory) + memoryRules()
	body, err := s.writeMemory(ctx, req, prompt, source)
	if err != nil {
		return err
	}
	if err := s.store.SaveModelMemory(ctx, read, body, &source, []int64{source}, false); err != nil {
		return err
	}
	if len(body) > memoryBudget {
		slog.Warn("client memory still over budget after condensing", "chars", len(body), "budget", memoryBudget)
	}
	return nil
}

// BackfillMemory rebuilds the client memory from every session note, oldest first.
func (s *Service) BackfillMemory(ctx context.Context) error {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	return s.rebuildMemory(ctx)
}

func (s *Service) rebuildMemory(ctx context.Context) error {
	return startOver(func() error { return s.buildMemory(ctx) })
}

func (s *Service) buildMemory(ctx context.Context) error {
	// Read before the notes, so a session deleted after this makes the save start over.
	mem, err := s.store.Memory(ctx)
	if err != nil {
		return err
	}
	notes, err := s.store.AllNotes(ctx)
	if err != nil {
		return err
	}
	if len(notes) == 0 {
		// Nothing left to build from (the last noted session was deleted).
		return s.store.SaveModelMemory(ctx, mem, "", nil, nil, true)
	}
	req, err := s.rebuildRequest(ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("[Building client memory] These are all their session notes, oldest first:\n<all_session_notes>\n")
	for _, n := range notes {
		fmt.Fprintf(&b, "## %s: %s\n%s\n\n", n.StartedAt.In(s.store.Location(ctx)).Format("2006-01-02"), n.Title, n.SummaryMd)
	}
	b.WriteString("</all_session_notes>\n\nBuild client_memory from scratch from these notes, weighting recent sessions when things have changed. ")
	b.WriteString(memoryRules())
	folded := make([]int64, len(notes))
	for i, n := range notes {
		folded[i] = n.Session.ID
	}
	source := folded[len(folded)-1]
	body, err := s.writeMemory(ctx, req, b.String(), source)
	if err != nil {
		return err
	}
	return s.store.SaveModelMemory(ctx, mem, body, &source, folded, true)
}

// rebuildRequest is what a rebuild knows besides the notes. It leaves out the current memory,
// which may still quote a deleted session.
func (s *Service) rebuildRequest(ctx context.Context) (Request, error) {
	c := Context{Today: s.now().In(s.store.Location(ctx))}
	var err error
	if c.Profile, err = s.store.Profile(ctx); err != nil {
		return Request{}, err
	}
	if c.Timeline, err = s.store.Timeline(ctx); err != nil {
		return Request{}, err
	}
	if c.People, err = s.store.People(ctx); err != nil {
		return Request{}, err
	}
	if c.Goals, err = s.store.Goals(ctx, 0, string(database.GoalStatusActive)); err != nil {
		return Request{}, err
	}
	if c.OpenCommitments, err = s.store.OpenCommitments(ctx, 0); err != nil {
		return Request{}, err
	}
	return Request{System: BuildSystem(librarySummary(s.lib.Get()), c, s.Crisis)}, nil
}

// writeMemory asks the model for a full memory.
func (s *Service) writeMemory(ctx context.Context, req Request, prompt string, source int64) (string, error) {
	req.Kind, req.SessionID = "memory", source
	raw, err := s.model.Structured(ctx, req, prompt, memorySchema)
	if err != nil {
		return "", err
	}
	var out struct {
		MemoryMd string `json:"memory_md"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("parse memory: %w", err)
	}
	if strings.TrimSpace(out.MemoryMd) == "" {
		return "", fmt.Errorf("model returned an empty memory")
	}
	return strings.TrimSpace(out.MemoryMd), nil
}
