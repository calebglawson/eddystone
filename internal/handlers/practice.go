package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"eddystone/internal/database"
)

// --- practice reps

func (h *Handler) listReps(c *gin.Context) {
	out, err := h.Store.Reps(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// addRep records one the user logged themselves, on an open commitment.
func (h *Handler) addRep(c *gin.Context) {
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
		badRequest(c, "reps go on open commitments")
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
	out, err := h.Store.AddRep(c, id, nil, day, strings.TrimSpace(in.NoteMd))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) deleteRep(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteRep(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// setTargetReps sets how many reps a commitment asks for; null clears it.
func (h *Handler) setTargetReps(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		TargetReps *int32 `json:"target_reps"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if in.TargetReps != nil && (*in.TargetReps < 1 || *in.TargetReps > 100) {
		badRequest(c, "target_reps must be 1 to 100")
		return
	}
	if err := h.Store.SetTargetReps(c, id, in.TargetReps); err != nil {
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
