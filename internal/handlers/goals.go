package handlers

import (
	"net/http"
	"strings"

	"eddystone/internal/cards"
	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

// --- goals

func (h *Handler) listGoals(c *gin.Context) {
	var statuses []string
	if s := c.Query("status"); s != "" {
		statuses = strings.Split(s, ",")
	}
	gs, err := h.Store.Goals(c, 0, statuses...)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gs)
}

func (h *Handler) createGoal(c *gin.Context) {
	var in cards.GoalPatch
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	in.Status = nil // goals the user adds start active
	g := database.Goal{Status: "active"}
	if in.Title == nil {
		badRequest(c, "title is required")
		return
	}
	if err := in.Apply(&g); err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := h.Store.CreateGoal(c, g)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) patchGoal(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in cards.GoalPatch
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := cards.PatchGoal(c, h.Store, id, in)
	if !cardResult(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// --- profile suggestions

func (h *Handler) listSuggestions(c *gin.Context) {
	f := database.SuggestionFilter{Status: c.Query("status")}
	ps, err := h.Store.Suggestions(c, f)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ps)
}

// patchSuggestion accepts (optionally with edits) or dismisses a proposed suggestion.
func (h *Handler) patchSuggestion(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in cards.SuggestionDecision
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := cards.ResolveSuggestion(c, h.Store, id, in)
	if !cardResult(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}
