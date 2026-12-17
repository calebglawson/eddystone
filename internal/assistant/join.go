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
	// retract: some of those words came before a word of the reply was heard, so the
	// reply's text so far is taken back and Eddy answers after them (see takeJoins).
	retract bool
	// from is the newest message id when the reply started; its turns come after it.
	from int64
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
// retract says none of the reply has been heard yet (it wasn't read aloud before the
// user spoke again): its text so far goes, so their words come first.
func (s *Service) Join(sessionID int64, text string, retract bool) bool {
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
	q.retract = q.retract || retract
	if q.cancel != nil {
		q.cancel()
	}
	return true
}

// takeJoins stores the words joined since the last round as one user message, which the
// next request folds in after the tool results, and shows them in the stream. When the
// words asked to retract, the reply's text so far (said) is taken back first: removed
// from its stored turns, which keep their tool calls, and rewound in the stream.
// retracted reports that, so the reply's next text starts afresh.
func (s *Service) takeJoins(ctx context.Context, sessionID int64, q *joinQueue, said *string, emit func(Event)) (retracted bool, err error) {
	q.mu.Lock()
	texts, retract, from := q.texts, q.retract, q.from
	q.texts, q.retract = nil, false
	q.mu.Unlock()
	if len(texts) == 0 {
		return false, nil
	}
	if retract {
		if err := s.store.RetractReplyText(ctx, sessionID, from); err != nil {
			return false, err
		}
		if *said != "" {
			emit(Event{Type: "rewind", Text: *said})
			*said = ""
		}
	}
	text := strings.Join(texts, " ")
	if _, err := s.store.AddMessages(ctx, sessionID, database.NewMessage{Role: "user", Text: text, Blocks: userText(text).Blocks}); err != nil {
		return false, err
	}
	emit(Event{Type: "joined", Text: text})
	return retract, nil
}
