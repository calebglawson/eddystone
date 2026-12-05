package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"eddystone/internal/database"
)

// --- feeling ratings in a session

func (h *Handler) listFeelingRatings(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.Store.FeelingRatings(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// addFeelingRating saves a feeling the user rated during an open session.
func (h *Handler) addFeelingRating(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Name      string `json:"name"`
		About     string `json:"about"`
		Intensity *int   `json:"intensity"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	name, about := strings.TrimSpace(in.Name), strings.TrimSpace(in.About)
	if name == "" || in.Intensity == nil || *in.Intensity < 0 || *in.Intensity > 10 {
		badRequest(c, "a feeling and an intensity from 0 to 10 are required")
		return
	}
	sess, err := h.Store.Session(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	if sess.EndedAt != nil {
		badRequest(c, "the session has ended")
		return
	}
	// Store who it's about as people spells them, as the session note does.
	if people, err := h.Store.People(c); err == nil {
		if p := database.MatchPerson(people, about); p != nil {
			about = p.Name
		}
	}
	out, err := h.Store.AddFeelingRating(c, id, name, about, *in.Intensity)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) deleteFeelingRating(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteFeelingRating(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
