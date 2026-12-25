// Package reminders sends a daily ntfy notification when check-ins or commitments are due,
// so follow-ups don't wait until the next time the app happens to be opened.
package reminders

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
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

// Digest is what's due now: check-in names, the due commitments' descriptions, and the
// Later ones whose look-again date has come.
type Digest struct {
	CheckIns    []string
	Commitments []DueCommitment
	Review      []string
}

// DueCommitment is a due commitment and the title of the active goal it serves, if any.
type DueCommitment struct {
	Description, Goal string
}

func (d Digest) Empty() bool {
	return len(d.CheckIns) == 0 && len(d.Commitments) == 0 && len(d.Review) == 0
}

// maxListed is how many commitments the notification names; the rest are counted.
const maxListed = 4

// maxItemRunes keeps each listed commitment to one line on a phone.
const maxItemRunes = 60

// Text is the notification body, and the page to link to.
func (d Digest) Text() (body, path string) {
	var parts []string
	if n := len(d.CheckIns); n > 0 {
		parts = append(parts, fmt.Sprintf("%d check-in%s due (%s)", n, plural(n), strings.Join(d.CheckIns, ", ")))
	}
	body = strings.Join(parts, " · ")
	if n := len(d.Commitments); n > 0 {
		body += "\n" + listedByGoal(fmt.Sprintf("%d commitment%s due:", n, plural(n)), d.Commitments)
	}
	if len(d.Review) > 0 {
		body += "\n" + listed("From Later, to look at again:", d.Review)
	}
	body = strings.TrimPrefix(body, "\n")
	path = "/trying"
	if len(d.CheckIns) > 0 {
		path = "/insights/check-ins"
	}
	return body, path
}

// listed is a heading and up to maxListed items, one per line, then a count of the rest.
func listed(heading string, items []string) string {
	lines := []string{heading}
	for i, c := range items {
		if i == maxListed && len(items) > maxListed+1 {
			lines = append(lines, fmt.Sprintf("+%d more", len(items)-maxListed))
			break
		}
		lines = append(lines, "• "+clip(c))
	}
	return strings.Join(lines, "\n")
}

// listedByGoal is listed with the commitments grouped under "Toward <goal>:", so the
// reminder says why; ones without a goal come first, with no heading.
func listedByGoal(heading string, items []DueCommitment) string {
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(a, b DueCommitment) int { return strings.Compare(a.Goal, b.Goal) })
	lines, goal := []string{heading}, ""
	for i, c := range items {
		if i == maxListed && len(items) > maxListed+1 {
			lines = append(lines, fmt.Sprintf("+%d more", len(items)-maxListed))
			break
		}
		if c.Goal != goal {
			goal = c.Goal
			lines = append(lines, "Toward "+clip(goal)+":")
		}
		lines = append(lines, "• "+clip(c.Description))
	}
	return strings.Join(lines, "\n")
}

// TimedText is a timed reminder's body: the commitment, then the goal it serves.
func TimedText(c database.Commitment, goals map[int64]string) string {
	if c.GoalID != nil && goals[*c.GoalID] != "" {
		return c.Description + "\nToward: " + goals[*c.GoalID]
	}
	return c.Description
}

// activeGoals maps each active goal's id to its title.
func (r *Daily) activeGoals(ctx context.Context) (map[int64]string, error) {
	gs, err := r.Store.Goals(ctx, 0, "active")
	out := make(map[int64]string, len(gs))
	for _, g := range gs {
		out[g.ID] = g.Title
	}
	return out, err
}

// clip puts a description on one line and cuts it at a word near maxItemRunes.
func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxItemRunes {
		return s
	}
	cut := string(r[:maxItemRunes])
	if i := strings.LastIndex(cut, " "); i > maxItemRunes/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;.") + "…"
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
	goals, err := r.activeGoals(ctx)
	if err != nil {
		return d, err
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for _, c := range active {
		if c.DueOn != nil && !c.DueOn.After(today) {
			dc := DueCommitment{Description: c.Description}
			if c.GoalID != nil {
				dc.Goal = goals[*c.GoalID]
			}
			d.Commitments = append(d.Commitments, dc)
		}
	}
	review, err := r.Store.LaterToReview(ctx)
	if err != nil {
		return d, err
	}
	for _, c := range review {
		d.Review = append(d.Review, c.Description)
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

// Run checks every minute until ctx ends: it sends the digest at the morning and night
// times from Settings, read each time so a change needs no restart, and each commitment's
// reminder when its due time comes.
func (r *Daily) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	sent := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := r.SendTimed(ctx, time.Now()); err != nil {
			slog.Error("timed reminder failed", "error", err)
		}
		if err := r.sendDue(ctx, time.Now(), sent); err != nil {
			slog.Error("daily reminder failed", "error", err)
		}
	}
}

// sendDue sends the digest for each slot due now and adds it to sent. One that fails stays
// out, so the next minute tries again while the slot's window lasts.
func (r *Daily) sendDue(ctx context.Context, now time.Time, sent map[string]bool) error {
	s, err := r.Store.Settings(ctx)
	if err != nil {
		return err
	}
	for _, key := range SlotsDue(s, r.At, now.In(r.Store.Location(ctx)), sent) {
		ok, err := r.SendNow(ctx)
		if err != nil {
			return err
		}
		sent[key] = true
		slog.Info("daily reminder", "slot", key, "sent", ok)
	}
	return nil
}

// slotWindow is how late a reminder may still go out, for a tick that lands just past its minute.
const slotWindow = 5 * time.Minute

// SlotsDue names the switched-on reminder slots ("morning 2026-12-06") whose time today
// passed within slotWindow and that aren't in sent. defaultAt stands in for an empty
// morning time; an unreadable time sends nothing.
func SlotsDue(s database.Settings, defaultAt string, now time.Time, sent map[string]bool) []string {
	morning := s.MorningReminderAt
	if morning == "" {
		morning = defaultAt
	}
	var due []string
	for _, slot := range []struct {
		name, at string
		on       bool
	}{{"morning", morning, s.MorningReminder}, {"night", s.NightReminderAt, s.NightReminder}} {
		t, err := time.Parse("15:04", slot.at)
		if !slot.on || err != nil {
			continue
		}
		at := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
		key := slot.name + " " + now.Format("2006-01-02")
		if !now.Before(at) && now.Sub(at) < slotWindow && !sent[key] {
			due = append(due, key)
		}
	}
	return due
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
	due := DueNow(cs, now.In(r.Store.Location(ctx)))
	if len(due) == 0 {
		return nil
	}
	goals, err := r.activeGoals(ctx)
	if err != nil {
		return err
	}
	for _, c := range due {
		if err := r.Ntfy.Send(ctx, "Due now", TimedText(c, goals), click); err != nil {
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
