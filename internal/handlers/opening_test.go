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
	"sync/atomic"
	"testing"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
	"eddystone/internal/instruments"
	"eddystone/internal/library"

	"github.com/gin-gonic/gin"
)

// greetModel answers every chat with the same line and counts the calls.
type greetModel struct {
	noteModel
	calls atomic.Int32
}

func (m *greetModel) Chat(_ context.Context, _ assistant.Request, emit func(string)) (assistant.Reply, error) {
	m.calls.Add(1)
	emit("Hi, what would you like to bring today?")
	return assistant.Reply{Text: "Hi, what would you like to bring today?"}, nil
}

// Home's greeting lives in a waiting session: reused while fresh, replaced after an hour,
// never listed, and never made while a session is in progress.
func TestOpeningSession(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// Open sessions other tests left behind would count as in progress.
	if _, err := db.ExecContext(ctx, `DELETE FROM session WHERE ended_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `DELETE FROM session WHERE ended_at IS NULL`) })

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
	model := &greetModel{}
	(&Handler{Store: store, Assistant: assistant.NewService(store, lib, instr, model)}).Register(r)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	opening := func() (int, int64) {
		w := do(http.MethodPost, "/sessions/opening", "")
		var s database.Session
		_ = json.Unmarshal(w.Body.Bytes(), &s)
		return w.Code, s.ID
	}
	backdate := func(id int64) {
		if _, err := db.ExecContext(ctx, `UPDATE session SET started_at = now() - interval '61 min' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	path := func(id int64) string { return "/sessions/" + strconv.FormatInt(id, 10) }

	code, a := opening()
	if code != http.StatusCreated {
		t.Fatalf("first opening = %d", code)
	}
	if code, again := opening(); code != http.StatusOK || again != a {
		t.Fatalf("second opening = %d %d, want 200 %d", code, again, a)
	}

	backdate(a)
	code, b := opening()
	if code != http.StatusCreated || b == a {
		t.Fatalf("opening after an hour = %d %d, want a new session", code, b)
	}
	if _, err := store.Session(ctx, a); err == nil {
		t.Error("the stale waiting session is still there")
	}

	do(http.MethodPost, path(b)+"/greet", "")
	if msgs, _ := store.Messages(ctx, b); len(msgs) != 1 || msgs[0].Role != "assistant" {
		t.Fatalf("after greet: %+v", msgs)
	}
	var list []database.SessionListItem
	_ = json.Unmarshal(do(http.MethodGet, "/sessions", "").Body.Bytes(), &list)
	for _, s := range list {
		if s.ID == b {
			t.Error("a waiting session is listed")
		}
	}

	// Answering a greeting over an hour old drops it: the person speaks first.
	backdate(b)
	do(http.MethodPost, path(b)+"/messages", `{"text":"Work has been a lot this week."}`)
	if msgs, _ := store.Messages(ctx, b); len(msgs) == 0 || msgs[0].Role != "user" {
		t.Fatalf("stale greeting kept: %+v", msgs)
	}

	// b is in progress now: no greeting anywhere.
	if code, _ := opening(); code != http.StatusNoContent {
		t.Errorf("opening while in progress = %d, want 204", code)
	}
	var c database.Session
	_ = json.Unmarshal(do(http.MethodPost, "/sessions", "").Body.Bytes(), &c)
	before := model.calls.Load()
	do(http.MethodPost, path(c.ID)+"/greet", "")
	if model.calls.Load() != before {
		t.Error("greeted while another session is in progress")
	}
}
