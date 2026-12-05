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

// react refuses unknown kinds and ended sessions before any reply starts.
func TestReactValidation(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store, Assistant: assistant.NewService(store, nil, nil, nil)}).Register(r)
	sess, err := store.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
	post := func(body string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/"+strconv.FormatInt(sess.ID, 10)+"/react", strings.NewReader(body)))
		return w.Code
	}
	if code := post(`{"events":[{"kind":"horoscope","id":1}]}`); code != http.StatusBadRequest {
		t.Errorf("unknown kind = %d", code)
	}
	if code := post(`{"events":[]}`); code != http.StatusBadRequest {
		t.Errorf("no events = %d", code)
	}
	if err := store.EndSession(ctx, sess.ID, "t", database.Note{Themes: []string{}, SkillsDiscussed: []string{}}); err != nil {
		t.Fatal(err)
	}
	if code := post(`{"events":[{"kind":"rating","id":1}]}`); code != http.StatusConflict {
		t.Errorf("ended session = %d", code)
	}
}
