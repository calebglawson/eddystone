package handlers

import (
	"net/http"
	"slices"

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
	}
	return ""
}
