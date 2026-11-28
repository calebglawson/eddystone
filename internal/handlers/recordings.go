package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"eddystone/internal/database"
	"eddystone/internal/transcribe"

	"github.com/gin-gonic/gin"
)

func (h *Handler) createRecording(c *gin.Context) {
	var in struct {
		Title      string        `json:"title"`
		OccurredOn *database.Day `json:"occurred_on"`
		OtherLabel string        `json:"other_label"`
		Consent    bool          `json:"consent"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if !in.Consent {
		badRequest(c, errNoConsent)
		return
	}
	if h.Voice.Whisper == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "recording needs local Whisper (whisper_url)"})
		return
	}
	title, other := strings.TrimSpace(in.Title), strings.TrimSpace(in.OtherLabel)
	if title == "" {
		title = "Therapy session"
	}
	if other == "" || strings.EqualFold(other, "you") {
		other = "Therapist"
	}
	doc, err := h.Store.CreateRecording(c, title, in.OccurredOn, other)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, doc)
}

// addSegment transcribes one utterance of a recording and stores its text; the audio is discarded.
func (h *Handler) addSegment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	speaker := c.PostForm("speaker")
	startMs, err := strconv.ParseInt(c.PostForm("start_ms"), 10, 32)
	if (speaker != "you" && speaker != "them") || err != nil || startMs < 0 {
		badRequest(c, "speaker (you or them) and start_ms are required")
		return
	}
	doc, err := h.Store.Document(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	if doc.Status != "recording" {
		c.JSON(http.StatusConflict, gin.H{"error": database.ErrNotRecording.Error()})
		return
	}
	text, ok := h.transcribeUpload(c, transcribe.ConversationPrompt)
	if !ok {
		return
	}
	if text != "" {
		err := h.Store.AddSegment(c, id, database.Segment{Speaker: speaker, StartMs: int32(startMs), Text: text})
		if errors.Is(err, database.ErrNotRecording) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		if err != nil {
			fail(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, Transcription{Text: text})
}

func (h *Handler) finishRecording(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	doc, err := h.Store.FinishRecording(c, id)
	switch {
	case errors.Is(err, database.ErrNoSegments):
		badRequest(c, err.Error())
		return
	case errors.Is(err, database.ErrNotRecording):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil:
		fail(c, err)
		return
	}
	if h.ImportWorker != nil {
		h.ImportWorker.Wake()
	}
	c.JSON(http.StatusOK, doc)
}
