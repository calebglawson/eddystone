package database

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/lib/pq"
)

type Document struct {
	ID           int64          `alias:"document.id" json:"id"`
	Kind         DocumentKind   `alias:"document.kind" json:"kind"`
	Title        string         `alias:"document.title" json:"title"`
	OccurredOn   *Day           `alias:"document.occurred_on" json:"occurred_on"`
	OccurredTime *Clock         `alias:"document.occurred_time" json:"occurred_time"` // refines OccurredOn
	Filename     string         `alias:"document.filename" json:"filename"`
	SelfLabel    *string        `alias:"document.self_label" json:"self_label"`
	Status       DocumentStatus `alias:"document.status" json:"status"`
	Error        *string        `alias:"document.error" json:"error"`
	Digest       *Digest        `alias:"document.digest" json:"digest"`
	OtherLabel   *string        `alias:"document.other_label" json:"other_label"`
	// ConsentConfirmedAt is when the user confirmed everyone agreed to be recorded (transcripts),
	// or that they took part (conversations).
	ConsentConfirmedAt *time.Time `alias:"document.consent_confirmed_at" json:"consent_confirmed_at"`
	CreatedAt          time.Time  `alias:"document.created_at" json:"created_at"`
	// UntranscribedAudio counts a conversation's voice messages and audio that couldn't be transcribed.
	UntranscribedAudio int `alias:"document.untranscribed_audio" json:"untranscribed_audio"`
	// HasImage marks a personal note that is a picture, served at /documents/:id/image.
	HasImage bool `alias:"document.has_image" json:"has_image"`
}

var documentCols = ColumnList{tbl.Document.ID, tbl.Document.Kind, tbl.Document.Title, tbl.Document.OccurredOn, tbl.Document.OccurredTime, tbl.Document.Filename,
	tbl.Document.SelfLabel, tbl.Document.Status, tbl.Document.Error, tbl.Document.Digest, tbl.Document.OtherLabel, tbl.Document.ConsentConfirmedAt, tbl.Document.CreatedAt}

// documentView adds what's derived from the document's media to its columns.
var documentView = ProjectionList{documentCols,
	RawInt(`(SELECT count(*) FROM jsonb_each(document.media) m WHERE m.value->>'kind' = 'audio' AND m.value->>'text' = '')`).AS("document.untranscribed_audio"),
	RawBool(`EXISTS (SELECT 1 FROM document_media m WHERE m.document_id = document.id AND m.path = 'note.jpg')`).AS("document.has_image")}

type NewDocument struct {
	Kind         string
	Title        string
	OccurredOn   *Day
	OccurredTime *Clock
	Filename     string
	Content      string
	SelfLabel    *string
	// ConsentConfirmed records that everyone in a transcript agreed to be recorded.
	ConsentConfirmed bool
}

func (s *Store) CreateDocument(ctx context.Context, d NewDocument) (Document, error) {
	var out Document
	err := tbl.Document.INSERT(tbl.Document.Kind, tbl.Document.Title, tbl.Document.OccurredOn, tbl.Document.OccurredTime, tbl.Document.Filename, tbl.Document.Content, tbl.Document.SelfLabel, tbl.Document.ConsentConfirmedAt).
		VALUES(d.Kind, d.Title, dateOrNull(d.OccurredOn), clockOrNull(clockOn(d.OccurredOn, d.OccurredTime)), d.Filename, d.Content, stringOrNull(d.SelfLabel), consentAt(d.ConsentConfirmed)).
		RETURNING(documentCols).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Documents(ctx context.Context) ([]Document, error) {
	out := []Document{}
	err := SELECT(documentView).FROM(tbl.Document).
		ORDER_BY(tbl.Document.OccurredOn.DESC().NULLS_LAST(), tbl.Document.ID.DESC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Document(ctx context.Context, id int64) (Document, error) {
	var out Document
	err := SELECT(documentView).FROM(tbl.Document).WHERE(tbl.Document.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) DocumentContent(ctx context.Context, id int64) (string, error) {
	var out struct {
		Content string `alias:"document.content"`
	}
	err := SELECT(tbl.Document.Content).FROM(tbl.Document).WHERE(tbl.Document.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out.Content, notFound(err)
}

func (s *Store) DeleteDocument(ctx context.Context, id int64) error {
	_, err := tbl.Document.DELETE().WHERE(tbl.Document.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

// PendingDocumentIDs lists documents waiting for a digest, oldest first.
func (s *Store) PendingDocumentIDs(ctx context.Context) ([]int64, error) {
	var rows []struct {
		ID int64 `alias:"document.id"`
	}
	err := SELECT(tbl.Document.ID).FROM(tbl.Document).WHERE(tbl.Document.Status.EQ(String("pending"))).
		ORDER_BY(tbl.Document.ID.ASC()).QueryContext(ctx, s.db, &rows)
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	if errors.Is(err, qrm.ErrNoRows) {
		err = nil
	}
	return ids, err
}

// RequeueDocument queues a document to be summarized again. A recording is refused: its text
// is still in segments, which only FinishRecording moves into the document.
func (s *Store) RequeueDocument(ctx context.Context, id int64) error {
	res, err := tbl.Document.UPDATE(tbl.Document.Status, tbl.Document.Error).SET(String("pending"), StringExp(NULL)).
		WHERE(tbl.Document.ID.EQ(Int64(id)).AND(tbl.Document.Status.NOT_EQ(String("recording")))).ExecContext(ctx, s.db)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrStillRecording
	}
	return nil
}

func (s *Store) FailDocument(ctx context.Context, id int64, msg string) error {
	_, err := tbl.Document.UPDATE(tbl.Document.Status, tbl.Document.Error).SET(String("failed"), String(msg)).
		WHERE(tbl.Document.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

type Chunk struct {
	Speaker      *string
	StartSeconds *int
	Text         string
}

// CompleteDocument replaces the document's chunks and stores its digest in one
// transaction, so reprocessing never leaves duplicate or partial chunks.
func (s *Store) CompleteDocument(ctx context.Context, id int64, chunks []Chunk, digest json.RawMessage) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tbl.DocumentChunk.DELETE().WHERE(tbl.DocumentChunk.DocumentID.EQ(Int64(id))).ExecContext(ctx, tx); err != nil {
		return err
	}
	if len(chunks) > 0 {
		ins := tbl.DocumentChunk.INSERT(tbl.DocumentChunk.DocumentID, tbl.DocumentChunk.Seq, tbl.DocumentChunk.Speaker, tbl.DocumentChunk.StartSeconds, tbl.DocumentChunk.Text)
		for i, c := range chunks {
			var start Expression = NULL
			if c.StartSeconds != nil {
				start = Int32(int32(*c.StartSeconds))
			}
			ins = ins.VALUES(id, i, stringOrNull(c.Speaker), start, c.Text)
		}
		if _, err := ins.ExecContext(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE document SET status = 'digested', error = NULL, digest = $2::jsonb WHERE id = $1`, id, string(digest)); err != nil {
		return err
	}
	return tx.Commit()
}

// DocumentIndexEntry is the one-line view of an import shown in every prompt.
type DocumentIndexEntry struct {
	ID         int64
	Kind       string
	Title      string
	OccurredOn *Day
	Themes     []string
}

func (s *Store) DocumentIndex(ctx context.Context) ([]DocumentIndexEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, kind, title, occurred_on, COALESCE(digest->'themes', '[]'::jsonb)
		FROM document WHERE status = 'digested'
		ORDER BY occurred_on NULLS LAST, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	var out []DocumentIndexEntry
	for rows.Next() {
		var e DocumentIndexEntry
		var themes []byte
		if err := rows.Scan(&e.ID, &e.Kind, &e.Title, &e.OccurredOn, &themes); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(themes, &e.Themes)
		out = append(out, e)
	}
	return out, rows.Err()
}

type SearchHit struct {
	passage
	Source       string // transcript | personal_note | conversation | session
	RefID        int64
	Title        string
	Date         *time.Time
	Speaker      *string
	StartSeconds *int
	Text         string
}

// SessionMatch is a session whose messages or note match a search, with its best passage.
// Matched words in Snippet are wrapped in ⟦ and ⟧.
type SessionMatch struct {
	SessionID int64  `json:"session_id"`
	Snippet   string `json:"snippet"`
}

// sessionPassages is everything said in sessions, by either side, and their notes.
const sessionPassages = `(
	SELECT 'message' AS part, id AS pid, session_id AS sid, text, tsv FROM message
	UNION ALL SELECT 'note', session_id, session_id, summary_md, tsv FROM session_note)`

// SearchSessions searches every message (both sides) and session note, by words and, with an
// Embedder, by meaning; best session first.
func (s *Store) SearchSessions(ctx context.Context, query string, limit int) ([]SessionMatch, error) {
	byWords, err := s.sessionMatches(ctx, `
		WITH q AS (SELECT websearch_to_tsquery('english', $1) AS q),
		hits AS (SELECT p.sid, ts_rank(p.tsv, q.q) AS rank, p.text, q.q FROM `+sessionPassages+` p, q WHERE p.tsv @@ q.q),
		best AS (SELECT DISTINCT ON (sid) sid, rank, text, q FROM hits ORDER BY sid, rank DESC)
		SELECT sid, ts_headline('english', text, q, 'StartSel=⟦,StopSel=⟧,MaxWords=24,MinWords=10,MaxFragments=1')
		FROM best ORDER BY rank DESC LIMIT $2`, query, limit)
	if err != nil {
		return nil, err
	}
	near, err := s.nearest(ctx, query, sessionPassages)
	if err != nil || len(near) == 0 {
		return byWords, err
	}
	parts, ids := passageArrays(near)
	byMeaning, err := s.sessionMatches(ctx, `
		SELECT p.sid, p.text FROM unnest($1::text[], $2::bigint[]) WITH ORDINALITY AS n(part, pid, ord)
		JOIN `+sessionPassages+` p USING (part, pid) ORDER BY n.ord`, pq.Array(parts), pq.Array(ids))
	if err != nil {
		return nil, err
	}
	matches := map[int64]SessionMatch{}
	var words, meaning []int64
	for _, m := range byWords {
		words = append(words, m.SessionID)
		matches[m.SessionID] = m
	}
	for _, m := range byMeaning {
		if slices.Contains(meaning, m.SessionID) {
			continue // its closest passage came first
		}
		meaning = append(meaning, m.SessionID)
		if _, ok := matches[m.SessionID]; !ok {
			if w := strings.Fields(m.Snippet); len(w) > 24 {
				m.Snippet = strings.Join(w[:24], " ") + "…"
			}
			matches[m.SessionID] = m
		}
	}
	out := []SessionMatch{}
	for _, id := range fuse(words, meaning) {
		if len(out) < limit {
			out = append(out, matches[id])
		}
	}
	return out, nil
}

func (s *Store) sessionMatches(ctx context.Context, sql string, args ...any) ([]SessionMatch, error) {
	rows, err := s.db.QueryContext(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []SessionMatch{}
	for rows.Next() {
		var m SessionMatch
		if err := rows.Scan(&m.SessionID, &m.Snippet); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type SearchSources struct {
	Transcripts, Notes, Sessions, Conversations bool
}

// SearchHistory ranks matches across imported chunks, session notes and the
// user's own messages, excluding the session in progress. A passage must hold
// every word; when none does, it searches again for any of them. With an
// Embedder, passages close in meaning are merged in. partial says no passage
// held every word.
func (s *Store) SearchHistory(ctx context.Context, query string, src SearchSources, excludeSession int64, limit int) (hits []SearchHit, partial bool, err error) {
	args := []any{src.Transcripts, src.Notes, src.Conversations, src.Sessions, excludeSession}
	byWords := func(q string) ([]SearchHit, error) {
		return s.historyHits(ctx, `SELECT `+historyCols+` FROM `+historyPassages+` p
			WHERE p.tsv @@ websearch_to_tsquery('english', $6)
			ORDER BY ts_rank(p.tsv, websearch_to_tsquery('english', $6)) DESC LIMIT $7`, append(args, q, max(limit, searchDepth))...)
	}
	if hits, err = byWords(query); err != nil {
		return nil, false, err
	}
	if len(hits) == 0 {
		partial = true
		if loose := anyWords(query); loose != query {
			if hits, err = byWords(loose); err != nil {
				return nil, false, err
			}
		}
	}
	near, err := s.nearest(ctx, query, historyPassages, args...)
	if err != nil {
		return nil, false, err
	}
	if len(near) > 0 {
		parts, ids := passageArrays(near)
		byMeaning, err := s.historyHits(ctx, `SELECT `+historyCols+` FROM `+historyPassages+` p
			JOIN unnest($6::text[], $7::bigint[]) AS n(part, pid) USING (part, pid)`, append(args, pq.Array(parts), pq.Array(ids))...)
		if err != nil {
			return nil, false, err
		}
		found := map[passage]SearchHit{}
		var words []passage
		for _, h := range hits {
			words = append(words, h.passage)
			found[h.passage] = h
		}
		for _, h := range byMeaning {
			found[h.passage] = h
		}
		hits = nil
		for _, p := range fuse(words, near) {
			if h, ok := found[p]; ok { // a passage can be deleted between the two queries
				hits = append(hits, h)
			}
		}
	}
	return hits[:min(len(hits), limit)], partial && len(hits) > 0, nil
}

// anyWords rewrites a websearch query so a match needs only one of its words
// or quoted phrases. It returns the query unchanged when there is nothing to
// loosen, or when it has a -exclusion: websearch syntax has no parentheses, so
// "a OR b -c" would exclude c from b alone.
func anyWords(query string) string {
	var terms []string
	for _, t := range splitTerms(query) {
		switch {
		case strings.EqualFold(t, "or"):
		case strings.HasPrefix(t, "-"):
			return query
		default:
			terms = append(terms, t)
		}
	}
	if len(terms) < 2 {
		return query
	}
	return strings.Join(terms, " OR ")
}

// splitTerms splits on spaces, keeping a quoted phrase (and a - before it) whole.
func splitTerms(query string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, r := range query {
		switch {
		case r == '"':
			quoted = !quoted
			cur.WriteRune(r)
		case unicode.IsSpace(r) && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

const historyCols = `p.part, p.pid, p.source, p.ref, p.title, p.day, p.speaker, p.start_seconds, p.text`

// historyPassages is what Eddy may search. $1-$4 turn on transcripts, notes, conversations
// and sessions; $5 is the session to leave out.
const historyPassages = `(
	SELECT 'chunk' AS part, c.id AS pid, d.kind AS source, d.id AS ref, d.title, d.occurred_on AS day, c.speaker, c.start_seconds, c.text, c.tsv
	FROM document_chunk c JOIN document d ON d.id = c.document_id
	WHERE (d.kind = 'transcript' AND $1) OR (d.kind = 'personal_note' AND $2) OR (d.kind = 'conversation' AND $3)
	UNION ALL
	SELECT 'note', s.id, 'session', s.id, s.title, (s.started_at AT TIME ZONE ` + userTZ + `)::date, NULL, NULL, n.summary_md, n.tsv
	FROM session_note n JOIN session s ON s.id = n.session_id WHERE $4 AND s.id <> $5
	UNION ALL
	SELECT 'message', m.id, 'session', s.id, s.title, (m.created_at AT TIME ZONE ` + userTZ + `)::date, 'You', NULL, m.text, m.tsv
	FROM message m JOIN session s ON s.id = m.session_id WHERE $4 AND m.role = 'user' AND s.id <> $5)`

func (s *Store) historyHits(ctx context.Context, sql string, args ...any) ([]SearchHit, error) {
	rows, err := s.db.QueryContext(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.part, &h.id, &h.Source, &h.RefID, &h.Title, &h.Date, &h.Speaker, &h.StartSeconds, &h.Text); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
