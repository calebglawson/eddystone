package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"eddystone/internal/database"
)

func (s *Service) logPractice(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		CommitmentID int64   `json:"commitment_id"`
		DoneOn       *string `json:"done_on"`
		Note         string  `json:"note"`
		TargetTimes  *int32  `json:"target_times"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	cm, err := s.store.Commitment(ctx, in.CommitmentID)
	if err != nil {
		return "", fmt.Errorf("no commitment #%d; use an id from open_commitments", in.CommitmentID)
	}
	if cm.Status != database.CommitmentStatusActive {
		return "", fmt.Errorf("commitment #%d is %s, not open; practice is logged on open (accepted) commitments", cm.ID, cm.Status)
	}
	key := fmt.Sprintf("log_practice:%d", cm.ID)
	if calledThisTurn(ctx, func(k string) bool { return k == key }) {
		return "", fmt.Errorf("a time practiced on commitment #%d was already logged in this reply; log once per occasion", cm.ID)
	}
	today := database.NewDay(time.Now().In(s.store.Location(ctx)))
	day := today
	if d, err := parseDay(in.DoneOn, "done_on"); err != nil {
		return "", err
	} else if d != nil {
		if d.After(today.Time) {
			return "", errors.New("done_on is in the future; use the day it happened")
		}
		day = *d
	}
	if in.TargetTimes != nil && (*in.TargetTimes < 1 || *in.TargetTimes > 100) {
		return "", errors.New("target_times must be 1 to 100, or null")
	}
	if _, err := s.store.AddPractice(ctx, cm.ID, &sessionID, day, strings.TrimSpace(in.Note)); err != nil {
		return "", errors.New("could not save it")
	}
	noteCall(ctx, key)
	target := cm.TargetTimes
	if in.TargetTimes != nil {
		if err := s.store.SetTargetTimes(ctx, cm.ID, in.TargetTimes); err != nil {
			return "", errors.New("saved it, but could not set target_times")
		}
		target = in.TargetTimes
	}
	counts, err := s.store.PracticeCounts(ctx)
	if err != nil {
		return "", err
	}
	n := counts[cm.ID].Count
	emit(Event{Type: "tool", Text: "Logged a time practiced"})
	if target == nil {
		return fmt.Sprintf("Logged. That's %d %s so far.", n, plural(n, "time", "times")), nil
	}
	msg := fmt.Sprintf("Logged. That's %d of %d.", n, *target)
	if n >= int(*target) {
		msg += " That reaches the target: ask whether they'd like to mark it done (suggest_commitment_update) rather than assuming."
	}
	return msg, nil
}

func (s *Service) addTherapyItem(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Item string `json:"item"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	item := strings.TrimSpace(in.Item)
	if item == "" {
		return "", errors.New("item is required")
	}
	open, err := s.store.TherapyItems(ctx, false)
	if err != nil {
		return "", err
	}
	for _, t := range open {
		if strings.EqualFold(strings.TrimSpace(t.BodyMd), item) {
			return "Already on their bring-to-therapy list.", nil
		}
	}
	if _, err := s.store.AddTherapyItem(ctx, item, &sessionID); err != nil {
		return "", errors.New("could not save it")
	}
	emit(Event{Type: "tool", Text: "Added to bring to therapy"})
	return "Added to their bring-to-therapy list. They can see, edit or tick it off under Bring to therapy on their Trying page.", nil
}

func (s *Service) updateTherapyItem(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		ID     int64                      `json:"id"`
		Status database.TherapyItemStatus `json:"status"`
		Item   string                     `json:"item"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	item := strings.TrimSpace(in.Item)
	switch in.Status {
	case database.TherapyItemStatusBrought, database.TherapyItemStatusDropped:
	case database.TherapyItemStatusOpen:
		if item == "" {
			return "", errors.New("not changed: with status open, give the new wording in item")
		}
	default:
		return "", errors.New("status must be open, brought or dropped")
	}
	open, err := s.store.TherapyItems(ctx, false)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(open, func(t database.TherapyItem) bool { return t.ID == in.ID })
	if i < 0 {
		return "", fmt.Errorf("no open bring-to-therapy item #%d", in.ID)
	}
	if item == "" {
		item = open[i].BodyMd
	}
	if _, err := s.store.UpdateTherapyItem(ctx, in.ID, item, in.Status); err != nil {
		return "", errors.New("could not save it")
	}
	switch in.Status {
	case database.TherapyItemStatusBrought:
		emit(Event{Type: "tool", Text: "Ticked off: " + oneLine(item)})
		return "Ticked off as brought to therapy.", nil
	case database.TherapyItemStatusDropped:
		emit(Event{Type: "tool", Text: "Dropped from bring to therapy: " + oneLine(open[i].BodyMd)})
		return "Dropped from their bring-to-therapy list.", nil
	}
	emit(Event{Type: "tool", Text: "Reworded in bring to therapy: " + oneLine(item)})
	return "Reworded on their bring-to-therapy list.", nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// practiceNote is a commitment's practice so far, for open_commitments: " [practiced: 2 of 3, last 2026-12-01]".
func practiceNote(cm database.Commitment, counts map[int64]database.PracticeCount) string {
	rc, ok := counts[cm.ID]
	switch {
	case !ok && cm.TargetTimes == nil:
		return ""
	case !ok:
		return fmt.Sprintf(" [practiced: 0 of %d]", *cm.TargetTimes)
	case cm.TargetTimes == nil:
		return fmt.Sprintf(" [practiced: %d, last %s]", rc.Count, rc.Last)
	default:
		return fmt.Sprintf(" [practiced: %d of %d, last %s]", rc.Count, *cm.TargetTimes, rc.Last)
	}
}
