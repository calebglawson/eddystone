package handlers

import (
	"errors"
	"net/http"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
)

func (h *Handler) listGlossary(c *gin.Context) {
	ts, err := h.Store.GlossaryTerms(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ts)
}

// addTerm adds a term, or replaces how it's said if it's already there.
func (h *Handler) addTerm(c *gin.Context) {
	var in database.TermFields
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	t, err := h.Store.UpsertTerm(c, in)
	if !termOK(c, err) {
		return
	}
	c.JSON(http.StatusCreated, t)
}

func (h *Handler) updateTerm(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in database.TermFields
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	t, err := h.Store.UpdateTerm(c, id, in)
	if !termOK(c, err) {
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *Handler) deleteTerm(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteTerm(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// termOK answers a failed glossary write, if it failed, and reports whether it succeeded.
func termOK(c *gin.Context, err error) bool {
	var pqErr *pq.Error
	switch {
	case err == nil:
		return true
	case errors.Is(err, database.ErrTermIncomplete):
		badRequest(c, err.Error())
	case errors.As(err, &pqErr) && pqErr.Code == "23505":
		c.JSON(http.StatusConflict, gin.H{"error": "that term is already in the glossary"})
	default:
		fail(c, err)
	}
	return false
}
