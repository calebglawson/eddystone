package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// The cited pages are long and replayed for the rest of the session, so Eddy reads a
// book at most once per message from the user.
const maxSourceReadsPerMessage = 1

func (s *Service) readSourceTool() Tool {
	return Tool{
		Name: "read_source",
		Description: "Read the book pages a library entry cites, tagged with printed page numbers. Costly: use it only when getting the book's exact meaning right matters (the entry leaves a point open, they push on a nuance, or they ask what the book actually says), after read_skill. " +
			"At most once per message from them.",
		Schema: map[string]any{
			"properties": map[string]any{
				"slug": map[string]any{"type": "string", "description": "The library entry's slug."},
			},
			"required": []string{"slug"},
		},
		Run: s.readSource,
	}
}

func (s *Service) readSource(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	sk, ok := s.lib.Get().Get(in.Slug)
	if !ok {
		return "", fmt.Errorf("no entry with slug %q in the library; find_skills searches it", in.Slug)
	}
	if err := s.takeSourceRead(ctx, sessionID); err != nil {
		return "", err
	}
	text, err := s.Sources(ctx, in.Slug)
	if err != nil {
		return "", fmt.Errorf("%w; work from the entry and say you couldn't check the book", err)
	}
	emit(Event{Type: "tool", Text: "Read the book: " + sk.Title})
	return text, nil
}

// takeSourceRead counts read_source calls since the user's last message: those stored,
// plus those already run in the current round, which isn't stored yet.
func (s *Service) takeSourceRead(ctx context.Context, sessionID int64) error {
	msgs, err := s.store.Messages(ctx, sessionID)
	if err != nil {
		return err
	}
	n := 0
	for _, m := range msgs {
		if m.Role == "user" && strings.TrimSpace(m.Text) != "" {
			n = 0
		}
		if m.Role != "assistant" {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		_ = json.Unmarshal(m.Blocks, &blocks)
		for _, b := range blocks {
			if b.Type == "tool_use" && b.Name == "read_source" {
				n++
			}
		}
	}
	s.webMu.Lock()
	defer s.webMu.Unlock()
	if n+s.srcRound[sessionID] >= maxSourceReadsPerMessage {
		return fmt.Errorf("already read the book for this message; answer with what you have")
	}
	if s.srcRound == nil {
		s.srcRound = map[int64]int{}
	}
	s.srcRound[sessionID]++
	return nil
}
