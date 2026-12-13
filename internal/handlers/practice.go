package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"eddystone/internal/database"
)

// --- times practiced

func (h *Handler) listPractices(c *gin.Context) {
	out, err := h.Store.Practices(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// addPractice records one the user logged themselves, on an open commitment.
func (h *Handler) addPractice(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		DoneOn *database.Day `json:"done_on"`
		NoteMd string        `json:"note_md"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	cm, err := h.Store.Commitment(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	if cm.Status != database.CommitmentStatusActive {
		badRequest(c, "practice is logged on open commitments")
		return
	}
	today := database.NewDay(time.Now().In(h.Store.Location(c)))
	day := today
	if in.DoneOn != nil {
		if in.DoneOn.After(today.Time) {
			badRequest(c, "done_on is in the future")
			return
		}
		day = *in.DoneOn
	}
	out, err := h.Store.AddPractice(c, id, nil, day, strings.TrimSpace(in.NoteMd))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) deletePractice(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeletePractice(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// setTargetTimes sets how many times a commitment asks for; null clears it.
func (h *Handler) setTargetTimes(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		TargetTimes *int32 `json:"target_times"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if in.TargetTimes != nil && (*in.TargetTimes < 1 || *in.TargetTimes > 100) {
		badRequest(c, "target_times must be 1 to 100")
		return
	}
	if err := h.Store.SetTargetTimes(c, id, in.TargetTimes); err != nil {
		fail(c, err)
		return
	}
	out, err := h.Store.Commitment(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// --- bring to therapy

// listTherapyItems lists the open items; ?all=1 adds the ones brought or dropped.
func (h *Handler) listTherapyItems(c *gin.Context) {
	out, err := h.Store.TherapyItems(c, c.Query("all") != "")
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) addTherapyItem(c *gin.Context) {
	var in struct {
		BodyMd string `json:"body_md"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	body := strings.TrimSpace(in.BodyMd)
	if body == "" {
		badRequest(c, "body_md is required")
		return
	}
	out, err := h.Store.AddTherapyItem(c, body, nil)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) updateTherapyItem(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		BodyMd string                     `json:"body_md"`
		Status database.TherapyItemStatus `json:"status"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	body := strings.TrimSpace(in.BodyMd)
	if body == "" {
		badRequest(c, "body_md is required")
		return
	}
	out, err := h.Store.UpdateTherapyItem(c, id, body, in.Status)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			fail(c, err)
		} else {
			badRequest(c, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) deleteTherapyItem(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteTherapyItem(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// timeUse is time spent in sessions this week and last, for Insights.
func (h *Handler) timeUse(c *gin.Context) {
	loc := h.Store.Location(c)
	now := time.Now().In(loc)
	days, err := h.Store.DailyUse(c, now.AddDate(0, 0, -15))
	if err != nil {
		fail(c, err)
		return
	}
	var out TimeUse
	out.ThisWeek, out.LastWeek = database.Weeks(days, database.NewDay(now))
	c.JSON(http.StatusOK, out)
}
