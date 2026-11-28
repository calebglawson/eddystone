package handlers

import (
	"net/http"
	"strings"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

func (h *Handler) putIdentity(c *gin.Context) {
	var in database.Identity
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	p, err := h.Store.UpdateIdentity(c, in)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *Handler) listPeople(c *gin.Context) {
	ps, err := h.Store.People(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ps)
}

func (h *Handler) bindPerson(c *gin.Context) (database.Person, bool) {
	var in database.Person
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return in, false
	}
	if in = in.Clean(); in.Name == "" {
		badRequest(c, "name is required")
		return in, false
	}
	return in, true
}

func (h *Handler) createPerson(c *gin.Context) {
	in, ok := h.bindPerson(c)
	if !ok {
		return
	}
	p, err := h.Store.CreatePerson(c, in)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, p)
}

func (h *Handler) updatePerson(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	in, ok := h.bindPerson(c)
	if !ok {
		return
	}
	in.ID = id
	p, err := h.Store.UpdatePerson(c, in)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *Handler) deletePerson(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeletePerson(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) findPeople(c *gin.Context) {
	out, err := h.Assistant.FindPeople(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// reshapeAbout proposes a rewrite of About me; it saves nothing.
func (h *Handler) reshapeAbout(c *gin.Context) {
	var in struct {
		Text        string `json:"text"`
		Instruction string `json:"instruction"`
		FillGaps    bool   `json:"fill_gaps"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if strings.TrimSpace(in.Instruction) == "" {
		badRequest(c, "instruction is required")
		return
	}
	out, err := h.Assistant.ReshapeAbout(c, in.Text, in.Instruction, in.FillGaps)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}
