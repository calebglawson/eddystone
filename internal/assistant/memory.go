package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

var memorySchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"memory_md"},
	"properties": map[string]any{
		"memory_md": map[string]any{"type": "string", "description": "The full updated client memory, Markdown."},
	},
}

// memoryRules says what the memory holds. It keeps out what the profile,
// timeline, goals and commitments already carry, so nothing is tracked twice.
func memoryRules() string {
	headings := "## Recurring patterns (how situations tend to play out for them)\n" +
		"## Active topics (what is live right now)\n" +
		"## Insights and shifts (what has landed or changed, with dates)\n" +
		"## Open threads (unfinished things worth returning to; not commitments. Each bullet: the thread; covered so far, with dates; not yet)\n" +
		"## Attention (only genuine risk signals: self-harm, harm to others, being in danger; dated; remove once resolved)\n"
	return "Write the client memory in full, as Markdown with these headings in this order (leave out a heading with nothing under it):\n" + headings + `
Rules:
- Short bullets, at most about 120 lines in all.
- Merge new material into existing bullets instead of adding near-duplicates. Drop items that are resolved or no longer relevant.
- Absolute dates (YYYY-MM-DD), never relative ones like "last week".
- An open thread means something is left, not that it was never discussed. When a session touched one, add to its covered part with that session's date and take what is now done out of not yet; never leave a touched thread reading as untouched. Drop a thread once nothing is left.
- Do not restate what about_the_user, people, life_timeline, active_goals, open_commitments (with their practice reps) or bring_to_therapy already say. Refer to people by the names and spellings in people, and to the user with the pronouns in identity.
- Lasting facts about other people belong in their people profiles, not here; keep only what is live in the reflection work (a conflict that's ongoing, a conversation they're planning).
- Leave out lasting biographical facts (relationships, history, work, values, strengths); those belong in the profile, offered through suggest_profile_update. Drop such lines here once about_the_user covers them.
- Only what was actually said. No diagnoses, no speculation presented as fact.`
}

// UpdateMemory folds an ended session into the client memory. Folding the same
// session twice (a regenerated note) does nothing.
func (s *Service) UpdateMemory(ctx context.Context, sessionID int64) error {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	mem, err := s.store.Memory(ctx)
	if err != nil {
		return err
	}
	if mem.SourceSessionID != nil && *mem.SourceSessionID == sessionID {
		return nil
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
	prompt += "Update client_memory with what this session added or changed. The current memory is in client_memory above; rewrite it, keeping what still holds. " + memoryRules()
	return s.writeMemory(ctx, req, prompt, sessionID)
}

// BackfillMemory rebuilds the client memory from every session note, oldest first.
func (s *Service) BackfillMemory(ctx context.Context) error {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	notes, err := s.store.AllNotes(ctx)
	if err != nil {
		return err
	}
	if len(notes) == 0 {
		// Nothing left to build from (the last noted session was deleted).
		_, err := s.store.SaveMemory(ctx, "", nil)
		return err
	}
	req, err := s.request(ctx, 0, false)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("[Building client memory] These are all their session notes, oldest first:\n<all_session_notes>\n")
	for _, n := range notes {
		fmt.Fprintf(&b, "## %s: %s\n%s\n\n", n.StartedAt.In(s.store.Location(ctx)).Format("2006-01-02"), n.Title, n.SummaryMd)
	}
	b.WriteString("</all_session_notes>\n\nBuild client_memory from scratch from these notes, replacing whatever it holds now, weighting recent sessions when things have changed. ")
	b.WriteString(memoryRules())
	return s.writeMemory(ctx, req, b.String(), notes[len(notes)-1].Session.ID)
}

func (s *Service) writeMemory(ctx context.Context, req Request, prompt string, source int64) error {
	req.Kind, req.SessionID = "memory", source
	raw, err := s.model.Structured(ctx, req, prompt, memorySchema)
	if err != nil {
		return err
	}
	var out struct {
		MemoryMd string `json:"memory_md"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("parse memory: %w", err)
	}
	if strings.TrimSpace(out.MemoryMd) == "" {
		return fmt.Errorf("model returned an empty memory")
	}
	_, err = s.store.SaveMemory(ctx, strings.TrimSpace(out.MemoryMd), &source)
	return err
}
