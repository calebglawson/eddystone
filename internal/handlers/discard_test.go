package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"eddystone/internal/assistant"
	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

func TestDiscardReplyAPI(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store, Assistant: assistant.NewService(store, nil, nil, nil)}).Register(r)
	post := func(body string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/"+strconv.FormatInt(sess.ID, 10)+"/discard-reply", strings.NewReader(body)))
		return w.Code
	}
	if code := post(`{"text":""}`); code != http.StatusBadRequest {
		t.Errorf("empty text = %d", code)
	}
	if code := post(`{"text":"hi"}`); code != http.StatusOK {
		t.Errorf("discard = %d", code)
	}
	if err := store.EndSession(ctx, sess.ID, "t", database.Note{Themes: []string{}, SkillsDiscussed: []string{}, Feelings: []byte("[]")}); err != nil {
		t.Fatal(err)
	}
	if code := post(`{"text":"hi"}`); code != http.StatusConflict {
		t.Errorf("discard after end = %d, want 409", code)
	}
}
