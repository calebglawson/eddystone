package library

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const valid = `---
slug: stop
title: STOP
framework: DBT
tags: [distress]
when_to_use: About to act on an urge.
sources:
  - { author: Marsha Linehan, title: DBT Skills Training Manual, location: "Distress Tolerance Handout 4" }
---
## Steps
Stop. Take a step back. Observe. Proceed mindfully.
`

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "stop.md", valid)
	skills, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := New(skills, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := lib.Get("stop")
	if !ok || s.Framework != "DBT" || !strings.Contains(s.Body, "Observe") || s.Sources[0].Location == "" {
		t.Fatalf("parsed skill = %+v", s)
	}

	for name, body := range map[string]string{
		"noslug.md":   strings.Replace(valid, "slug: stop\n", "", 1),
		"mismatch.md": valid,
		"badyaml.md":  strings.Replace(valid, "tags: [distress]", "tags: [distress", 1),
	} {
		bad := t.TempDir()
		write(t, bad, name, body)
		if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: want error naming the file, got %v", name, err)
		}
	}
}

// The shipped seed library must always load.
func TestSeedLibraryLoads(t *testing.T) {
	if _, err := Load("../../library/skills"); err != nil {
		t.Fatal(err)
	}
}

func TestNewRejectsDuplicateSlug(t *testing.T) {
	s, err := Validate(valid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New([]Skill{s}, []Skill{s}); err == nil {
		t.Error("authored skill with a seed slug should be rejected")
	}
}

func TestRenderIndexAndSkill(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "stop.md", valid)
	skills, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := New(skills, nil)
	if err != nil {
		t.Fatal(err)
	}
	idx := lib.RenderIndex()
	if !strings.Contains(idx, "- stop | STOP | DBT | when: About to act on an urge.") || strings.Contains(idx, "Observe") {
		t.Errorf("index = %q", idx)
	}
	full := RenderSkill(skills[0])
	if !strings.Contains(full, "Proceed mindfully") || !strings.Contains(full, "Distress Tolerance Handout 4") {
		t.Errorf("entry = %q", full)
	}
}

// An approved row with a built-in's slug replaces the file's version, and a retired slug is left out.
func TestStoreOverridesAndRetires(t *testing.T) {
	md := func(slug, title string) string {
		return "---\nslug: " + slug + "\ntitle: " + title + "\nframework: DBT\ntags: [x]\nwhen_to_use: W.\nsources:\n  - { author: A, title: B }\n---\nBody.\n"
	}
	var seed []Skill
	for _, s := range []string{"stop", "tipp"} {
		sk, err := Validate(md(s, s))
		if err != nil {
			t.Fatal(err)
		}
		seed = append(seed, sk)
	}
	src := func(context.Context) (Authored, error) {
		return Authored{Markdown: []string{md("stop", "STOP, edited")}, Retired: map[string]string{"tipp": "stop"}}, nil
	}
	st, err := NewStore(context.Background(), seed, src)
	if err != nil {
		t.Fatal(err)
	}
	lib := st.Get()
	if s, ok := lib.Get("stop"); !ok || s.Title != "STOP, edited" || !s.Edited || s.Authored {
		t.Errorf("stop = %+v", s)
	}
	if _, ok := lib.Get("tipp"); ok || len(lib.All()) != 1 {
		t.Errorf("retired tipp still listed: %d skills", len(lib.All()))
	}
	if into, ok := lib.Retired("tipp"); !ok || into != "stop" {
		t.Errorf("Retired(tipp) = %q, %v", into, ok)
	}
}
