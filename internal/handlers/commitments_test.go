package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eddystone/internal/database"
	"eddystone/internal/library"

	"github.com/gin-gonic/gin"
)

func TestCreateCommitment(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	seed, err := library.Validate("---\nslug: stop\ntitle: STOP\nframework: DBT\ntags: [x]\nwhen_to_use: Urges.\nsources:\n  - { author: M, title: T }\n---\n## Steps\nStop.\n")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.NewStore(ctx, []library.Skill{seed}, func(context.Context) (library.Authored, error) { return library.Authored{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store, Library: lib}).Register(r)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/commitments", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	for _, bad := range []string{`{"description":"  "}`, `{"description":"x","skill_slug":"nope"}`, `{"description":"x","goal_id":999999999}`} {
		if w := post(bad); w.Code != http.StatusBadRequest {
			t.Errorf("%s: code %d, want 400", bad, w.Code)
		}
	}

	w := post(`{"description":"Take a walk after lunch","skill_slug":"stop","due_on":"2030-01-02","goal_id":null}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("code %d: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"due_on":"2030-01-02"`) {
		t.Errorf("due_on should be a bare day: %s", w.Body)
	}
	var c database.Commitment
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	if c.Status != "active" || c.SessionID != nil || c.GoalID != nil || c.DueOn == nil {
		t.Fatalf("created %+v", c)
	}

	// PATCH: an absent key keeps the field, null clears it.
	patch := func(body string) database.Commitment {
		t.Helper()
		req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/commitments/%d", c.ID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("patch %s: code %d: %s", body, w.Code, w.Body)
		}
		var out database.Commitment
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if got := patch(`{"description":"Walk after lunch"}`); got.DueOn == nil || got.DueOn.String() != "2030-01-02" {
		t.Errorf("absent due_on changed: %+v", got.DueOn)
	}
	if got := patch(`{"due_on":null}`); got.DueOn != nil {
		t.Errorf("null due_on kept %v", got.DueOn)
	}

	// A commitment from no session still reaches the reflection partner's open list.
	open, err := store.OpenCommitments(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range open {
		found = found || o.ID == c.ID
	}
	if !found {
		t.Error("user-added commitment missing from OpenCommitments")
	}
}
