package handlers

import (
	"context"
	"sync"
	"time"

	"eddystone/internal/assistant"
)

// A reply outlives the request that asked for it: a phone locking its screen or
// changing networks drops the connection, and the reply should still finish and be
// stored. Each session's latest run keeps its events so a client can reattach
// (GET /sessions/:id/stream) and replay them. Stopping a reply is explicit: stop or discard-reply.

const (
	// runTimeout bounds one reply, tools included.
	runTimeout = 10 * time.Minute
	// runReplayFor is how long a finished run can still be replayed.
	runReplayFor = 2 * time.Minute
	// runWait is how long a new run waits for the session's last one to wind down.
	runWait = 3 * time.Second
)

type run struct {
	cancel context.CancelFunc

	mu      sync.Mutex
	events  []assistant.Event
	done    bool
	ended   time.Time
	changed chan struct{} // closed and replaced on every change
}

func (r *run) emit(ev assistant.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *run) finish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	r.ended = time.Now()
	close(r.changed)
	r.changed = make(chan struct{})
}

// follow sends every event from the start, then new ones as they come, until the run
// is done or ctx (the client) goes away.
func (r *run) follow(ctx context.Context, send func(assistant.Event)) {
	for i := 0; ; {
		r.mu.Lock()
		evs, done, changed := r.events[i:], r.done, r.changed
		r.mu.Unlock()
		for _, ev := range evs {
			send(ev)
		}
		i += len(evs)
		if done {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// runs holds each session's latest run. The zero value is ready to use.
type runs struct {
	mu sync.Mutex
	m  map[int64]*run
}

// start runs fn on its own context and makes it the session's current run. It refuses
// (false) while the session's last run is still going, so stop always reaches the live one.
func (rs *runs) start(id int64, fn func(context.Context, func(assistant.Event))) (*run, bool) {
	rs.mu.Lock()
	if rs.m == nil {
		rs.m = map[int64]*run{}
	}
	for k, old := range rs.m {
		old.mu.Lock()
		live, stale := !old.done, old.done && time.Since(old.ended) > runReplayFor
		old.mu.Unlock()
		if k == id && live {
			rs.mu.Unlock()
			return nil, false
		}
		if stale {
			delete(rs.m, k) // past replay; drop its events
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	r := &run{cancel: cancel, changed: make(chan struct{})}
	rs.m[id] = r
	rs.mu.Unlock()
	go func() {
		defer cancel()
		defer r.finish()
		fn(ctx, r.emit)
	}()
	return r, true
}

// busy reports whether the session's run is still going after waiting up to wait for it
// to finish (a reply that just ended still has its last events to send).
func (rs *runs) busy(id int64, wait time.Duration) bool {
	rs.mu.Lock()
	r := rs.m[id]
	rs.mu.Unlock()
	if r == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	r.follow(ctx, func(assistant.Event) {})
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.done
}

// current is the session's run if it is still going or finished moments ago.
func (rs *runs) current(id int64) *run {
	rs.mu.Lock()
	r := rs.m[id]
	rs.mu.Unlock()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done && time.Since(r.ended) > runReplayFor {
		return nil
	}
	return r
}

// stop cancels the session's run, if any, and waits for it to wind down so its
// session lock is free for whatever comes next.
func (rs *runs) stop(id int64) {
	rs.mu.Lock()
	r := rs.m[id]
	rs.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	r.follow(context.Background(), func(assistant.Event) {})
}

// noteJobs tracks session notes being written in the background. The zero value is ready to use.
type noteJobs struct {
	mu      sync.Mutex
	pending map[int64]bool
	failed  map[int64]string
}

func (n *noteJobs) begin(id int64) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pending == nil {
		n.pending, n.failed = map[int64]bool{}, map[int64]string{}
	}
	if n.pending[id] {
		return false
	}
	n.pending[id] = true
	delete(n.failed, id)
	return true
}

func (n *noteJobs) finish(id int64, errMsg string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.pending, id)
	if errMsg != "" {
		n.failed[id] = errMsg
	}
}

func (n *noteJobs) status(id int64) (pending bool, errMsg string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.pending[id], n.failed[id]
}
