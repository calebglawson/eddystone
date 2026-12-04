package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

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

// --- evidence log

func (h *Handler) evidenceLog(c *gin.Context) {
	patterns, err := h.Store.OldPatterns(c)
	if err != nil {
		fail(c, err)
		return
	}
	list, err := h.Store.EvidenceList(c, nil)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, EvidenceLog{Patterns: patterns, Evidence: list})
}

type evidenceInput struct {
	BodyMd     string        `json:"body_md"`
	Pattern    string        `json:"pattern"` // a pattern's name; a new name makes a new pattern; empty for none
	OccurredOn *database.Day `json:"occurred_on"`
}

// parse checks the input and resolves its pattern, creating it if it's new.
func (h *Handler) parseEvidence(c *gin.Context) (in evidenceInput, patternID *int64, on database.Day, ok bool) {
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return in, nil, on, false
	}
	if strings.TrimSpace(in.BodyMd) == "" {
		badRequest(c, "body_md is required")
		return in, nil, on, false
	}
	on = database.NewDay(time.Now().In(h.Store.Location(c)))
	if in.OccurredOn != nil {
		if in.OccurredOn.After(on.Time) {
			badRequest(c, "occurred_on is in the future")
			return in, nil, on, false
		}
		on = *in.OccurredOn
	}
	if strings.TrimSpace(in.Pattern) != "" {
		id, _, err := h.Store.EnsureOldPattern(c, in.Pattern)
		if err != nil {
			fail(c, err)
			return in, nil, on, false
		}
		patternID = &id
	}
	return in, patternID, on, true
}

func (h *Handler) addEvidence(c *gin.Context) {
	in, patternID, on, ok := h.parseEvidence(c)
	if !ok {
		return
	}
	out, err := h.Store.AddEvidence(c, patternID, in.BodyMd, on, nil)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *Handler) updateEvidence(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	in, patternID, on, ok := h.parseEvidence(c)
	if !ok {
		return
	}
	out, err := h.Store.UpdateEvidence(c, id, patternID, in.BodyMd, on)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) deleteEvidence(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteEvidence(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) updateOldPattern(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Name          string `json:"name"`
		DescriptionMd string `json:"description_md"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		badRequest(c, "name is required")
		return
	}
	if err := h.Store.UpdateOldPattern(c, id, in.Name, in.DescriptionMd); err != nil {
		if errors.Is(err, database.ErrNameTaken) {
			badRequest(c, err.Error())
		} else {
			fail(c, err)
		}
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) deleteOldPattern(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteOldPattern(c, id); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
