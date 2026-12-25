package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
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

// failingNotes counts the notes it was asked for and writes none.
type failingNotes struct {
	noteModel
	notes atomic.Int32
}

func (m *failingNotes) Structured(_ context.Context, req assistant.Request, _ string, _ map[string]any) (json.RawMessage, error) {
	if req.Kind == "note" {
		m.notes.Add(1)
	}
	return nil, errors.New("model down")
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
	down := &failingNotes{}
	rDown := gin.New()
	(&Handler{Store: store, Assistant: assistant.NewService(store, lib, instr, down)}).Register(rDown)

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

	// A note that fails shows its error and isn't tried again by opening the page, only by ending the session.
	failed := session("15 min")
	do := func(method, path string) SessionDetail {
		w := httptest.NewRecorder()
		rDown.ServeHTTP(w, httptest.NewRequest(method, "/sessions/"+failed+path, nil))
		var d SessionDetail
		_ = json.Unmarshal(w.Body.Bytes(), &d)
		return d
	}
	settle := func() SessionDetail {
		for range 100 {
			if d := do(http.MethodGet, ""); !d.NotePending {
				return d
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("note still pending")
		return SessionDetail{}
	}
	do(http.MethodGet, "")
	settle()
	if d := settle(); d.NoteError == "" || down.notes.Load() != 1 {
		t.Errorf("after a failed note: error %q, %d attempts; want an error and 1", d.NoteError, down.notes.Load())
	}
	do(http.MethodPost, "/end")
	if settle(); down.notes.Load() != 2 {
		t.Errorf("%d attempts after ending by hand, want 2", down.notes.Load())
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
