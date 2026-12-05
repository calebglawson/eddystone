package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

// --- goals

// goalTransitions is the goal lifecycle; any other status change is rejected.
var goalTransitions = map[database.GoalStatus][]database.GoalStatus{
	"proposed": {"proposed", "active", "dropped"},
	"active":   {"active", "achieved", "dropped"},
	"achieved": {"achieved", "active"},
	"dropped":  {"dropped", "active"},
}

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

type goalInput struct {
	Title      *string                  `json:"title"`
	WhyMd      *string                  `json:"why_md"`
	TargetOn   Optional[database.Day]   `json:"target_on"`
	TargetTime Optional[database.Clock] `json:"target_time"`
	Status     *database.GoalStatus     `json:"status"`
	// LinkCommitmentIDs, when accepting a suggested goal, are the offered commitments the user kept ticked.
	LinkCommitmentIDs *[]int64 `json:"link_commitment_ids"`
}

// apply copies the set fields onto g, checking the status transition from g's current status.
func (in goalInput) apply(g *database.Goal) error {
	if in.Title != nil {
		if strings.TrimSpace(*in.Title) == "" {
			return errors.New("title cannot be empty")
		}
		g.Title = strings.TrimSpace(*in.Title)
	}
	if in.WhyMd != nil {
		g.WhyMd = *in.WhyMd
	}
	in.TargetOn.apply(&g.TargetOn)
	in.TargetTime.apply(&g.TargetTime)
	if in.Status != nil {
		allowed := false
		for _, s := range goalTransitions[g.Status] {
			allowed = allowed || s == *in.Status
		}
		if !allowed {
			return fmt.Errorf("cannot change status from %s to %s", g.Status, *in.Status)
		}
		g.Status = *in.Status
	}
	return nil
}

// keptLinks is the offered commitments the user kept: all of them unless kept is given, and never one
// that wasn't offered.
func keptLinks(offered []int64, kept *[]int64) []int64 {
	if kept == nil {
		return offered
	}
	out := []int64{}
	for _, id := range *kept {
		if slices.Contains(offered, id) {
			out = append(out, id)
		}
	}
	return out
}

func (h *Handler) createGoal(c *gin.Context) {
	var in goalInput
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
	if err := in.apply(&g); err != nil {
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
	var in goalInput
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	g, err := h.Store.Goal(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	wasProposed := g.Status == database.GoalStatusProposed
	if err := in.apply(&g); err != nil {
		badRequest(c, err.Error())
		return
	}
	out, err := h.Store.UpdateGoal(c, g)
	if err != nil {
		fail(c, err)
		return
	}
	if wasProposed && out.Status == database.GoalStatusActive && len(out.LinkCommitmentIDs) > 0 {
		if _, err := h.Store.LinkGoalCommitments(c, out.ID, keptLinks(out.LinkCommitmentIDs, in.LinkCommitmentIDs)); err != nil {
			fail(c, err)
			return
		}
		out.LinkCommitmentIDs = nil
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
	var in struct {
		Status       database.SuggestionStatus `json:"status"`
		AboutText    *string                   `json:"about_text"`
		OccurredOn   Optional[database.Day]    `json:"occurred_on"`
		OccurredTime Optional[database.Clock]  `json:"occurred_time"`
		PeriodLabel  *string                   `json:"period_label"`
		Title        *string                   `json:"title"`
		BodyMd       *string                   `json:"body_md"`
		Category     *string                   `json:"category"`
		// Fields replaces an identity or person suggestion's proposed values (edited by the user).
		Fields json.RawMessage `json:"fields"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if in.Status != "accepted" && in.Status != "dismissed" {
		badRequest(c, "status must be accepted or dismissed")
		return
	}
	p, err := h.Store.Suggestion(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	p.Status = in.Status
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&p.AboutText, in.AboutText)
	set(&p.PeriodLabel, in.PeriodLabel)
	set(&p.Title, in.Title)
	set(&p.BodyMd, in.BodyMd)
	set(&p.Category, in.Category)
	in.OccurredOn.apply(&p.OccurredOn)
	in.OccurredTime.apply(&p.OccurredTime)
	if len(in.Fields) > 0 && string(in.Fields) != "null" {
		var obj map[string]any
		if json.Unmarshal(in.Fields, &obj) != nil {
			badRequest(c, "fields must be an object")
			return
		}
		p.Fields = in.Fields
	}
	if p.Status == "accepted" && p.Kind == "person" && p.PersonID == nil {
		var f database.PersonFields
		if json.Unmarshal(p.Fields, &f) != nil || strings.TrimSpace(f.Name) == "" {
			badRequest(c, "a new person needs a name")
			return
		}
	}
	if p.Status == "accepted" && p.Kind == database.SuggestionKindTerm {
		var f database.TermFields
		if json.Unmarshal(p.Fields, &f) != nil || f.Clean().Term == "" || f.Clean().SayAs == "" {
			badRequest(c, database.ErrTermIncomplete.Error())
			return
		}
	}
	if p.Status == "accepted" && p.Kind == database.SuggestionKindCommitment {
		var ch database.CommitmentChange
		if json.Unmarshal(p.Fields, &ch) != nil {
			badRequest(c, "fields must be a commitment change")
			return
		}
		if err := ch.Validate(); err != nil {
			badRequest(c, err.Error())
			return
		}
	}
	if p.Status == "accepted" && ((p.Kind == "about" && p.AboutText == "") || (p.Kind == "timeline" && p.Title == "")) {
		badRequest(c, "an accepted suggestion needs its text")
		return
	}
	out, err := h.Store.ResolveSuggestion(c, p)
	if errors.Is(err, database.ErrResolved) || errors.Is(err, database.ErrCommitmentChanged) || errors.Is(err, database.ErrGoalNotActive) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}
