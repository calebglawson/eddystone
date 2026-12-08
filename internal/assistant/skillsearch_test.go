package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestFindSkills(t *testing.T) {
	model := &fakeModel{structured: json.RawMessage(`{"slugs":["made-up","stop","stop"]}`)}
	s := &Service{lib: testLibrary(t), model: model}
	var events []Event
	out, err := s.findSkills(context.Background(), 7, json.RawMessage(`{"need":"pausing before an angry reply"}`), func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	// Unknown and repeated slugs are dropped; the match comes back in full.
	if strings.Count(out, "<skill slug=\"stop\"") != 1 || !strings.Contains(out, "Stop, step back, observe, proceed.") || strings.Contains(out, "made-up") {
		t.Errorf("result = %s", out)
	}
	req := model.reqs[0]
	if req.Kind != "skill_search" || !req.System[0].Cache || !strings.Contains(req.System[0].Text, "- stop | STOP | DBT") || model.prompts[0] != "Need: pausing before an angry reply" {
		t.Errorf("search request = %+v, prompt %q", req, model.prompts[0])
	}
	if len(events) != 1 || events[0].Text != "Found skills: STOP" {
		t.Errorf("events = %+v", events)
	}

	model.structured = json.RawMessage(`{"slugs":[]}`)
	if out, _ := s.findSkills(context.Background(), 7, json.RawMessage(`{"need":"x"}`), func(Event) {}); !strings.Contains(out, "No library skill fits") {
		t.Errorf("no-match result = %s", out)
	}
}
