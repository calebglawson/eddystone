package database

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Settings are the user's app settings, shown on the Settings page.
type Settings struct {
	Theme string `json:"theme"` // system | light | dark
	// VoiceMode is "type" or "talk", or null until the user picks one.
	VoiceMode     *string `json:"voice_mode"`
	ReadAloud     bool    `json:"read_aloud"`
	Voice         string  `json:"voice"` // empty: the server's default voice
	Headphones    bool    `json:"headphones"`
	DebriefOffers bool    `json:"debrief_offers"`
	TimeZone      string  `json:"time_zone"` // IANA name the user picked; empty until they do (the server's zone is used)
	WebLookups    bool    `json:"web_lookups"`
	// SupportRegion is a city or region the user typed, sent only with find_support lookups.
	SupportRegion string `json:"support_region"`
	// Morning and night reminders send the due digest at their "HH:MM" times when switched on.
	// An empty MorningReminderAt means the config's reminder_time.
	MorningReminder   bool   `json:"morning_reminder"`
	MorningReminderAt string `json:"morning_reminder_at"`
	NightReminder     bool   `json:"night_reminder"`
	NightReminderAt   string `json:"night_reminder_at"`
	// MaxActiveCommitments caps active commitments; past it, an accepted one goes to Someday.
	MaxActiveCommitments int `json:"max_active_commitments"`
	// MaxThisWeek caps active commitments due within the next seven days.
	MaxThisWeek int `json:"max_this_week_commitments"`
}

// SettingsUpdate changes the fields that are set. VoiceMode can't go back to unchosen.
type SettingsUpdate struct {
	Theme                *string `json:"theme"`
	VoiceMode            *string `json:"voice_mode"`
	ReadAloud            *bool   `json:"read_aloud"`
	Voice                *string `json:"voice"`
	Headphones           *bool   `json:"headphones"`
	DebriefOffers        *bool   `json:"debrief_offers"`
	TimeZone             *string `json:"time_zone"`
	WebLookups           *bool   `json:"web_lookups"`
	SupportRegion        *string `json:"support_region"`
	MorningReminder      *bool   `json:"morning_reminder"`
	MorningReminderAt    *string `json:"morning_reminder_at"`
	NightReminder        *bool   `json:"night_reminder"`
	NightReminderAt      *string `json:"night_reminder_at"`
	MaxActiveCommitments *int    `json:"max_active_commitments"`
	MaxThisWeek          *int    `json:"max_this_week_commitments"`
}

const settingsCols = `theme, voice_mode, read_aloud, voice, headphones, debrief_offers, time_zone, web_lookups, support_region,
	morning_reminder, morning_reminder_at, night_reminder, night_reminder_at, max_active_commitments, max_this_week_commitments`

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var out Settings
	err := s.db.QueryRowContext(ctx, `SELECT `+settingsCols+` FROM preference WHERE id = 1`).
		Scan(&out.Theme, &out.VoiceMode, &out.ReadAloud, &out.Voice, &out.Headphones, &out.DebriefOffers, &out.TimeZone, &out.WebLookups, &out.SupportRegion,
			&out.MorningReminder, &out.MorningReminderAt, &out.NightReminder, &out.NightReminderAt, &out.MaxActiveCommitments, &out.MaxThisWeek)
	return out, err
}

// UpdateSettings applies u and returns the result. Changing debrief offers here
// counts as an answer, like SetDebriefOffers.
func (s *Store) UpdateSettings(ctx context.Context, u SettingsUpdate) (Settings, error) {
	var sets []string
	var args []any
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if u.Theme != nil {
		add("theme", *u.Theme)
	}
	if u.VoiceMode != nil {
		add("voice_mode", *u.VoiceMode)
	}
	if u.ReadAloud != nil {
		add("read_aloud", *u.ReadAloud)
	}
	if u.Voice != nil {
		add("voice", *u.Voice)
	}
	if u.Headphones != nil {
		add("headphones", *u.Headphones)
	}
	if u.DebriefOffers != nil {
		add("debrief_offers", *u.DebriefOffers)
		sets = append(sets, "debrief_offers_asked_at = now()")
	}
	if u.TimeZone != nil {
		add("time_zone", *u.TimeZone)
	}
	if u.WebLookups != nil {
		add("web_lookups", *u.WebLookups)
	}
	if u.SupportRegion != nil {
		add("support_region", strings.TrimSpace(*u.SupportRegion))
	}
	if u.MorningReminder != nil {
		add("morning_reminder", *u.MorningReminder)
	}
	if u.MorningReminderAt != nil {
		add("morning_reminder_at", *u.MorningReminderAt)
	}
	if u.NightReminder != nil {
		add("night_reminder", *u.NightReminder)
	}
	if u.NightReminderAt != nil {
		add("night_reminder_at", *u.NightReminderAt)
	}
	if u.MaxActiveCommitments != nil {
		add("max_active_commitments", *u.MaxActiveCommitments)
	}
	if u.MaxThisWeek != nil {
		add("max_this_week_commitments", *u.MaxThisWeek)
	}
	if len(sets) == 0 {
		return s.Settings(ctx)
	}
	var out Settings
	err := s.db.QueryRowContext(ctx, `UPDATE preference SET `+strings.Join(sets, ", ")+` WHERE id = 1 RETURNING `+settingsCols, args...).
		Scan(&out.Theme, &out.VoiceMode, &out.ReadAloud, &out.Voice, &out.Headphones, &out.DebriefOffers, &out.TimeZone, &out.WebLookups, &out.SupportRegion,
			&out.MorningReminder, &out.MorningReminderAt, &out.NightReminder, &out.NightReminderAt, &out.MaxActiveCommitments, &out.MaxThisWeek)
	return out, err
}

// userTZ is the user's time zone in SQL, for dates and months that should follow the user, not the server.
const userTZ = `(SELECT COALESCE(NULLIF(time_zone, ''), current_setting('TimeZone')) FROM preference WHERE id = 1)`

// Location is the user's time zone, or the server's when none is saved or it no longer loads.
func (s *Store) Location(ctx context.Context) *time.Location {
	var name string
	if err := s.db.QueryRowContext(ctx, `SELECT time_zone FROM preference WHERE id = 1`).Scan(&name); err != nil || name == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.Local
	}
	return loc
}

// NoteSafetyConcern marks the session as one where a safety concern came up.
func (s *Store) NoteSafetyConcern(ctx context.Context, sessionID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE session SET safety_noted_at = now() WHERE id = $1 AND safety_noted_at IS NULL`, sessionID)
	return err
}

// SafetyConcern reports whether a safety concern came up in the session: Eddy noted
// one, or a questionnaire finished since it started had a safety item answered above
// its lowest value.
func (s *Store) SafetyConcern(ctx context.Context, sessionID int64) (bool, error) {
	var out bool
	err := s.db.QueryRowContext(ctx, `
		SELECT s.safety_noted_at IS NOT NULL OR EXISTS (
			SELECT 1 FROM instrument_response r
			WHERE r.completed_at >= s.started_at AND (r.scores->>'safety_concern')::boolean)
		FROM session s WHERE s.id = $1`, sessionID).Scan(&out)
	return out, err
}
