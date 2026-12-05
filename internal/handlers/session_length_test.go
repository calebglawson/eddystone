package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/instruments"
	"eddystone/internal/library"

	"github.com/gin-gonic/gin"
)

type noteModel struct{}

func (noteModel) Chat(context.Context, assistant.Request, func(string)) (assistant.Reply, error) {
	return assistant.Reply{}, nil
}

func (noteModel) Structured(context.Context, assistant.Request, string, map[string]any) (json.RawMessage, error) {
	return json.RawMessage(`{"title":"A long evening","summary_md":"Talked it through.","themes":[],"feelings":[],"skills_discussed":[]}`), nil
}

// A session past 90 active minutes that has sat idle for 10 ends when it's opened again;
// one with a recent message stays open.
func TestSessionExpiresWhenOverAndIdle(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	gin.SetMode(gin.TestMode)
	r := gin.New()
	lib, err := library.NewStore(ctx, nil, func(context.Context) (library.Authored, error) { return library.Authored{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	instr, err := instruments.Load("")
	if err != nil {
		t.Fatal(err)
	}
	(&Handler{Store: store, Assistant: assistant.NewService(store, lib, instr, noteModel{})}).Register(r)

	// 10 messages 10 minutes apart: 90 active minutes, the last one lastAgo ago.
	session := func(lastAgo string) string {
		sess, err := store.CreateSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
		var msgs []database.NewMessage
		for i := range 10 {
			role := []string{"user", "assistant"}[i%2]
			msgs = append(msgs, database.NewMessage{Role: role, Text: "x", Blocks: json.RawMessage(`[{"type":"text","text":"x"}]`)})
		}
		if _, err := store.AddMessages(ctx, sess.ID, msgs...); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE message m SET created_at = now() - $2::interval - (o.n * interval '10 min')
			FROM (SELECT id, 9 - (row_number() OVER (ORDER BY id) - 1) AS n FROM message WHERE session_id = $1) o
			WHERE m.id = o.id`, sess.ID, lastAgo); err != nil {
			t.Fatal(err)
		}
		return strconv.FormatInt(sess.ID, 10)
	}
	get := func(id string) SessionDetail {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/"+id, nil))
		var d SessionDetail
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &d) != nil {
			t.Fatalf("get: %d %s", w.Code, w.Body)
		}
		return d
	}
	send := func(id string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/"+id+"/messages", strings.NewReader(`{"text":"one more thing"}`)))
		return w.Code
	}

	recent := session("2 min")
	if d := get(recent); d.NotePending || d.Session.EndedAt != nil {
		t.Errorf("recent session is ending: %+v", d.Session)
	}

	idle := session("15 min")
	if code := send(idle); code != http.StatusConflict {
		t.Errorf("send to an idle, over session = %d, want 409", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for get(idle).Session.EndedAt == nil {
		if time.Now().After(deadline) {
			t.Fatal("idle session never ended")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n, err := store.Note(ctx, mustID(t, idle)); err != nil || n == nil || n.SummaryMd != "Talked it through." {
		t.Errorf("note = %+v, %v", n, err)
	}
}

func mustID(t *testing.T, s string) int64 {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
