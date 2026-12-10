package handlers

import (
	"context"
	"encoding/json"
	"fmt"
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

// The session detail keeps a card decision as a cue (no bubble) and leaves tool results out.
func TestSessionDetailMarksCues(t *testing.T) {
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
	_, err = store.AddMessages(ctx, sess.ID,
		database.NewMessage{Role: "user", Text: "hi", Blocks: json.RawMessage(`[{"type":"text","text":"hi"}]`)},
		database.NewMessage{Role: "assistant", Text: "a card", Blocks: json.RawMessage(`[{"type":"tool_use","id":"t1","name":"x","input":{}}]`)},
		database.NewMessage{Role: "user", Blocks: json.RawMessage(`[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]`)},
		database.NewMessage{Role: "user", Blocks: json.RawMessage(`[{"type":"text","text":"(accepted the card)"}]`)},
		database.NewMessage{Role: "assistant", Text: "saved", Blocks: json.RawMessage(`[{"type":"text","text":"saved"}]`)},
	)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/"+strconv.FormatInt(sess.ID, 10), nil))
	var got struct {
		Messages []database.Message `json:"messages"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err, w.Body.String())
	}
	var shape []string
	for _, m := range got.Messages {
		shape = append(shape, fmt.Sprintf("%s:%s:%v", m.Role, m.Text, m.Cue))
	}
	if want := "user:hi:false assistant:a card:false user::true assistant:saved:false"; strings.Join(shape, " ") != want {
		t.Errorf("messages = %v, want %s", shape, want)
	}
}

// A talk-over with no reply running is refused (the client then sends it as its own message), and stores nothing.
func TestJoinWithNoReply(t *testing.T) {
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
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/"+strconv.FormatInt(sess.ID, 10)+"/messages", strings.NewReader(`{"text":"one more thing","join":true}`)))
	if w.Code != http.StatusConflict {
		t.Errorf("join with no reply = %d, want 409", w.Code)
	}
	if msgs, _ := store.Messages(ctx, sess.ID); len(msgs) != 0 {
		t.Errorf("stored %d messages", len(msgs))
	}
}
