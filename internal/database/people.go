package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/lib/pq"
)

// Person is someone the user talks about. HeardAs lists how dictation mishears the
// name; SayAs is a sounds-like respelling for the read-aloud voice.
type Person struct {
	ID             int64          `alias:"person.id" json:"id"`
	Name           string         `alias:"person.name" json:"name"`
	Aliases        pq.StringArray `alias:"person.aliases" json:"aliases"`
	HeardAs        pq.StringArray `alias:"person.heard_as" json:"heard_as"`
	SayAs          string         `alias:"person.say_as" json:"say_as"`
	Relationship   string         `alias:"person.relationship" json:"relationship"`
	Pronouns       string         `alias:"person.pronouns" json:"pronouns"`
	GenderIdentity string         `alias:"person.gender_identity" json:"gender_identity"`
	NotesMd        string         `alias:"person.notes_md" json:"notes_md"`
	UpdatedAt      time.Time      `alias:"person.updated_at" json:"updated_at"`
}

var personCols = ColumnList{tbl.Person.ID, tbl.Person.Name, tbl.Person.Aliases, tbl.Person.HeardAs, tbl.Person.SayAs, tbl.Person.Relationship,
	tbl.Person.Pronouns, tbl.Person.GenderIdentity, tbl.Person.NotesMd, tbl.Person.UpdatedAt}

// Clean trims fields and drops empty or repeated list entries.
func (p Person) Clean() Person {
	p.Name, p.SayAs, p.Relationship = strings.TrimSpace(p.Name), strings.TrimSpace(p.SayAs), strings.TrimSpace(p.Relationship)
	p.Pronouns, p.GenderIdentity, p.NotesMd = strings.TrimSpace(p.Pronouns), strings.TrimSpace(p.GenderIdentity), strings.TrimSpace(p.NotesMd)
	p.Aliases, p.HeardAs = cleanList(p.Aliases, nil), cleanList(p.HeardAs, nil)
	return p
}

// cleanList appends add to list, trimmed, without empties or case-insensitive repeats.
func cleanList(list, add []string) pq.StringArray {
	out := pq.StringArray{}
	for _, v := range slices.Concat(list, add) {
		v = strings.TrimSpace(v)
		if v != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, v) }) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Store) People(ctx context.Context) ([]Person, error) {
	out := []Person{}
	err := SELECT(personCols).FROM(tbl.Person).ORDER_BY(LOWER(tbl.Person.Name).ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// Mentions is how often someone has come up in past sessions, so Eddy can tell
// a person it knows little about from one it has never discussed.
type Mentions struct {
	Sessions int
	// Latest is up to three of the most recent session days, newest first, as YYYY-MM-DD.
	Latest []string
}

// PersonMentions counts, per person, the past sessions whose note or user
// messages name them (by name or alias), leaving out excludeSession.
func (s *Store) PersonMentions(ctx context.Context, excludeSession int64) (map[int64]Mentions, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH terms AS (
			SELECT p.id AS person_id, phraseto_tsquery('english', t.term) AS q
			FROM person p, unnest(array_prepend(p.name, p.aliases)) AS t(term)
			WHERE btrim(t.term) <> ''
		), hits AS (
			SELECT t.person_id, n.session_id FROM terms t JOIN session_note n ON n.tsv @@ t.q
			UNION
			SELECT t.person_id, m.session_id FROM terms t JOIN message m ON m.role = 'user' AND m.tsv @@ t.q
		)
		SELECT h.person_id, count(*),
			(array_agg(to_char(s.started_at AT TIME ZONE `+userTZ+`, 'YYYY-MM-DD') ORDER BY s.started_at DESC))[1:3]
		FROM hits h JOIN session s ON s.id = h.session_id
		WHERE s.id <> $1
		GROUP BY h.person_id`, excludeSession)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := map[int64]Mentions{}
	for rows.Next() {
		var id int64
		var m Mentions
		var latest pq.StringArray
		if err := rows.Scan(&id, &m.Sessions, &latest); err != nil {
			return nil, err
		}
		m.Latest = latest
		out[id] = m
	}
	return out, rows.Err()
}

func (s *Store) Person(ctx context.Context, id int64) (Person, error) {
	var out Person
	err := SELECT(personCols).FROM(tbl.Person).WHERE(tbl.Person.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) CreatePerson(ctx context.Context, p Person) (Person, error) {
	return createPerson(ctx, s.db, p)
}

func createPerson(ctx context.Context, q queryer, p Person) (Person, error) {
	p = p.Clean()
	if p.Name == "" {
		return Person{}, fmt.Errorf("name is required")
	}
	var id int64
	if err := q.QueryRowContext(ctx, `INSERT INTO person (name, aliases, heard_as, say_as, relationship, pronouns, gender_identity, notes_md)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		p.Name, p.Aliases, p.HeardAs, p.SayAs, p.Relationship, p.Pronouns, p.GenderIdentity, p.NotesMd).Scan(&id); err != nil {
		return Person{}, err
	}
	p.ID = id
	return p, nil
}

func (s *Store) UpdatePerson(ctx context.Context, p Person) (Person, error) {
	if err := updatePerson(ctx, s.db, p); err != nil {
		return Person{}, err
	}
	return s.Person(ctx, p.ID)
}

func updatePerson(ctx context.Context, q queryer, p Person) error {
	p = p.Clean()
	if p.Name == "" {
		return fmt.Errorf("name is required")
	}
	res, err := q.ExecContext(ctx, `UPDATE person SET name = $2, aliases = $3, heard_as = $4, say_as = $5, relationship = $6,
		pronouns = $7, gender_identity = $8, notes_md = $9, updated_at = now() WHERE id = $1`,
		p.ID, p.Name, p.Aliases, p.HeardAs, p.SayAs, p.Relationship, p.Pronouns, p.GenderIdentity, p.NotesMd)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePerson(ctx context.Context, id int64) error {
	_, err := tbl.Person.DELETE().WHERE(tbl.Person.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// PersonFields are a person suggestion's proposed changes. For a new person they are
// the whole profile. For an existing one, non-empty strings replace, lists are added
// to, and Notes is appended as a paragraph, or replaces the notes when NotesMode is
// "replace".
type PersonFields struct {
	Name           string   `json:"name"`
	Aliases        []string `json:"aliases"`
	HeardAs        []string `json:"heard_as"`
	SayAs          string   `json:"say_as"`
	Relationship   string   `json:"relationship"`
	Pronouns       string   `json:"pronouns"`
	GenderIdentity string   `json:"gender_identity"`
	Notes          string   `json:"notes"`
	// NotesMode is "replace" when Notes is the whole rewritten notes; anything else adds.
	NotesMode string `json:"notes_mode,omitempty"`
}

// Merge applies f to p as described on PersonFields.
func (f PersonFields) Merge(p Person) Person {
	set := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	if old := p.Name; strings.TrimSpace(f.Name) != "" && !strings.EqualFold(old, strings.TrimSpace(f.Name)) && old != "" {
		// A corrected name keeps the old spelling as something dictation may produce.
		p.HeardAs = append(p.HeardAs, old)
	}
	set(&p.Name, f.Name)
	set(&p.SayAs, f.SayAs)
	set(&p.Relationship, f.Relationship)
	set(&p.Pronouns, f.Pronouns)
	set(&p.GenderIdentity, f.GenderIdentity)
	p.Aliases = cleanList(p.Aliases, f.Aliases)
	p.HeardAs = cleanList(p.HeardAs, f.HeardAs)
	if f.NotesMode == "replace" {
		p.NotesMd = strings.TrimSpace(f.Notes)
	} else if n := strings.TrimSpace(f.Notes); n != "" {
		if prev := strings.TrimSpace(p.NotesMd); prev != "" {
			n = prev + "\n\n" + n
		}
		p.NotesMd = n
	}
	return p.Clean()
}

// applyIdentity merges an identity suggestion's non-empty fields into the profile.
func applyIdentity(ctx context.Context, tx *sql.Tx, raw json.RawMessage) error {
	var f Identity
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE profile SET
		name = COALESCE(NULLIF(btrim($1), ''), name), say_as = COALESCE(NULLIF(btrim($2), ''), say_as),
		pronouns = COALESCE(NULLIF(btrim($3), ''), pronouns), gender_identity = COALESCE(NULLIF(btrim($4), ''), gender_identity),
		assistant_name = COALESCE(NULLIF(btrim($5), ''), assistant_name), updated_at = now() WHERE id = 1`,
		f.Name, f.SayAs, f.Pronouns, f.GenderIdentity, f.AssistantName)
	return err
}

// applyPerson creates the suggested person, or merges the fields into the existing one.
func applyPerson(ctx context.Context, tx *sql.Tx, personID *int64, raw json.RawMessage) error {
	var f PersonFields
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	if personID == nil {
		_, err := createPerson(ctx, tx, f.Merge(Person{}))
		return err
	}
	var cur Person
	if err := SELECT(personCols).FROM(tbl.Person).WHERE(tbl.Person.ID.EQ(Int64(*personID))).FOR(UPDATE()).QueryContext(ctx, tx, &cur); err != nil {
		return notFound(err)
	}
	return updatePerson(ctx, tx, f.Merge(cur))
}

// trailingQualifier is a parenthetical or possessive after a name: "Niamh (lately)", "Niamh's".
var trailingQualifier = regexp.MustCompile(`\s*\([^)]*\)\s*$|['’]s$`)

// MatchPerson finds who text (a feeling's "about", say) refers to. Rules run in
// order, and the first that picks out exactly one person wins: the name, an
// alias or a misheard spelling; the same without a trailing qualifier; the first
// word of a name; the relationship. Text that fits two people matches no one.
func MatchPerson(people []Person, text string) *Person {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil
	}
	bare := strings.TrimSpace(trailingQualifier.ReplaceAllString(text, ""))
	relation := strings.TrimPrefix(bare, "my ")
	rules := []func(p Person) bool{
		func(p Person) bool { return knownAs(p, text) },
		func(p Person) bool { return bare != text && knownAs(p, bare) },
		func(p Person) bool {
			w := strings.Fields(strings.ToLower(p.Name))
			return len(w) > 1 && w[0] == bare
		},
		func(p Person) bool {
			return relation != "" && strings.EqualFold(strings.TrimSpace(p.Relationship), relation)
		},
	}
	for _, rule := range rules {
		var found *Person
		n := 0
		for i := range people {
			if rule(people[i]) {
				found = &people[i]
				n++
			}
		}
		if n == 1 {
			return found
		}
		if n > 1 {
			return nil
		}
	}
	return nil
}

func knownAs(p Person, text string) bool {
	return slices.ContainsFunc(append(append([]string{p.Name}, p.Aliases...), p.HeardAs...), func(n string) bool {
		return strings.EqualFold(strings.TrimSpace(n), text)
	})
}
