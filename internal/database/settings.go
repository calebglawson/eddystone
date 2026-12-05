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
	// SessionCheckInMinutes: after this much active time in one session Eddy asks once about keeping going; 0 is off.
	SessionCheckInMinutes int `json:"session_check_in_minutes"`
}

// SettingsUpdate changes the fields that are set. VoiceMode can't go back to unchosen.
type SettingsUpdate struct {
	Theme                 *string `json:"theme"`
	VoiceMode             *string `json:"voice_mode"`
	ReadAloud             *bool   `json:"read_aloud"`
	Voice                 *string `json:"voice"`
	Headphones            *bool   `json:"headphones"`
	DebriefOffers         *bool   `json:"debrief_offers"`
	TimeZone              *string `json:"time_zone"`
	SessionCheckInMinutes *int    `json:"session_check_in_minutes"`
}

const settingsCols = `theme, voice_mode, read_aloud, voice, headphones, debrief_offers, time_zone, session_check_in_minutes`

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var out Settings
	err := s.db.QueryRowContext(ctx, `SELECT `+settingsCols+` FROM preference WHERE id = 1`).
		Scan(&out.Theme, &out.VoiceMode, &out.ReadAloud, &out.Voice, &out.Headphones, &out.DebriefOffers, &out.TimeZone, &out.SessionCheckInMinutes)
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
	if u.SessionCheckInMinutes != nil {
		add("session_check_in_minutes", *u.SessionCheckInMinutes)
	}
	if len(sets) == 0 {
		return s.Settings(ctx)
	}
	var out Settings
	err := s.db.QueryRowContext(ctx, `UPDATE preference SET `+strings.Join(sets, ", ")+` WHERE id = 1 RETURNING `+settingsCols, args...).
		Scan(&out.Theme, &out.VoiceMode, &out.ReadAloud, &out.Voice, &out.Headphones, &out.DebriefOffers, &out.TimeZone, &out.SessionCheckInMinutes)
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
