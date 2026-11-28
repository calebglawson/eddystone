// Package worker runs queued jobs one at a time in a single goroutine. Jobs
// live in the database, so pending ones resume after a restart.
package worker

import (
	"context"
	"log/slog"
)

type Worker struct {
	name    string
	pending func(ctx context.Context) ([]int64, error)
	process func(ctx context.Context, id int64) error
	wake    chan struct{}
}

// New takes the query for pending job ids and the function that runs one job.
// process records its own failures; a returned error is only logged.
func New(name string, pending func(context.Context) ([]int64, error), process func(context.Context, int64) error) *Worker {
	return &Worker{name: name, pending: pending, process: process, wake: make(chan struct{}, 1)}
}

// Wake asks the worker to check for pending jobs; it never blocks.
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Worker) Run(ctx context.Context) {
	for {
		w.Drain(ctx)
		select {
		case <-w.wake:
		case <-ctx.Done():
			return
		}
	}
}

// Drain processes every pending job once.
func (w *Worker) Drain(ctx context.Context) {
	ids, err := w.pending(ctx)
	if err != nil {
		slog.Error("worker: list pending", "worker", w.name, "error", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := w.process(ctx, id); err != nil {
			slog.Error("worker: job failed", "worker", w.name, "id", id, "error", err)
		}
	}
}
