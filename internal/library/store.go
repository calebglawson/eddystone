package library

import (
	"context"
	"sync/atomic"
)

// Authored is the library's database side: approved skills (new ones, or edits of
// built-ins under the same slug) and retired slugs, which are left out.
type Authored struct {
	Markdown []string
	Retired  map[string]string // slug -> merged into, or ""
}

// AuthoredSource reads the database side of the library.
type AuthoredSource func(ctx context.Context) (Authored, error)

// Store holds the current library and swaps in a new one on Reload, so
// approving, editing or retiring a skill takes effect without a restart.
type Store struct {
	seed     []Skill
	authored AuthoredSource
	cur      atomic.Pointer[Library]
}

func NewStore(ctx context.Context, seed []Skill, authored AuthoredSource) (*Store, error) {
	s := &Store{seed: seed, authored: authored}
	return s, s.Reload(ctx)
}

func (s *Store) Get() *Library { return s.cur.Load() }

// Reload rebuilds the library: built-in files, replaced by any approved row with the
// same slug, minus every retired slug.
func (s *Store) Reload(ctx context.Context) error {
	db, err := s.authored(ctx)
	if err != nil {
		return err
	}
	replaced := map[string]bool{}
	for slug := range db.Retired {
		replaced[slug] = true
	}
	authored := make([]Skill, 0, len(db.Markdown))
	for _, m := range db.Markdown {
		sk, err := Validate(m)
		if err != nil {
			return err
		}
		if s.IsSeed(sk.Slug) {
			sk.Edited = true
		} else {
			sk.Authored = true
		}
		replaced[sk.Slug] = true
		authored = append(authored, sk)
	}
	seed := make([]Skill, 0, len(s.seed))
	for _, sk := range s.seed {
		if !replaced[sk.Slug] {
			seed = append(seed, sk)
		}
	}
	lib, err := New(seed, authored)
	if err != nil {
		return err
	}
	for slug, into := range db.Retired {
		lib.retired[slug] = into
	}
	s.cur.Store(lib)
	return nil
}

// IsSeed reports whether slug belongs to a built-in skill file.
func (s *Store) IsSeed(slug string) bool {
	_, ok := s.SeedSkill(slug)
	return ok
}

// SeedSkill is the built-in file's version of a skill, as shipped, edits aside.
func (s *Store) SeedSkill(slug string) (Skill, bool) {
	for _, sk := range s.seed {
		if sk.Slug == slug {
			return sk, true
		}
	}
	return Skill{}, false
}
