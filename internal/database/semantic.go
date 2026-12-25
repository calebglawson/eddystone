package database

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"eddystone/internal/embed"
)

// Embedder turns text into unit-length vectors; *embed.Client is the real one.
type Embedder interface {
	Query(ctx context.Context, text string) ([]float32, error)
	Documents(ctx context.Context, texts []string) ([][]float32, error)
}

const (
	embedBatch = 32
	// minSimilarity was set for nomic-embed-text-v1.5: unrelated passages mostly score under 0.5.
	minSimilarity = 0.5
	// searchDepth is how many keyword and how many meaning matches are merged.
	searchDepth = 30
	// embedChars and embedCharsShort cap a passage; the short one always fits the model's
	// 2,048 tokens, whatever the script.
	embedChars, embedCharsShort = 6000, 1500
)

// passage names one row of passage_embedding: a message, a session note or a document chunk.
type passage struct {
	part string
	id   int64
}

// nearest returns the passages closest in meaning to query, best first. passages is a
// parenthesized SELECT with part and pid columns, using args. It returns nothing when
// embedding is off or fails, or the query asks for exact words (a quoted phrase or -exclusion).
func (s *Store) nearest(ctx context.Context, query, passages string, args ...any) ([]passage, error) {
	if s.Embedder == nil || strings.Contains(query, `"`) ||
		slices.ContainsFunc(strings.Fields(query), func(w string) bool { return strings.HasPrefix(w, "-") }) {
		return nil, nil
	}
	want, err := s.Embedder.Query(ctx, query)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		slog.Warn("search by meaning failed; using keywords only", "error", err)
		return nil, nil
	}
	// shortcut: scans every vector per search, use pgvector if searches get slow
	rows, err := s.db.QueryContext(ctx, `SELECT p.part, p.pid, e.embedding FROM `+passages+` p JOIN passage_embedding e USING (part, pid)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	type scored struct {
		passage
		score float32
	}
	var found []scored
	have := make([]float32, len(want))
	for rows.Next() {
		var p passage
		var raw []byte
		if err := rows.Scan(&p.part, &p.id, &raw); err != nil {
			return nil, err
		}
		if len(raw) != 4*len(want) {
			continue // from another model
		}
		if _, err := binary.Decode(raw, binary.LittleEndian, have); err != nil {
			return nil, err
		}
		var dot float32
		for i, x := range want {
			dot += x * have[i]
		}
		if dot >= minSimilarity {
			found = append(found, scored{p, dot})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(found, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	var out []passage
	for _, f := range found[:min(len(found), searchDepth)] {
		out = append(out, f.passage)
	}
	return out, nil
}

// fuse merges two rankings by reciprocal rank: what both lists rank high comes first.
func fuse[K comparable](a, b []K) []K {
	score := map[K]float64{}
	var out []K
	for _, list := range [][]K{a, b} {
		for i, k := range list {
			if _, ok := score[k]; !ok {
				out = append(out, k)
			}
			score[k] += 1 / float64(60+i+1)
		}
	}
	slices.SortStableFunc(out, func(x, y K) int { return cmp.Compare(score[y], score[x]) })
	return out
}

// passageArrays splits passages into the two arrays unnest() takes.
func passageArrays(ps []passage) (parts []string, ids []int64) {
	for _, p := range ps {
		parts, ids = append(parts, p.part), append(ids, p.id)
	}
	return parts, ids
}

// IndexEmbeddings embeds every passage that has no vector yet and returns how many it stored.
// Passages under four words say too little to match by meaning.
func (s *Store) IndexEmbeddings(ctx context.Context) (int, error) {
	stored := 0
	last := passage{}
	for {
		batch, texts, err := s.unembedded(ctx, last)
		if err != nil || len(batch) == 0 {
			return stored, err
		}
		last = batch[len(batch)-1]
		vecs, err := s.Embedder.Documents(ctx, capped(texts, embedChars))
		if errors.Is(err, embed.ErrRejected) {
			vecs, err = s.embedSingly(ctx, texts)
		}
		if err != nil {
			return stored, err
		}
		for i, p := range batch {
			if vecs[i] == nil {
				slog.Warn("passage can't be embedded", "part", p.part, "id", p.id)
				continue
			}
			ok, err := s.saveEmbedding(ctx, p, texts[i], vecs[i])
			if err != nil {
				return stored, err
			}
			if ok {
				stored++
			}
		}
	}
}

// embedSingly keeps one refused passage from blocking its batch: each goes alone, then
// shortened. A passage refused both times gets a nil vector.
func (s *Store) embedSingly(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		for _, limit := range []int{embedChars, embedCharsShort} {
			v, err := s.Embedder.Documents(ctx, capped([]string{t}, limit))
			if err == nil {
				out[i] = v[0]
				break
			}
			if !errors.Is(err, embed.ErrRejected) {
				return nil, err
			}
		}
	}
	return out, nil
}

func capped(texts []string, limit int) []string {
	out := make([]string, len(texts))
	for i, t := range texts {
		if r := []rune(t); len(r) > limit {
			t = string(r[:limit])
		}
		out[i] = t
	}
	return out
}

func (s *Store) unembedded(ctx context.Context, after passage) ([]passage, []string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT part, pid, text FROM (
			SELECT 'message' AS part, id AS pid, text FROM message
			UNION ALL SELECT 'note', session_id, summary_md FROM session_note
			UNION ALL SELECT 'chunk', id, text FROM document_chunk
		) p
		WHERE (part, pid) > ($1, $2) AND text ~ '\S+\s+\S+\s+\S+\s+\S'
			AND NOT EXISTS (SELECT 1 FROM passage_embedding e WHERE e.part = p.part AND e.pid = p.pid)
		ORDER BY part, pid LIMIT $3`, after.part, after.id, embedBatch)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close() //nolint:errcheck
	var ps []passage
	var texts []string
	for rows.Next() {
		var p passage
		var text string
		if err := rows.Scan(&p.part, &p.id, &text); err != nil {
			return nil, nil, err
		}
		ps, texts = append(ps, p), append(texts, text)
	}
	return ps, texts, rows.Err()
}

// saveEmbedding stores a vector if the passage still reads as it did when embedded. FOR SHARE
// waits out a rewrite in progress, which deletes the old vector itself.
func (s *Store) saveEmbedding(ctx context.Context, p passage, text string, v []float32) (bool, error) {
	from := map[string]string{
		"message": `(message_id, embedding) SELECT id, $3 FROM message WHERE id = $1 AND text = $2`,
		"note":    `(session_note_id, embedding) SELECT session_id, $3 FROM session_note WHERE session_id = $1 AND summary_md = $2`,
		"chunk":   `(document_chunk_id, embedding) SELECT id, $3 FROM document_chunk WHERE id = $1 AND text = $2`,
	}[p.part]
	raw, err := binary.Append(nil, binary.LittleEndian, v)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO passage_embedding `+from+` FOR SHARE ON CONFLICT DO NOTHING`, p.id, text, raw)
	if err != nil {
		return false, fmt.Errorf("store embedding: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
