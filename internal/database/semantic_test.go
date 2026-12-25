package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"eddystone/internal/embed"
)

// fakeEmbedder points texts sharing a topic word the same way; "unembeddable" is refused.
type fakeEmbedder struct{ err error }

func (f fakeEmbedder) vec(t string) []float32 {
	for i, topic := range [][]string{{"overlooked", "nobody noticed"}, {"kettle"}} {
		if slices.ContainsFunc(topic, func(w string) bool { return strings.Contains(t, w) }) {
			v := make([]float32, 3)
			v[i] = 1
			return v
		}
	}
	return []float32{0, 0, 1}
}

func (f fakeEmbedder) Query(_ context.Context, t string) ([]float32, error) { return f.vec(t), f.err }

func (f fakeEmbedder) Documents(_ context.Context, ts []string) ([][]float32, error) {
	var out [][]float32
	for _, t := range ts {
		if strings.Contains(t, "unembeddable") {
			return nil, embed.ErrRejected
		}
		out = append(out, f.vec(t))
	}
	return out, f.err
}

func count(t *testing.T, db *sql.DB, where string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM passage_embedding WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func say(t *testing.T, store *Store, session int64, role, text string) int64 {
	t.Helper()
	if _, err := store.AddMessages(context.Background(), session, NewMessage{Role: role, Text: text, Blocks: json.RawMessage(`[{"type":"text","text":"x"},{"type":"thinking","thinking":"y"}]`)}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := store.db.QueryRow(`SELECT max(id) FROM message WHERE session_id = $1`, session).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSearchByMeaning(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	a, _ := store.CreateSession(ctx)
	b, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id IN ($1, $2)", a.ID, b.ID) })
	store.Embedder = fakeEmbedder{}
	say(t, store, a.ID, "user", "Honestly nobody noticed I was at Wrenfield's party.")
	say(t, store, a.ID, "user", "This one is unembeddable for the server.")
	say(t, store, b.ID, "user", "I bought a new kettle from Wrenfield yesterday.")
	if _, err := store.IndexEmbeddings(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `message_id IN (SELECT id FROM message WHERE session_id IN ($1, $2))`, a.ID, b.ID); n != 2 {
		t.Errorf("%d vectors, want 2: a refused passage must not block the others", n)
	}

	all := SearchSources{Sessions: true}
	search := func(q string, src SearchSources, exclude int64) ([]int64, bool) {
		t.Helper()
		hits, partial, err := store.SearchHistory(ctx, q, src, exclude, 6)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, h := range hits {
			ids = append(ids, h.RefID)
		}
		return ids, partial
	}
	if ids, partial := search("overlooked", all, 0); !slices.Contains(ids, a.ID) || !partial {
		t.Errorf("meaning only: %v, partial %v", ids, partial)
	}
	// Both hold the word; meaning breaks the tie.
	if ids, partial := search("overlooked Wrenfield", all, 0); len(ids) < 2 || ids[0] != a.ID || !slices.Contains(ids, b.ID) || !partial {
		t.Errorf("words and meaning: %v, partial %v", ids, partial)
	}
	if ids, _ := search("overlooked", all, a.ID); slices.Contains(ids, a.ID) {
		t.Errorf("excluded session came back: %v", ids)
	}
	if ids, _ := search("overlooked", SearchSources{Notes: true}, 0); slices.Contains(ids, a.ID) {
		t.Errorf("source filter ignored: %v", ids)
	}
	for _, q := range []string{`"overlooked"`, "overlooked -kettle"} {
		if ids, _ := search(q, all, 0); len(ids) != 0 {
			t.Errorf("%s should match exact words only: %v", q, ids)
		}
	}

	matches, err := store.SearchSessions(ctx, "overlooked", 50)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(matches, func(m SessionMatch) bool { return m.SessionID == a.ID }); i < 0 || strings.Contains(matches[i].Snippet, "⟦") || !strings.Contains(matches[i].Snippet, "nobody noticed") {
		t.Errorf("sessions = %+v", matches)
	}

	store.Embedder = fakeEmbedder{err: errors.New("down")}
	if ids, _ := search("overlooked", all, 0); len(ids) != 0 {
		t.Errorf("server down, no keyword match: %v", ids)
	}
	if ids, partial := search("Wrenfield kettle", all, 0); !slices.Equal(ids, []int64{b.ID}) || partial {
		t.Errorf("server down, keywords: %v, partial %v", ids, partial)
	}
}

// A vector never outlives the text it was made from.
func TestEmbeddingsFollowText(t *testing.T) {
	ctx := context.Background()
	db, store := testStore(t)
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", s.ID) })
	store.Embedder = fakeEmbedder{}
	user := say(t, store, s.ID, "user", "A question about the old kettle.")
	reply := say(t, store, s.ID, "assistant", "A reply about the old kettle.")
	note := func(md string) {
		t.Helper()
		if err := store.EndSession(ctx, s.ID, "t", Note{SummaryMd: md, Themes: []string{}, SkillsDiscussed: []string{}}); err != nil {
			t.Fatal(err)
		}
	}
	index := func() {
		t.Helper()
		if _, err := store.IndexEmbeddings(ctx); err != nil {
			t.Fatal(err)
		}
	}
	note("They talked about the kettle.")
	index()
	if n := count(t, db, `session_note_id = $1 OR message_id IN ($2, $3)`, s.ID, user, reply); n != 3 {
		t.Fatalf("%d vectors, want 3", n)
	}
	note("They said nobody noticed them.")
	if n := count(t, db, `session_note_id = $1`, s.ID); n != 0 {
		t.Error("rewritten note kept its vector")
	}
	if ok, err := store.saveEmbedding(ctx, passage{"note", s.ID}, "They talked about the kettle.", []float32{0, 1, 0}); ok || err != nil {
		t.Errorf("stored a vector for replaced text: %v, %v", ok, err)
	}
	index()
	if n := count(t, db, `session_note_id = $1`, s.ID); n != 1 {
		t.Error("rewritten note wasn't indexed again")
	}
	if err := store.RetractReplyText(ctx, s.ID, user); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `message_id = $1`, reply); n != 0 {
		t.Error("blanked reply kept its vector")
	}
	if _, err := store.DeleteSession(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `session_note_id = $1 OR message_id = $2`, s.ID, user); n != 0 {
		t.Error("deleted session left vectors")
	}
}

// Timing, not a pass/fail check: EDDYSTONE_BENCH=1 go test -run ManyVectors -v
func TestManyVectors(t *testing.T) {
	if os.Getenv("EDDYSTONE_BENCH") == "" {
		t.Skip("set EDDYSTONE_BENCH")
	}
	ctx := context.Background()
	db, store := testStore(t)
	s, _ := store.CreateSession(ctx)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM session WHERE id = $1", s.ID) })
	if _, err := db.Exec(`INSERT INTO message (session_id, role, text, blocks) SELECT $1, 'user', 'filler passage number ' || i, '[]' FROM generate_series(1, 10000) i`, s.ID); err != nil {
		t.Fatal(err)
	}
	store.Embedder = randomEmbedder{}
	if _, err := store.IndexEmbeddings(ctx); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		at := time.Now()
		if _, _, err := store.SearchHistory(ctx, "zeppelin", SearchSources{Sessions: true}, 0, 6); err != nil {
			t.Fatal(err)
		}
		fmt.Println("search over 10,000 vectors:", time.Since(at))
	}
}

type randomEmbedder struct{}

func (randomEmbedder) Query(context.Context, string) ([]float32, error) { return randomVec(), nil }

func (randomEmbedder) Documents(_ context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i := range out {
		out[i] = randomVec()
	}
	return out, nil
}

func randomVec() []float32 {
	v := make([]float32, 768)
	for i := range v {
		v[i] = (rand.Float32() - 0.5) / 8
	}
	return v
}
