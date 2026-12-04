package assistant

import (
	"context"
	"fmt"
	"time"

	"eddystone/internal/database"
)

// TimeLimits say when time spent with Eddy is high enough to reflect back. A week is heavy when
// any limit is passed; the note needs two heavy weeks in a row, so a single intense week doesn't trigger it.
type TimeLimits struct {
	WeekHours    float64 // active hours in 7 days
	DayHours     float64 // active hours in one day
	WeekSessions int     // sessions in 7 days, a secondary signal
}

// DefaultTimeLimits are deliberately loose: many short check-ins alone don't reach them.
var DefaultTimeLimits = TimeLimits{WeekHours: 10, DayHours: 4, WeekSessions: 25}

// timeNoteEvery is the shortest gap between two time notes.
const timeNoteEvery = 14 * 24 * time.Hour

func (l TimeLimits) heavy(w database.WeekUse) bool {
	return float64(w.Minutes) > l.WeekHours*60 || float64(w.MaxDayMinutes) > l.DayHours*60 || w.Sessions >= l.WeekSessions
}

// timeNote is the time_with_eddy block for this session, or "". The first open session after two
// heavy weeks gets it (at most every timeNoteEvery) and keeps it for its remaining replies.
func (s *Service) timeNote(ctx context.Context, sess database.Session) (string, error) {
	at, noted, err := s.store.TimeNoted(ctx)
	if err != nil {
		return "", err
	}
	now := s.now()
	loc := s.store.Location(ctx)
	days, err := s.store.DailyUse(ctx, now.AddDate(0, 0, -15))
	if err != nil {
		return "", err
	}
	this, last := database.Weeks(days, database.NewDay(now.In(loc)))
	limits := cmpLimits(s.TimeLimits)
	switch {
	case noted != nil && *noted == sess.ID:
	case sess.EndedAt != nil, !limits.heavy(this) || !limits.heavy(last), at != nil && now.Sub(*at) < timeNoteEvery:
		return "", nil
	default:
		if err := s.store.SetTimeNoted(ctx, sess.ID); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf(`<time_with_eddy>
They've spent a lot of time in sessions with you lately: about %s over %d sessions in the last 7 days, and %s over %d the week before. At one calm, natural moment in this session (not at the start of something hard, never during distress or a crisis), reflect this back once, warmly and without judgment, and ask how it feels to them. Don't tell them to use the app less or suggest it's a problem.
Only if their recent sessions keep returning to something heavy, unresolved or about a relationship (the same open thread, person or Attention item across sessions), also ask whether there's someone in their life or their therapist they could take that to; the bring-to-therapy list can hold it. For everyday or lighter topics, don't steer them toward other people.
</time_with_eddy>`, hours(this.Minutes), this.Sessions, hours(last.Minutes), last.Sessions), nil
}

// cmpLimits fills unset limits with the defaults.
func cmpLimits(l TimeLimits) TimeLimits {
	if l.WeekHours <= 0 {
		l.WeekHours = DefaultTimeLimits.WeekHours
	}
	if l.DayHours <= 0 {
		l.DayHours = DefaultTimeLimits.DayHours
	}
	if l.WeekSessions <= 0 {
		l.WeekSessions = DefaultTimeLimits.WeekSessions
	}
	return l
}

// hours says minutes as "45 minutes", "an hour" or "6 hours", rounded to the half hour past one.
func hours(m int) string {
	switch {
	case m < 60:
		return fmt.Sprintf("%d minutes", m)
	case m < 90:
		return "an hour"
	}
	h := float64(m) / 60
	h = float64(int(h*2+0.5)) / 2
	if h == float64(int(h)) {
		return fmt.Sprintf("%d hours", int(h))
	}
	return fmt.Sprintf("%.1f hours", h)
}
