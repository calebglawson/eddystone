package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"eddystone/internal/database"
	"eddystone/internal/library"
)

func TestFindSkills(t *testing.T) {
	model := &fakeModel{structured: json.RawMessage(`{"slugs":["made-up","stop","stop"]}`)}
	store := testStore(t)
	s := &Service{store: store, lib: testLibrary(t), model: model}
	ctx := context.Background()
	// Other tests leave commitments for this skill behind; start its record from nothing.
	if _, err := testSQL(t).ExecContext(ctx, `DELETE FROM commitment WHERE skill_slug = 'stop'`); err != nil {
		t.Fatal(err)
	}
	stop := "stop"
	for _, f := range []struct {
		status, outcome string
		help            int16
	}{{"done", "Worked at the family dinner.", 4}, {"dropped", "Kept forgetting it mid-argument.", 0}} {
		c, err := store.AddCommitment(ctx, &stop, "Use STOP before replying", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.Status, c.OutcomeMd = database.CommitmentStatus(f.status), &f.outcome
		if f.help > 0 {
			c.Helpfulness = &f.help
		}
		if _, err := store.UpdateCommitment(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	var events []Event
	out, err := s.findSkills(context.Background(), 7, json.RawMessage(`{"need":"pausing before an angry reply"}`), func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	// Unknown and repeated slugs are dropped; the match comes back in full.
	if strings.Count(out, "<skill slug=\"stop\"") != 1 || !strings.Contains(out, "Stop, step back, observe, proceed.") || strings.Contains(out, "made-up") {
		t.Errorf("result = %s", out)
	}
	// Their own record comes with the skill; the dropped one is the latest.
	if !strings.Contains(out, `Their record with this skill: done 1, dropped 1; helpfulness 4.0/5 from 1 rating; latest dropped on `) ||
		!strings.Contains(out, `"Kept forgetting it mid-argument."`) {
		t.Errorf("record missing from result = %s", out)
	}
	req := model.reqs[0]
	if req.Kind != "skill_search" || !req.System[0].Cache || !strings.Contains(req.System[0].Text, "- stop | STOP | DBT") || model.prompts[0] != "Need: pausing before an angry reply" {
		t.Errorf("search request = %+v, prompt %q", req, model.prompts[0])
	}
	if len(events) != 1 || events[0].Text != "Found in the library: STOP" {
		t.Errorf("events = %+v", events)
	}

	model.structured = json.RawMessage(`{"slugs":[]}`)
	if out, _ := s.findSkills(context.Background(), 7, json.RawMessage(`{"need":"x"}`), func(Event) {}); !strings.Contains(out, "Nothing in the library fits") {
		t.Errorf("no-match result = %s", out)
	}
}

// An idea comes back from find_skills marked as one, and can't be a commitment's skill.
func TestFindSkillsIdea(t *testing.T) {
	idea, err := library.Validate("---\nslug: abandonment\ntitle: Abandonment\nframework: Schema Therapy\ntags: [schemas]\nwhen_to_use: Expecting people close to you to leave.\nsources:\n  - { author: A. Writer, title: A Book, location: \"pp. 28-29\" }\n---\n## Purpose\nThe sense that people close to you will leave.\n")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.NewStore(context.Background(), []library.Skill{idea}, func(context.Context) (library.Authored, error) { return library.Authored{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{structured: json.RawMessage(`{"slugs":["abandonment"]}`)}
	s := &Service{store: testStore(t), lib: lib, model: model}
	out, err := s.findSkills(context.Background(), 7, json.RawMessage(`{"need":"understanding a fear that people will leave"}`), func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "# Abandonment (idea)\n") || !strings.Contains(model.reqs[0].System[0].Text, "- abandonment | Abandonment (idea) |") {
		t.Errorf("result = %s\nindex = %s", out, model.reqs[0].System[0].Text)
	}
	_, err = s.proposeCommitment(context.Background(), 7, json.RawMessage(`{"description":"Notice it","skill_slug":"abandonment","due_on":null,"due_time":null,"goal_id":null}`), func(Event) {})
	if err == nil || !strings.Contains(err.Error(), "is an idea") {
		t.Errorf("commitment linked to an idea: err = %v", err)
	}
}
