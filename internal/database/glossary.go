package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
)

// GlossaryTerm is how the voice should say a term ("QA" said as "Q A"). Matching is
// case-sensitive, so an acronym doesn't rewrite a word spelled the same in lowercase.
type GlossaryTerm struct {
	ID    int64  `alias:"glossary_term.id" json:"id"`
	Term  string `alias:"glossary_term.term" json:"term"`
	SayAs string `alias:"glossary_term.say_as" json:"say_as"`
}

// TermFields are a term suggestion's proposed values.
type TermFields struct {
	Term  string `json:"term"`
	SayAs string `json:"say_as"`
}

func (f TermFields) Clean() TermFields {
	return TermFields{Term: strings.TrimSpace(f.Term), SayAs: strings.TrimSpace(f.SayAs)}
}

// ErrTermIncomplete is returned for a term or spoken form left empty.
var ErrTermIncomplete = errors.New("a glossary entry needs a term and how it's said")

var glossaryCols = ColumnList{tbl.GlossaryTerm.ID, tbl.GlossaryTerm.Term, tbl.GlossaryTerm.SayAs}

// GlossaryTerms lists the glossary, alphabetically.
func (s *Store) GlossaryTerms(ctx context.Context) ([]GlossaryTerm, error) {
	out := []GlossaryTerm{}
	err := SELECT(glossaryCols).FROM(tbl.GlossaryTerm).ORDER_BY(LOWER(tbl.GlossaryTerm.Term).ASC(), tbl.GlossaryTerm.Term.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// UpsertTerm adds a term, or replaces how an existing one is said.
func (s *Store) UpsertTerm(ctx context.Context, f TermFields) (GlossaryTerm, error) {
	return upsertTerm(ctx, s.db, f)
}

// UpdateTerm changes an entry's term and spoken form.
func (s *Store) UpdateTerm(ctx context.Context, id int64, f TermFields) (GlossaryTerm, error) {
	if f = f.Clean(); f.Term == "" || f.SayAs == "" {
		return GlossaryTerm{}, ErrTermIncomplete
	}
	var out GlossaryTerm
	err := s.db.QueryRowContext(ctx, `UPDATE glossary_term SET term = $2, say_as = $3, updated_at = now() WHERE id = $1 RETURNING id, term, say_as`,
		id, f.Term, f.SayAs).Scan(&out.ID, &out.Term, &out.SayAs)
	return out, notFound(err)
}

func (s *Store) DeleteTerm(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM glossary_term WHERE id = $1`, id)
	return err
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func upsertTerm(ctx context.Context, q queryRower, f TermFields) (GlossaryTerm, error) {
	if f = f.Clean(); f.Term == "" || f.SayAs == "" {
		return GlossaryTerm{}, ErrTermIncomplete
	}
	var out GlossaryTerm
	err := q.QueryRowContext(ctx, `INSERT INTO glossary_term (term, say_as) VALUES ($1, $2)
		ON CONFLICT (term) DO UPDATE SET say_as = EXCLUDED.say_as, updated_at = now()
		RETURNING id, term, say_as`, f.Term, f.SayAs).Scan(&out.ID, &out.Term, &out.SayAs)
	return out, err
}

// applyTerm saves an accepted term suggestion.
func applyTerm(ctx context.Context, tx *sql.Tx, raw json.RawMessage) error {
	var f TermFields
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	_, err := upsertTerm(ctx, tx, f)
	return err
}
