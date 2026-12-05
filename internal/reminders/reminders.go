// Package reminders sends a daily ntfy notification when check-ins or commitments are due,
// so follow-ups don't wait until the next time the app happens to be opened.
package reminders

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/instruments"
)

// Ntfy posts to one topic on an ntfy server.
type Ntfy struct {
	URL, Topic, Token string
	Client            *http.Client
}

// Send posts a notification; click is the link it opens, empty for none.
func (n Ntfy) Send(ctx context.Context, title, body, click string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(n.URL, "/")+"/"+n.Topic, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", title)
	req.Header.Set("Tags", "ocean")
	if click != "" {
		req.Header.Set("Click", click)
	}
	if n.Token != "" {
		req.Header.Set("Authorization", "Bearer "+n.Token)
	}
	client := n.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("ntfy: %s", res.Status)
	}
	return nil
}

// Daily builds and sends the digest.
type Daily struct {
	Store       *database.Store
	Instruments *instruments.Registry
	Ntfy        Ntfy
	// AppURL is where the app is served, for the notification's link; empty sends no link.
	AppURL string
	// At is the local time of day to send, "HH:MM".
	At string
}

// Digest is what's due now: check-in names and how many commitments are due.
type Digest struct {
	CheckIns    []string
	Commitments int
}

func (d Digest) Empty() bool { return len(d.CheckIns) == 0 && d.Commitments == 0 }

// Text is the notification body, and the page to link to.
func (d Digest) Text() (body, path string) {
	var parts []string
	if n := len(d.CheckIns); n > 0 {
		parts = append(parts, fmt.Sprintf("%d check-in%s due (%s)", n, plural(n), strings.Join(d.CheckIns, ", ")))
	}
	if d.Commitments > 0 {
		parts = append(parts, fmt.Sprintf("%d commitment%s due", d.Commitments, plural(d.Commitments)))
	}
	path = "/trying"
	if len(d.CheckIns) > 0 {
		path = "/insights/check-ins"
	}
	return strings.Join(parts, " · "), path
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// Due works out the digest as of now, with the same rules the Progress and Trying pages use.
func (r *Daily) Due(ctx context.Context, now time.Time) (Digest, error) {
	var d Digest
	history, err := r.Store.ScoreHistory(ctx)
	if err != nil {
		return d, err
	}
	choices, err := r.Store.MeasureChoices(ctx)
	if err != nil {
		return d, err
	}
	for _, def := range r.Instruments.All() {
		var last *time.Time
		if pts := history[def.Code]; len(pts) > 0 {
			last = &pts[len(pts)-1].Date
		}
		if instruments.Active(def.Code, choices) && def.Due(last, now) {
			d.CheckIns = append(d.CheckIns, def.Name)
		}
	}
	active, err := r.Store.Commitments(ctx, 0, "active")
	if err != nil {
		return d, err
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for _, c := range active {
		if c.DueOn != nil && !c.DueOn.After(today) {
			d.Commitments++
		}
	}
	return d, nil
}

// SendNow sends today's digest if anything is due, and reports whether it sent.
func (r *Daily) SendNow(ctx context.Context) (bool, error) {
	d, err := r.Due(ctx, time.Now().In(r.Store.Location(ctx)))
	if err != nil || d.Empty() {
		return false, err
	}
	body, path := d.Text()
	click := ""
	if r.AppURL != "" {
		click = strings.TrimRight(r.AppURL, "/") + path
	}
	return true, r.Ntfy.Send(ctx, "Eddystone", body, click)
}

// Run sends the digest every day at At, in the user's time zone, until ctx ends.
func (r *Daily) Run(ctx context.Context) {
	for {
		wait := time.Until(Next(time.Now().In(r.Store.Location(ctx)), r.At))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		sent, err := r.SendNow(ctx)
		if err != nil {
			slog.Error("daily reminder failed", "error", err)
		} else {
			slog.Info("daily reminder", "sent", sent)
		}
	}
}

// RunTimed sends a reminder when a commitment's due time comes, checking every minute until ctx ends.
func (r *Daily) RunTimed(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := r.SendTimed(ctx, time.Now()); err != nil {
			slog.Error("timed reminder failed", "error", err)
		}
	}
}

// SendTimed sends each commitment whose due time has come and marks it, so it goes once.
func (r *Daily) SendTimed(ctx context.Context, now time.Time) error {
	cs, err := r.Store.TimedCommitments(ctx)
	if err != nil {
		return err
	}
	click := ""
	if r.AppURL != "" {
		click = strings.TrimRight(r.AppURL, "/") + "/trying"
	}
	for _, c := range DueNow(cs, now.In(r.Store.Location(ctx))) {
		if err := r.Ntfy.Send(ctx, "Due now", c.Description, click); err != nil {
			return err
		}
		if err := r.Store.MarkDueReminded(ctx, c.ID); err != nil {
			return err
		}
	}
	return nil
}

// DueNow picks the commitments whose due moment, on now's clock, passed within the last
// hour: a time set in the past, or missed while the server was down, isn't sent late.
func DueNow(cs []database.Commitment, now time.Time) []database.Commitment {
	var out []database.Commitment
	for _, c := range cs {
		if c.DueOn == nil || c.DueTime == nil {
			continue
		}
		at := c.DueTime.At(*c.DueOn, now.Location())
		if !at.After(now) && now.Sub(at) < time.Hour && at.After(c.CreatedAt) {
			out = append(out, c)
		}
	}
	return out
}

// Next is the next time after now at the local clock time at ("HH:MM"; 09:00 if unreadable).
func Next(now time.Time, at string) time.Time {
	t, err := time.Parse("15:04", at)
	if err != nil {
		t, _ = time.Parse("15:04", "09:00")
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
