package database

import (
	"context"
	"fmt"
	"strings"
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
}

// SettingsUpdate changes the fields that are set. VoiceMode can't go back to unchosen.
type SettingsUpdate struct {
	Theme         *string `json:"theme"`
	VoiceMode     *string `json:"voice_mode"`
	ReadAloud     *bool   `json:"read_aloud"`
	Voice         *string `json:"voice"`
	Headphones    *bool   `json:"headphones"`
	DebriefOffers *bool   `json:"debrief_offers"`
}

const settingsCols = `theme, voice_mode, read_aloud, voice, headphones, debrief_offers`

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var out Settings
	err := s.db.QueryRowContext(ctx, `SELECT `+settingsCols+` FROM preference WHERE id = 1`).
		Scan(&out.Theme, &out.VoiceMode, &out.ReadAloud, &out.Voice, &out.Headphones, &out.DebriefOffers)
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
	if len(sets) == 0 {
		return s.Settings(ctx)
	}
	var out Settings
	err := s.db.QueryRowContext(ctx, `UPDATE preference SET `+strings.Join(sets, ", ")+` WHERE id = 1 RETURNING `+settingsCols, args...).
		Scan(&out.Theme, &out.VoiceMode, &out.ReadAloud, &out.Voice, &out.Headphones, &out.DebriefOffers)
	return out, err
}
