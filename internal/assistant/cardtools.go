package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"eddystone/internal/cards"
	"eddystone/internal/database"
)

// The tools here let the user do by voice what they can do by tapping a card. Each one goes
// through package cards, the same checks a tap goes through.

// cardToolDefs are non-strict: the strict grammar is near its size limit (see Tool.Strict).
func (s *Service) cardToolDefs() []Tool {
	idOf := func(where string) map[string]any {
		return map[string]any{"type": "integer", "description": "The #id from " + where + "."}
	}
	return []Tool{
		{
			Name: "decide_card",
			Description: "Accept or dismiss a card that is waiting for the user, when they clearly ask you to in their latest message " +
				"(\"keep the walking one\", \"no, drop that\"). With several waiting and no clear pick, ask which one first. " +
				"Accepting with edits is the same as the card's Edit then Save: send only what they changed. " +
				"Adding to or changing a waiting goal or commitment is not accepting it: use revise, which keeps it waiting, " +
				"and accept only when they say yes to the card itself.",
			Schema: map[string]any{
				"properties": map[string]any{
					"card":     map[string]any{"type": "string", "enum": []string{"goal", "commitment", "suggestion"}},
					"id":       idOf("cards_waiting, commitments_this_session or pending_profile_suggestions"),
					"decision": map[string]any{"type": "string", "enum": []string{"accept", "dismiss", "revise"}, "description": "revise: goal or commitment only; applies edits and leaves it waiting."},
					"edits": map[string]any{"type": "object", "description": "Only with accept or revise, only what the user changed. " +
						"Goal: title, why_md, target_on (YYYY-MM-DD), target_time (HH:MM), link_commitment_ids (which offered commitments to link). " +
						"Commitment: description, due_on, due_time, goal_id. " +
						"Suggestion: about_text (about); title, body_md, occurred_on, occurred_time, period_label (timeline); " +
						"fields (person, identity, term or commitment-change values, the whole object as the card shows it)."},
				},
				"required": []string{"card", "id", "decision"},
			},
			Run: s.decideCard,
		},
		{
			Name: "update_commitment",
			Description: "Change an accepted commitment when the user asks: mark it done (with how it went), drop it, bring a dropped one back, " +
				"or change what it says, when it's due, its goal or its skill. For times practiced use log_practice.",
			Schema: map[string]any{
				"properties": map[string]any{
					"id":          idOf("open_commitments or commitments_this_session"),
					"status":      map[string]any{"type": "string", "enum": []string{"done", "dropped", "active"}},
					"outcome_md":  map[string]any{"type": "string", "description": "How it went, in their words, when marking it done or dropping it."},
					"helpfulness": map[string]any{"type": "integer", "description": "1-5, only if they said how much it helped."},
					"description": map[string]any{"type": "string"},
					"due_on":      map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD, or null to clear."},
					"due_time":    map[string]any{"type": []string{"string", "null"}, "description": "HH:MM, or null to clear."},
					"goal_id":     map[string]any{"type": []string{"integer", "null"}, "description": "An active goal's #id, or null to unlink."},
					"skill_slug":  map[string]any{"type": []string{"string", "null"}, "description": "A library skill's slug (not an idea), or null to unlink."},
				},
				"required": []string{"id"},
			},
			Run: s.updateCommitment,
		},
		{
			Name:        "update_goal",
			Description: "Change an accepted goal when the user asks: mark it achieved, drop it, bring it back, or change its title, why or target date.",
			Schema: map[string]any{
				"properties": map[string]any{
					"id":          idOf("active_goals"),
					"status":      map[string]any{"type": "string", "enum": []string{"achieved", "dropped", "active"}},
					"title":       map[string]any{"type": "string"},
					"why_md":      map[string]any{"type": "string"},
					"target_on":   map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD, or null to clear."},
					"target_time": map[string]any{"type": []string{"string", "null"}, "description": "HH:MM, or null to clear."},
				},
				"required": []string{"id"},
			},
			Run: s.updateGoal,
		},
		{
			Name: "delete_practice",
			Description: "Take back a time practiced when the user says it was logged by mistake or twice (\"undo that last one\", \"Tuesday's didn't happen\"). " +
				"Deletes the latest one logged on that commitment, or the latest one on done_on.",
			Schema: map[string]any{
				"properties": map[string]any{
					"commitment_id": idOf("open_commitments or commitments_this_session"),
					"done_on":       map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD of the one to take back, or null for the latest."},
				},
				"required": []string{"commitment_id"},
			},
			Run: s.deletePractice,
		},
		{
			Name:        "set_voice",
			Description: "Change the voice replies are read aloud in, when the user picks one (from the voice card or by name).",
			Schema: map[string]any{
				"properties": map[string]any{
					"voice": map[string]any{"type": "string", "description": "The voice's name, like heart, or its id, like af_heart."},
				},
				"required": []string{"voice"},
			},
			Run: s.setVoice,
		},
		{
			Name:        "record_rating",
			Description: "Save how strong a feeling is for the user right now, 0 to 10, when they tell you a number (the rating card by voice).",
			Schema: map[string]any{
				"properties": map[string]any{
					"feeling":   map[string]any{"type": "string", "description": "One feeling word, like anxious."},
					"about":     map[string]any{"type": "string", "description": "Who or what it's about, if they said; else empty."},
					"intensity": map[string]any{"type": "integer", "description": "0-10."},
				},
				"required": []string{"feeling", "intensity"},
			},
			Run: s.recordRating,
		},
		{
			Name: "suggest_timeline_edit",
			Description: "Suggest correcting an event already in life_timeline when the user says it's wrong or wants it changed (the date, the title, the details). " +
				"Call read_timeline_events first and give every field as it should end up, so nothing is lost. The user sees a card they can accept, edit or dismiss.",
			Schema: map[string]any{
				"properties": map[string]any{
					"timeline_event_id": idOf("life_timeline"),
					"occurred_on":       map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD if known, else null."},
					"occurred_time":     map[string]any{"type": []string{"string", "null"}, "description": "HH:MM (24-hour) only if they said what time; else null."},
					"period_label":      map[string]any{"type": "string", "description": "A label like 'Summer 2014' when there is no exact date; else empty."},
					"title":             map[string]any{"type": "string"},
					"body_md":           map[string]any{"type": "string"},
					"category":          map[string]any{"type": "string"},
					"reason":            map[string]any{"type": "string", "description": "One short sentence for the user."},
				},
				"required": []string{"timeline_event_id", "title", "reason"},
			},
			Run: s.suggestTimelineEdit,
		},
		{
			Name:        "delete_rating",
			Description: "Take back a feeling rating from this session when the user says it was wrong or logged by mistake (\"scratch that rating\"). Deletes the latest one, or the latest for feeling.",
			Schema: map[string]any{
				"properties": map[string]any{
					"feeling": map[string]any{"type": "string", "description": "The feeling word of the one to take back, or empty for the latest."},
				},
				"required": []string{},
			},
			Run: s.deleteRating,
		},
	}
}

// cardError turns a refused change into a sentence for Eddy; other errors stay errors.
func cardError(err error) (string, error) {
	var bad cards.Invalid
	switch {
	case errors.As(err, &bad):
		return "", fmt.Errorf("not changed: %s", bad.Error())
	case cards.Conflict(err):
		return "", fmt.Errorf("not changed: %s; it may already have been decided on the card", err.Error())
	case errors.Is(err, database.ErrNotFound):
		return "", errors.New("not changed: there is no such card")
	}
	return "", err
}

// withEdits decodes the edits into a patch, then sets the field the decision controls.
func withEdits[T any](edits json.RawMessage, patch *T) error {
	if len(edits) == 0 || string(edits) == "null" {
		return nil
	}
	if err := json.Unmarshal(edits, patch); err != nil {
		return fmt.Errorf("not changed: edits don't fit this card: %w", err)
	}
	return nil
}

func (s *Service) decideCard(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		Card     string          `json:"card"`
		ID       int64           `json:"id"`
		Decision string          `json:"decision"`
		Edits    json.RawMessage `json:"edits"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	accept, revise := in.Decision == "accept", in.Decision == "revise"
	if !accept && !revise && in.Decision != "dismiss" {
		return "", errors.New("decision must be accept, dismiss or revise")
	}
	if in.Decision == "dismiss" {
		in.Edits = nil
	} else if revise && (len(in.Edits) == 0 || string(in.Edits) == "null") {
		return "", errors.New("not changed: revise needs edits")
	}
	switch in.Card {
	case "goal":
		if g, err := s.store.Goal(ctx, in.ID); err != nil || g.Status != database.GoalStatusProposed {
			return waitingOnly(err)
		}
		var p cards.GoalPatch
		if err := withEdits(in.Edits, &p); err != nil {
			return "", err
		}
		if !revise {
			status := database.GoalStatus(map[bool]string{true: "active", false: "dropped"}[accept])
			p.Status = &status
		}
		g, err := cards.PatchGoal(ctx, s.store, in.ID, p)
		if err != nil {
			return cardError(err)
		}
		return fmt.Sprintf("%s the goal %q%s.", verb(in.Decision), g.Title, stillWaiting(revise)), nil
	case "commitment":
		if c, err := s.store.Commitment(ctx, in.ID); err != nil || c.Status != database.CommitmentStatusProposed {
			return waitingOnly(err)
		}
		var p cards.CommitmentPatch
		if err := withEdits(in.Edits, &p); err != nil {
			return "", err
		}
		if !revise {
			status := database.CommitmentStatus(map[bool]string{true: "active", false: "dropped"}[accept])
			p.Status = &status
		}
		c, err := cards.PatchCommitment(ctx, s.store, in.ID, p)
		if err != nil {
			return cardError(err)
		}
		return fmt.Sprintf("%s the commitment %q%s%s.", verb(in.Decision), c.Description, dueNote(c), stillWaiting(revise)), nil
	case "suggestion":
		if revise {
			return "", errors.New("not changed: revise is for goals and commitments; call the tool that made the suggestion again to change it")
		}
		var d cards.SuggestionDecision
		if err := withEdits(in.Edits, &d); err != nil {
			return "", err
		}
		d.Status = database.SuggestionStatus(map[bool]string{true: "accepted", false: "dismissed"}[accept])
		p, err := cards.ResolveSuggestion(ctx, s.store, in.ID, d)
		if err != nil {
			return cardError(err)
		}
		people, _ := s.store.People(ctx)
		return fmt.Sprintf("%s: %s.", verb(in.Decision), suggestionSummary(p, people)), nil
	}
	return "", errors.New("card must be goal, commitment or suggestion")
}

func waitingOnly(err error) (string, error) {
	if err != nil {
		return cardError(err)
	}
	return "", errors.New("not changed: that card isn't waiting any more; use update_goal or update_commitment for accepted ones")
}

func verb(decision string) string {
	return map[string]string{"accept": "Accepted", "dismiss": "Dismissed", "revise": "Revised"}[decision]
}

func stillWaiting(revise bool) string {
	if revise {
		return "; it is still waiting for the user to accept"
	}
	return ""
}

func dueNote(c database.Commitment) string {
	if c.DueOn == nil {
		return ""
	}
	return ", due " + dayTime(*c.DueOn, c.DueTime)
}

func (s *Service) updateCommitment(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		ID int64 `json:"id"`
		cards.CommitmentPatch
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	if cur, err := s.store.Commitment(ctx, in.ID); err != nil {
		return cardError(err)
	} else if cur.Status == database.CommitmentStatusProposed {
		return "", errors.New("not changed: that commitment is still waiting; use decide_card")
	}
	if err := cards.CheckSkill(s.lib.Get(), in.CommitmentPatch); err != nil {
		return cardError(err)
	}
	c, err := cards.PatchCommitment(ctx, s.store, in.ID, in.CommitmentPatch)
	if err != nil {
		return cardError(err)
	}
	return fmt.Sprintf("Saved: %q is %s%s.", c.Description, c.Status, dueNote(c)), nil
}

func (s *Service) updateGoal(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		ID int64 `json:"id"`
		cards.GoalPatch
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	in.LinkCommitmentIDs = nil
	if cur, err := s.store.Goal(ctx, in.ID); err != nil {
		return cardError(err)
	} else if cur.Status == database.GoalStatusProposed {
		return "", errors.New("not changed: that goal is still waiting; use decide_card")
	}
	g, err := cards.PatchGoal(ctx, s.store, in.ID, in.GoalPatch)
	if err != nil {
		return cardError(err)
	}
	return fmt.Sprintf("Saved: the goal %q is %s.", g.Title, g.Status), nil
}

func (s *Service) setVoice(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		Voice string `json:"voice"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	if s.Voices == nil {
		return "", errors.New("reading aloud isn't set up on this server")
	}
	voices, err := s.Voices(ctx)
	if err != nil || len(voices) == 0 {
		return "", errors.New("couldn't list the voices right now")
	}
	want := strings.ToLower(strings.TrimSpace(in.Voice))
	for _, v := range voices {
		if v == want || strings.HasSuffix(v, "_"+want) {
			if _, err := s.store.UpdateSettings(ctx, database.SettingsUpdate{Voice: &v}); err != nil {
				return "", err
			}
			return fmt.Sprintf("Replies are now read in the voice %s. It applies from the next reply.", v), nil
		}
	}
	return "", fmt.Errorf("no voice called %q; these are available: %s", in.Voice, strings.Join(voices, ", "))
}

func (s *Service) recordRating(ctx context.Context, sessionID int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		Feeling   string `json:"feeling"`
		About     string `json:"about"`
		Intensity *int   `json:"intensity"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	r, err := cards.AddRating(ctx, s.store, sessionID, in.Feeling, in.About, in.Intensity)
	if err != nil {
		return cardError(err)
	}
	return fmt.Sprintf("Saved %q at %d/10%s.", r.Name, r.Intensity, aboutNote(r.About)), nil
}

// suggestTimelineEdit is suggest_profile_update's timeline card pointed at an existing event; it's
// its own non-strict tool because the strict grammar has no room for another field (see Tool.Strict).
func (s *Service) suggestTimelineEdit(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in map[string]any
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if in["timeline_event_id"] == nil {
		return "", errors.New("timeline_event_id is required")
	}
	in["kind"] = "timeline"
	input, _ = json.Marshal(in)
	return s.suggestProfileUpdate(ctx, sessionID, input, emit)
}

func (s *Service) deleteRating(ctx context.Context, sessionID int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		Feeling string `json:"feeling"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	feeling := strings.TrimSpace(in.Feeling)
	ratings, err := s.store.FeelingRatings(ctx, sessionID) // oldest first
	if err != nil {
		return "", err
	}
	for i := len(ratings) - 1; i >= 0; i-- {
		r := ratings[i]
		if feeling != "" && !strings.EqualFold(r.Name, feeling) {
			continue
		}
		if err := s.store.DeleteFeelingRating(ctx, r.ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("Deleted the rating %q at %d/10%s.", r.Name, r.Intensity, aboutNote(r.About)), nil
	}
	if feeling != "" {
		return "", fmt.Errorf("not changed: no rating of %q in this session", feeling)
	}
	return "", errors.New("not changed: no ratings in this session")
}

func (s *Service) deletePractice(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		CommitmentID int64   `json:"commitment_id"`
		DoneOn       *string `json:"done_on"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", err
	}
	practices, err := s.store.Practices(ctx) // oldest first
	if err != nil {
		return "", err
	}
	var mine []database.Practice
	for _, r := range practices {
		if r.CommitmentID == in.CommitmentID {
			mine = append(mine, r)
		}
	}
	pick := -1
	for i, r := range mine {
		if in.DoneOn == nil || r.DoneOn.String() == *in.DoneOn {
			pick = i
		}
	}
	if pick < 0 {
		if in.DoneOn != nil {
			return "", fmt.Errorf("not changed: nothing practiced on %s for that commitment", *in.DoneOn)
		}
		return "", errors.New("not changed: that commitment has no times practiced")
	}
	if err := s.store.DeletePractice(ctx, mine[pick].ID); err != nil {
		return "", err
	}
	return fmt.Sprintf("Deleted the time practiced on %s. %d left on this commitment.", mine[pick].DoneOn, len(mine)-1), nil
}
