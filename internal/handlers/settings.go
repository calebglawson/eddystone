package handlers

import (
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"eddystone/internal/database"
)

func (h *Handler) getSettings(c *gin.Context) {
	s, err := h.Store.Settings(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, h.withDefaults(s))
}

// withDefaults shows the morning time the reminders actually use.
func (h *Handler) withDefaults(s database.Settings) database.Settings {
	if s.MorningReminderAt == "" {
		s.MorningReminderAt = h.ReminderDefault
	}
	return s
}

func (h *Handler) patchSettings(c *gin.Context) {
	var in database.SettingsUpdate
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid settings")
		return
	}
	if msg := validSettings(in); msg != "" {
		badRequest(c, msg)
		return
	}
	s, err := h.Store.UpdateSettings(c, in)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, h.withDefaults(s))
}

// validSettings returns what's wrong with u, or "" when it can be saved.
func validSettings(u database.SettingsUpdate) string {
	switch {
	case u.Theme != nil && !slices.Contains([]string{"system", "light", "dark"}, *u.Theme):
		return "theme must be system, light or dark"
	case u.VoiceMode != nil && *u.VoiceMode != "type" && *u.VoiceMode != "talk":
		return "voice_mode must be type or talk"
	case u.Voice != nil && len(*u.Voice) > 200:
		return "voice name is too long"
	case u.TimeZone != nil && !validZone(*u.TimeZone):
		return "time_zone must be an IANA time zone name"
	case u.SupportRegion != nil && len([]rune(*u.SupportRegion)) > 80:
		return "support_region is too long; a city or region is enough"
	case u.MorningReminderAt != nil && !validClock(*u.MorningReminderAt), u.NightReminderAt != nil && !validClock(*u.NightReminderAt):
		return "reminder times must be HH:MM"
	case u.MaxActiveCommitments != nil && (*u.MaxActiveCommitments < 1 || *u.MaxActiveCommitments > 20):
		return "max_active_commitments must be 1-20"
	case u.MaxThisWeek != nil && (*u.MaxThisWeek < 1 || *u.MaxThisWeek > 10):
		return "max_this_week_commitments must be 1-10"
	}
	return ""
}

func validClock(s string) bool {
	_, err := time.Parse("15:04", s)
	return err == nil && len(s) == 5
}

func validZone(name string) bool {
	if name == "" || name == "Local" || len(name) > 64 {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}
