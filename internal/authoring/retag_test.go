package authoring

import (
	"slices"
	"testing"

	"eddystone/internal/library"
)

const retagSkill = `---
slug: x
title: "X"
framework: "Attachment theory (Attached, Levine & Heller)"
tags: ["avoidant attachment", "ACT", "behaviour-change", "avoidant"]
when_to_use: "When."
sources:
  - { author: "A", title: "B", location: "p. 1" }
---
framework: this line is body text and stays.
`

func TestRetagRewritesFrontMatterOnceAndIsIdempotent(t *testing.T) {
	m := TagMap{
		Frameworks: map[string]string{"Attachment theory (Attached, Levine & Heller)": "Attachment theory"},
		// Chained rename, a drop, and two tags that collapse into one.
		Tags: map[string]string{"avoidant attachment": "avoidant", "avoidant": "avoidance", "act": "", "behaviour-change": "behavior-change"},
	}
	s, err := library.Validate(retagSkill)
	if err != nil {
		t.Fatal(err)
	}
	framework, tags := m.Apply(s)
	if framework != "Attachment theory" || !slices.Equal(tags, []string{"avoidance", "behavior-change"}) {
		t.Fatalf("got %q %v", framework, tags)
	}
	md, err := RewriteFrontMatter(s.Markdown, framework, tags)
	if err != nil {
		t.Fatal(err)
	}
	again, err := library.Validate(md)
	if err != nil {
		t.Fatal(err)
	}
	if again.Body != s.Body {
		t.Fatalf("body changed: %q", again.Body)
	}
	if f2, t2 := m.Apply(again); f2 != framework || !slices.Equal(t2, tags) {
		t.Fatalf("second pass changed %q %v", f2, t2)
	}
}
