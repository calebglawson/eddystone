package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// NoticeVersion names the current "not medical care" notice. Bump it when the
// notice changes in a way the user should accept again.
const NoticeVersion = "2026-11-28"

func (h *Handler) getApp(c *gin.Context) {
	ack, err := h.Store.Acknowledgment(c)
	if err != nil {
		fail(c, err)
		return
	}
	acknowledged := ack != nil && ack.Version == NoticeVersion
	c.JSON(http.StatusOK, gin.H{
		"notice_version":   NoticeVersion,
		"acknowledged":     acknowledged,
		"crisis_resources": h.Crisis,
		"safety_prompt":    h.SafetyPrompt,
	})
}

func (h *Handler) acknowledge(c *gin.Context) {
	var in struct {
		Version string `json:"version"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Version != NoticeVersion {
		badRequest(c, "accept the current notice (version "+NoticeVersion+")")
		return
	}
	a, err := h.Store.Acknowledge(c, in.Version)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}
