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
	c.JSON(http.StatusOK, s)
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
	c.JSON(http.StatusOK, s)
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
	case u.SessionCheckInMinutes != nil && *u.SessionCheckInMinutes != 0 && (*u.SessionCheckInMinutes < 15 || *u.SessionCheckInMinutes > 240):
		return "session_check_in_minutes must be 0 (off) or 15 to 240"
	}
	return ""
}

func validZone(name string) bool {
	if name == "" || name == "Local" || len(name) > 64 {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}
