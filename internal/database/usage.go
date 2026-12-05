package database

import (
	"context"
	"time"

	"github.com/lib/pq"
)

// DayUse is one day's sessions and active minutes with Eddy, on the user's clock.
type DayUse struct {
	Day        Day `json:"day"`
	Sessions   int `json:"sessions"`
	Minutes    int `json:"minutes"`
	sessionIDs pq.Int64Array
}

// activeGap caps the time between two messages that counts as active, so a session left open
// (or resumed the next day) doesn't count the hours in between.
// A session's first message has no gap and adds nothing (LEAST would count a NULL gap as the full cap).
const activeGap = 10 * time.Minute

// DailyUse is each day since `since` that has messages: how many sessions, and active minutes
// (the gaps between a session's messages, each capped at activeGap), by the day of the later message.
func (s *Store) DailyUse(ctx context.Context, since time.Time) ([]DayUse, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH m AS (
			SELECT session_id, created_at,
			       created_at - lag(created_at) OVER (PARTITION BY session_id ORDER BY created_at, id) AS gap
			FROM message WHERE created_at >= $1::timestamptz - $2::interval
		)
		SELECT (created_at AT TIME ZONE `+userTZ+`)::date AS day, array_agg(DISTINCT session_id),
		       COALESCE(extract(epoch FROM sum(CASE WHEN gap > $2::interval THEN $2::interval ELSE gap END)), 0)::int / 60
		FROM m WHERE created_at >= $1 GROUP BY 1 ORDER BY 1`, since, activeGap.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []DayUse{}
	for rows.Next() {
		var d DayUse
		if err := rows.Scan(&d.Day, &d.sessionIDs, &d.Minutes); err != nil {
			return nil, err
		}
		d.Sessions = len(d.sessionIDs)
		out = append(out, d)
	}
	return out, rows.Err()
}

// SessionActiveMinutes is one session's active time: the gaps between its messages, each capped at activeGap.
func (s *Store) SessionActiveMinutes(ctx context.Context, sessionID int64) (int, error) {
	var m int
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(extract(epoch FROM sum(CASE WHEN gap > $2::interval THEN $2::interval ELSE gap END)), 0)::int / 60 FROM (
			SELECT created_at - lag(created_at) OVER (ORDER BY created_at, id) AS gap FROM message WHERE session_id = $1
		) m`, sessionID, activeGap.String()).Scan(&m)
	return m, err
}

// LastMessageAt is when the session's latest message was written, or nil if it has none.
func (s *Store) LastMessageAt(ctx context.Context, sessionID int64) (*time.Time, error) {
	var at *time.Time
	err := s.db.QueryRowContext(ctx, `SELECT max(created_at) FROM message WHERE session_id = $1`, sessionID).Scan(&at)
	return at, err
}

// TimeNoted is when and in which session Eddy was last asked to reflect back time spent; zero values if never.
func (s *Store) TimeNoted(ctx context.Context) (at *time.Time, session *int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT time_noted_at, time_noted_session FROM preference WHERE id = 1`).Scan(&at, &session)
	return at, session, err
}

func (s *Store) SetTimeNoted(ctx context.Context, sessionID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE preference SET time_noted_at = now(), time_noted_session = $1 WHERE id = 1`, sessionID)
	return err
}

// WeekUse is one 7-day stretch of time with Eddy.
type WeekUse struct {
	Sessions      int `json:"sessions"` // distinct sessions with messages in the week
	Minutes       int `json:"minutes"`
	MaxDayMinutes int `json:"max_day_minutes"`
}

// Weeks splits daily use into the 7 days ending today and the 7 before.
func Weeks(days []DayUse, today Day) (this, last WeekUse) {
	seen := [2]map[int64]bool{{}, {}}
	for _, d := range days {
		age := int(today.Sub(d.Day.Time).Hours()/24 + 0.5)
		i := 0
		switch {
		case age < 0 || age > 13:
			continue
		case age > 6:
			i = 1
		}
		w := []*WeekUse{&this, &last}[i]
		for _, id := range d.sessionIDs {
			if !seen[i][id] {
				seen[i][id] = true
				w.Sessions++
			}
		}
		w.Minutes += d.Minutes
		w.MaxDayMinutes = max(w.MaxDayMinutes, d.Minutes)
	}
	return this, last
}
