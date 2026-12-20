package handlers

import (
	"context"
	"testing"
	"time"

	"eddystone/internal/assistant"
)

func texts(r *run) string {
	out := ""
	r.follow(context.Background(), func(ev assistant.Event) { out += ev.Text })
	return out
}

// A client that goes away mid-reply doesn't stop it; reattaching replays it whole.
func TestRunOutlivesClient(t *testing.T) {
	var rs runs
	release := make(chan struct{})
	rs.start(1, func(ctx context.Context, emit func(assistant.Event)) {
		emit(assistant.Event{Type: "text", Text: "Hel"})
		<-release
		emit(assistant.Event{Type: "text", Text: "lo"})
	})
	client, leave := context.WithCancel(context.Background())
	got := make(chan string)
	go func() {
		s := ""
		rs.current(1).follow(client, func(ev assistant.Event) {
			s += ev.Text
			leave() // the phone locks after the first bit
		})
		got <- s
	}()
	if s := <-got; s != "Hel" {
		t.Fatalf("first client got %q", s)
	}
	close(release)
	r := rs.current(1)
	if r == nil {
		t.Fatal("run gone after client left")
	}
	if s := texts(r); s != "Hello" {
		t.Errorf("replay = %q, want Hello", s)
	}
}

func TestRunStop(t *testing.T) {
	var rs runs
	stopped := make(chan struct{})
	rs.start(2, func(ctx context.Context, emit func(assistant.Event)) {
		<-ctx.Done()
		close(stopped)
	})
	done := make(chan struct{})
	go func() { rs.stop(2); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop didn't return")
	}
	select {
	case <-stopped:
	default:
		t.Error("stop returned before the run wound down")
	}
	if rs.current(3) != nil {
		t.Error("unknown session has a run")
	}
}

// A second reply can't start while one runs, or stop couldn't reach the first.
func TestRunStartRefusedWhileLive(t *testing.T) {
	var rs runs
	release := make(chan struct{})
	first, ok := rs.start(4, func(ctx context.Context, emit func(assistant.Event)) { <-release })
	if !ok {
		t.Fatal("first start refused")
	}
	if _, ok := rs.start(4, func(context.Context, func(assistant.Event)) {}); ok {
		t.Fatal("second start allowed while the first runs")
	}
	close(release)
	texts(first) // wait for it to finish
	if _, ok := rs.start(4, func(context.Context, func(assistant.Event)) {}); !ok {
		t.Error("start refused after the first finished")
	}
}
