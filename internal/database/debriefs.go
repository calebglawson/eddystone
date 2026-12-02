package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	tbl "eddystone/.gen/eddystone/public/table"
)

// StagedMedia is a chat export's image or audio waiting to be described or transcribed.
type StagedMedia struct {
	Path   string
	Kind   string // image | audio
	SHA256 string
	Data   []byte
}

// MediaText is what a chat export's image or audio was turned into: a description or
// transcript, or "" when it couldn't be.
type MediaText struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// CreateDocumentWithMedia stores a document and its staged media together.
func (s *Store) CreateDocumentWithMedia(ctx context.Context, d NewDocument, media []StagedMedia) (Document, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Document{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	var out Document
	err = tbl.Document.INSERT(tbl.Document.Kind, tbl.Document.Title, tbl.Document.OccurredOn, tbl.Document.OccurredTime, tbl.Document.Filename, tbl.Document.Content, tbl.Document.SelfLabel, tbl.Document.ConsentConfirmedAt).
		VALUES(d.Kind, d.Title, dateOrNull(d.OccurredOn), clockOrNull(clockOn(d.OccurredOn, d.OccurredTime)), d.Filename, d.Content, stringOrNull(d.SelfLabel), consentAt(d.ConsentConfirmed)).
		RETURNING(documentCols).QueryContext(ctx, tx, &out)
	if err != nil {
		return Document{}, err
	}
	for _, m := range media {
		if _, err := tx.ExecContext(ctx, `INSERT INTO document_media (document_id, path, kind, sha256, data) VALUES ($1, $2, $3, $4, $5)`,
			out.ID, m.Path, m.Kind, m.SHA256, m.Data); err != nil {
			return Document{}, err
		}
	}
	return out, tx.Commit()
}

// StagedMediaList lists a document's staged media without the data, in path order.
func (s *Store) StagedMediaList(ctx context.Context, documentID int64) ([]StagedMedia, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, kind, sha256 FROM document_media WHERE document_id = $1 ORDER BY path`, documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	var out []StagedMedia
	for rows.Next() {
		var m StagedMedia
		if err := rows.Scan(&m.Path, &m.Kind, &m.SHA256); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) StagedMediaData(ctx context.Context, documentID int64, path string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT data FROM document_media WHERE document_id = $1 AND path = $2`, documentID, path).Scan(&data)
	return data, err
}

// FinishMedia records what a staged item became and deletes the item itself.
func (s *Store) FinishMedia(ctx context.Context, documentID int64, path string, text MediaText) error {
	v, err := json.Marshal(text)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(ctx, `UPDATE document SET media = media || jsonb_build_object($2::text, $3::jsonb) WHERE id = $1`, documentID, path, string(v)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM document_media WHERE document_id = $1 AND path = $2`, documentID, path); err != nil {
		return err
	}
	return tx.Commit()
}

// DocumentMedia is the descriptions and transcripts of a document's media, by path.
func (s *Store) DocumentMedia(ctx context.Context, documentID int64) (map[string]MediaText, error) {
	var raw []byte
	if err := s.db.QueryRowContext(ctx, `SELECT media FROM document WHERE id = $1`, documentID).Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	out := map[string]MediaText{}
	return out, json.Unmarshal(raw, &out)
}

// NoteImagePath names a personal note's picture in document_media. Unlike a conversation's
// staged media, it is kept: the note shows it, and a chat it was attached to replays it.
const NoteImagePath = "note.jpg"

// NoteImage is a personal note's picture, as a JPEG.
func (s *Store) NoteImage(ctx context.Context, documentID int64) ([]byte, error) {
	data, err := s.StagedMediaData(ctx, documentID, NoteImagePath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return data, err
}

// SetNoteImageText records a note picture's description and adds it to the note's text,
// returning the new text.
func (s *Store) SetNoteImageText(ctx context.Context, documentID int64, text string) (string, error) {
	v, err := json.Marshal(MediaText{Kind: "image", Text: text})
	if err != nil {
		return "", err
	}
	var content string
	err = s.db.QueryRowContext(ctx, `
		UPDATE document SET media = media || jsonb_build_object($2::text, $3::jsonb),
			content = CASE WHEN btrim(content) = '' THEN $4 ELSE content || E'\n\n' || $4 END
		WHERE id = $1 RETURNING content`, documentID, NoteImagePath, string(v), "The picture: "+text).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return content, err
}

// SetSessionDocument makes a session the debrief of a document, replacing any earlier one.
func (s *Store) SetSessionDocument(ctx context.Context, sessionID, documentID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE session SET document_id = $2 WHERE id = $1`, sessionID, documentID)
	return err
}

// UndiscussedDocuments lists digested transcripts and conversations added since a time
// that no session debriefs and no greeting has offered, newest first.
func (s *Store) UndiscussedDocuments(ctx context.Context, since time.Time) ([]DocumentIndexEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.id, d.kind, d.title, d.occurred_on FROM document d
		WHERE d.status = 'digested' AND d.kind IN ('transcript', 'conversation') AND d.created_at >= $1
		  AND NOT EXISTS (SELECT 1 FROM session s WHERE s.document_id = d.id)
		  AND NOT EXISTS (SELECT 1 FROM debrief_offer o WHERE o.document_id = d.id)
		ORDER BY d.created_at DESC, d.id DESC`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	var out []DocumentIndexEntry
	for rows.Next() {
		var e DocumentIndexEntry
		if err := rows.Scan(&e.ID, &e.Kind, &e.Title, &e.OccurredOn); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) AddDebriefOffer(ctx context.Context, sessionID, documentID int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO debrief_offer (session_id, document_id) VALUES ($1, $2)`, sessionID, documentID)
	return err
}

// DebriefOfferedIn is the document a session's greeting offered to debrief, if any.
func (s *Store) DebriefOfferedIn(ctx context.Context, sessionID int64) (*int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT document_id FROM debrief_offer WHERE session_id = $1 ORDER BY id DESC LIMIT 1`, sessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

// DeclinedDebriefOffers counts the most recent offers in a row that weren't taken up,
// since the user last said whether they want offers. Offers in exceptSession, still
// open to a yes, don't count.
func (s *Store) DeclinedDebriefOffers(ctx context.Context, exceptSession int64) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM session s WHERE s.id = o.session_id AND s.document_id = o.document_id)
		FROM debrief_offer o, preference p
		WHERE o.session_id <> $1 AND (p.debrief_offers_asked_at IS NULL OR o.offered_at > p.debrief_offers_asked_at)
		ORDER BY o.offered_at DESC, o.id DESC`, exceptSession)
	if err != nil {
		return 0, err
	}
	defer rows.Close() //nolint:errcheck
	n := 0
	for rows.Next() {
		var taken bool
		if err := rows.Scan(&taken); err != nil {
			return 0, err
		}
		if taken {
			break
		}
		n++
	}
	return n, rows.Err()
}

type Preferences struct {
	DebriefOffers        bool
	DebriefOffersAskedAt *time.Time
}

func (s *Store) Preferences(ctx context.Context) (Preferences, error) {
	var p Preferences
	err := s.db.QueryRowContext(ctx, `SELECT debrief_offers, debrief_offers_asked_at FROM preference WHERE id = 1`).Scan(&p.DebriefOffers, &p.DebriefOffersAskedAt)
	return p, err
}

// SetDebriefOffers turns greeting offers to debrief on or off. Either answer resets the
// count of declined offers.
func (s *Store) SetDebriefOffers(ctx context.Context, on bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE preference SET debrief_offers = $1, debrief_offers_asked_at = now() WHERE id = 1`, on)
	return err
}
