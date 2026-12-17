package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/lib/pq"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
)

// GlossaryTerm is how the voice should say a term ("QA" said as "Q A"), and how dictation
// mishears it ("Seafaces" for "C-FACIS"). Saying is case-sensitive, so an acronym doesn't
// rewrite a word spelled the same in lowercase. SayAs is empty when the voice says it right.
type GlossaryTerm struct {
	ID      int64          `alias:"glossary_term.id" json:"id"`
	Term    string         `alias:"glossary_term.term" json:"term"`
	SayAs   string         `alias:"glossary_term.say_as" json:"say_as"`
	HeardAs pq.StringArray `alias:"glossary_term.heard_as" json:"heard_as"`
}

// TermFields are a term suggestion's proposed values.
type TermFields struct {
	Term    string   `json:"term"`
	SayAs   string   `json:"say_as"`
	HeardAs []string `json:"heard_as"`
}

func (f TermFields) Clean() TermFields {
	return TermFields{Term: strings.TrimSpace(f.Term), SayAs: strings.TrimSpace(f.SayAs), HeardAs: cleanList(f.HeardAs, nil)}
}

// Complete reports whether a cleaned entry has a term and something to do with it.
func (f TermFields) Complete() bool { return f.Term != "" && (f.SayAs != "" || len(f.HeardAs) > 0) }

// ErrTermIncomplete is returned for a term left empty, or with neither a spoken nor a misheard form.
var ErrTermIncomplete = errors.New("a glossary entry needs a term, and how it's said or how it's misheard")

var glossaryCols = ColumnList{tbl.GlossaryTerm.ID, tbl.GlossaryTerm.Term, tbl.GlossaryTerm.SayAs, tbl.GlossaryTerm.HeardAs}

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
	if f = f.Clean(); !f.Complete() {
		return GlossaryTerm{}, ErrTermIncomplete
	}
	var out GlossaryTerm
	err := s.db.QueryRowContext(ctx, `UPDATE glossary_term SET term = $2, say_as = $3, heard_as = $4, updated_at = now() WHERE id = $1 RETURNING id, term, say_as, heard_as`,
		id, f.Term, f.SayAs, pq.StringArray(f.HeardAs)).Scan(&out.ID, &out.Term, &out.SayAs, &out.HeardAs)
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
	if f = f.Clean(); !f.Complete() {
		return GlossaryTerm{}, ErrTermIncomplete
	}
	// Adding a term that's already there keeps what the new entry leaves out: its spoken
	// form unless one is given, and every misheard form either one lists.
	var out GlossaryTerm
	err := q.QueryRowContext(ctx, `INSERT INTO glossary_term (term, say_as, heard_as) VALUES ($1, $2, $3)
		ON CONFLICT (term) DO UPDATE SET say_as = COALESCE(NULLIF(EXCLUDED.say_as, ''), glossary_term.say_as),
			heard_as = ARRAY(SELECT DISTINCT unnest(glossary_term.heard_as || EXCLUDED.heard_as) ORDER BY 1), updated_at = now()
		RETURNING id, term, say_as, heard_as`, f.Term, f.SayAs, pq.StringArray(f.HeardAs)).Scan(&out.ID, &out.Term, &out.SayAs, &out.HeardAs)
	return out, err
}

// applyTerm saves an accepted term suggestion.
func applyTerm(ctx context.Context, tx *sql.Tx, f TermFields) error {
	_, err := upsertTerm(ctx, tx, f)
	return err
}

// HeardForms maps each saved misheard form (a person's or a glossary term's
// heard_as) to the name or term dictation should have written.
func (s *Store) HeardForms(ctx context.Context) (map[string]string, error) {
	heard := map[string]string{}
	people, err := s.People(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		for _, w := range p.HeardAs {
			heard[w] = p.Name
		}
	}
	terms, err := s.GlossaryTerms(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range terms {
		for _, w := range t.HeardAs {
			heard[w] = t.Term
		}
	}
	return heard, nil
}
