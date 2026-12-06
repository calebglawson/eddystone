package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"eddystone/internal/cards"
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
	out, err := cards.AddRating(c, h.Store, id, in.Name, in.About, in.Intensity)
	if !cardResult(c, err) {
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
