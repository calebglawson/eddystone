// Package library loads the skill library: one Markdown file per skill with YAML
// front-matter. Files the user loads are the built-in skills (the repo ships none); the
// database adds authored ones and may override (edit) or retire any skill by slug.
package library

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Source struct {
	Author   string `yaml:"author" json:"author"`
	Title    string `yaml:"title" json:"title"`
	Location string `yaml:"location,omitempty" json:"location,omitempty"`
}

type Skill struct {
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Framework string   `json:"framework"`
	Tags      []string `json:"tags"`
	WhenToUse string   `json:"when_to_use"`
	Sources   []Source `json:"sources"`
	Body      string   `json:"body"`
	// Idea marks an entry without steps: an idea a book defines (a schema, a style, a list
	// of needs) rather than a skill to practice. Derived from Body, never declared.
	Idea bool `json:"idea"`
	// Authored marks skills written in the app rather than shipped as files.
	Authored bool `json:"authored"`
	// Edited marks a built-in skill whose text was changed in the app.
	Edited bool `json:"edited"`
	// Markdown is the full source text, front-matter included, for editing.
	Markdown string `json:"-"`
}

// frontMatter is a skill file's YAML header.
type frontMatter struct {
	Slug      string   `yaml:"slug"`
	Title     string   `yaml:"title"`
	Framework string   `yaml:"framework"`
	Tags      []string `yaml:"tags"`
	WhenToUse string   `yaml:"when_to_use"`
	Sources   []Source `yaml:"sources"`
}

type Library struct {
	skills  []Skill
	bySlug  map[string]int
	retired map[string]string // slug -> the skill it was merged into, or ""
}

// Retired reports whether slug was removed from the library, and the skill it was merged into if any.
func (l *Library) Retired(slug string) (mergedInto string, ok bool) {
	mergedInto, ok = l.retired[slug]
	return mergedInto, ok
}

// ErrNoSkills means a folder holds no skill files. The main library folder may be empty (the
// library starts empty); an extra folder listed in the config may not.
var ErrNoSkills = errors.New("no skill files")

// Load reads every *.md in dir. Any invalid file fails the whole load, naming the file.
func Load(dir string) ([]Skill, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("%w in %s", ErrNoSkills, dir)
	}
	var out []Skill
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		s, err := Validate(string(data))
		if err == nil && s.Slug+".md" != filepath.Base(p) {
			err = fmt.Errorf("slug %q must match file name", s.Slug)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		out = append(out, s)
	}
	return out, nil
}

// New builds a library from seed skills (files) and authored ones (the database).
// A slug may appear only once across both.
func New(seed, authored []Skill) (*Library, error) {
	lib := &Library{bySlug: map[string]int{}, retired: map[string]string{}}
	for _, group := range [][]Skill{seed, authored} {
		for _, s := range group {
			if _, dup := lib.bySlug[s.Slug]; dup {
				return nil, fmt.Errorf("duplicate slug %q", s.Slug)
			}
			lib.bySlug[s.Slug] = len(lib.skills)
			lib.skills = append(lib.skills, s)
		}
	}
	sort.Slice(lib.skills, func(i, j int) bool {
		a, b := lib.skills[i], lib.skills[j]
		if a.Framework != b.Framework {
			return a.Framework < b.Framework
		}
		return a.Slug < b.Slug
	})
	for i, s := range lib.skills {
		lib.bySlug[s.Slug] = i
	}
	return lib, nil
}

// Validate parses one skill file's text and checks the required fields.
func Validate(markdown string) (Skill, error) {
	data := []byte(strings.ReplaceAll(markdown, "\r\n", "\n"))
	rest, ok := bytes.CutPrefix(data, []byte("---\n"))
	if !ok {
		return Skill{}, fmt.Errorf("missing front-matter")
	}
	front, body, ok := bytes.Cut(rest, []byte("\n---\n"))
	if !ok {
		return Skill{}, fmt.Errorf("unterminated front-matter")
	}
	var fm frontMatter
	dec := yaml.NewDecoder(bytes.NewReader(front))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil {
		return Skill{}, fmt.Errorf("bad front-matter: %w", err)
	}
	if fm.Tags == nil {
		fm.Tags = []string{}
	}
	s := Skill{Slug: fm.Slug, Title: fm.Title, Framework: fm.Framework, Tags: fm.Tags, WhenToUse: fm.WhenToUse, Sources: fm.Sources}
	s.Body = strings.TrimSpace(string(body))
	s.Idea = !hasSteps(s.Body)
	s.Markdown = string(data)
	switch {
	case !slugPattern.MatchString(s.Slug):
		return Skill{}, fmt.Errorf("slug must be lowercase letters, digits and hyphens")
	case s.Title == "" || s.Framework == "" || s.WhenToUse == "":
		return Skill{}, fmt.Errorf("title, framework and when_to_use are required")
	case len(s.Sources) == 0:
		return Skill{}, fmt.Errorf("at least one source is required")
	case s.Body == "":
		return Skill{}, fmt.Errorf("body is empty")
	}
	return s, nil
}

// hasSteps reports whether body has a "## Steps" section with something in it.
func hasSteps(body string) bool {
	_, after, ok := strings.Cut("\n"+body, "\n## Steps\n")
	if !ok {
		return false
	}
	if i := strings.Index(after, "\n## "); i >= 0 {
		after = after[:i]
	} else if strings.HasPrefix(after, "## ") {
		after = ""
	}
	return strings.TrimSpace(after) != ""
}

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (l *Library) All() []Skill { return l.skills }

func (l *Library) Get(slug string) (Skill, bool) {
	i, ok := l.bySlug[slug]
	if !ok {
		return Skill{}, false
	}
	return l.skills[i], true
}

// RenderIndex lists the library one line per skill, without bodies, for the
// system prompt; full entries are fetched with RenderSkill. Output depends only
// on the library, so it is stable across requests and caches.
func (l *Library) RenderIndex() string {
	var b strings.Builder
	for _, s := range l.skills {
		fmt.Fprintf(&b, "- %s | %s | %s | when: %s | tags: %s\n", s.Slug, s.Label(), s.Framework, s.WhenToUse, strings.Join(s.Tags, ", "))
	}
	return b.String()
}

// Label is the title as Eddy sees it, marking an idea so it is explained, never practiced.
func (s Skill) Label() string {
	if s.Idea {
		return s.Title + " (idea)"
	}
	return s.Title
}

// RenderSkill is one skill's full entry: metadata, sources and body.
func RenderSkill(s Skill) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<skill slug=%q framework=%q>\n# %s\nWhen to use: %s\nTags: %s\nSources: ", s.Slug, s.Framework, s.Label(), s.WhenToUse, strings.Join(s.Tags, ", "))
	for i, src := range s.Sources {
		if i > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "%s, %s", src.Author, src.Title)
		if src.Location != "" {
			fmt.Fprintf(&b, " (%s)", src.Location)
		}
	}
	fmt.Fprintf(&b, "\n\n%s\n</skill>\n", s.Body)
	return b.String()
}
