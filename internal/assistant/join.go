package assistant

import (
	"context"
	"strings"
	"sync"

	"eddystone/internal/database"
)

// maxJoinRounds bounds the extra model calls talk-overs can add to one reply.
const maxJoinRounds = 2

// joinQueue holds what the user said while a session's reply was running (see Join).
type joinQueue struct {
	mu    sync.Mutex
	open  bool     // a reply is running and will take joined words
	texts []string // said since the last round started
	// cancel cuts short the model call in flight, so it restarts with the joined words.
	cancel context.CancelFunc
}

func (s *Service) joinQueue(sessionID int64) *joinQueue {
	q, _ := s.joins.LoadOrStore(sessionID, &joinQueue{})
	return q.(*joinQueue)
}

// Join adds what the user said to the reply running in the session, instead of waiting
// for it to finish and then starting another: the reply's next model call sees it, and a
// call already streaming restarts with it. It reports false when no reply is running.
func (s *Service) Join(sessionID int64, text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	q := s.joinQueue(sessionID)
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.open {
		return false
	}
	q.texts = append(q.texts, text)
	if q.cancel != nil {
		q.cancel()
	}
	return true
}

// takeJoins stores the words joined since the last round as one user message, which the
// next request folds in after the tool results, and shows them in the stream.
func (s *Service) takeJoins(ctx context.Context, sessionID int64, q *joinQueue, emit func(Event)) error {
	q.mu.Lock()
	texts := q.texts
	q.texts = nil
	q.mu.Unlock()
	if len(texts) == 0 {
		return nil
	}
	text := strings.Join(texts, " ")
	if _, err := s.store.AddMessages(ctx, sessionID, database.NewMessage{Role: "user", Text: text, Blocks: userText(text).Blocks}); err != nil {
		return err
	}
	emit(Event{Type: "joined", Text: text})
	return nil
}
