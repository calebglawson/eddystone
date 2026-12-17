package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// stepModel runs one step per Chat, so a test can act (join) while a call is in flight.
type stepModel struct {
	*fakeModel
	steps []func(ctx context.Context, onText func(string)) (Reply, error)
}

func (m *stepModel) Chat(ctx context.Context, req Request, onText func(string)) (Reply, error) {
	m.reqs = append(m.reqs, req)
	step := m.steps[0]
	m.steps = m.steps[1:]
	return step(ctx, onText)
}

// lastUser is the text of the last user turn a request sent.
func lastUser(req Request) string {
	var blocks []struct{ Type, Text string }
	_ = json.Unmarshal(req.Turns[len(req.Turns)-1].Blocks, &blocks)
	var out []string
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, b.Text)
		}
	}
	return strings.Join(out, " | ")
}

func TestJoinTalkOver(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	setup := func(steps ...func(context.Context, func(string)) (Reply, error)) (*Service, *stepModel, int64, *[]Event) {
		m := &stepModel{fakeModel: &fakeModel{}, steps: steps}
		svc := NewService(store, testLibrary(t), testInstruments(t), m)
		sess, err := store.CreateSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = store.DeleteSession(context.Background(), sess.ID) })
		return svc, m, sess.ID, &[]Event{}
	}
	var svc *Service
	var id int64
	join := func(text string) {
		if !svc.Join(id, text, false) {
			t.Fatalf("Join(%q) found no running reply", text)
		}
	}

	t.Run("cuts a streaming call short and restarts it", func(t *testing.T) {
		var m *stepModel
		var evs *[]Event
		svc, m, id, evs = setup(
			func(ctx context.Context, onText func(string)) (Reply, error) {
				onText("So the first thing")
				join("actually, it was my manager")
				<-ctx.Done()
				return Reply{}, ctx.Err()
			},
			func(context.Context, func(string)) (Reply, error) { return textReply("Your manager, then."), nil },
		)
		if err := svc.Send(ctx, id, "My coworker snapped at me.", nil, false, func(e Event) { *evs = append(*evs, e) }); err != nil {
			t.Fatal(err)
		}
		if got := lastUser(m.reqs[1]); !strings.Contains(got, "My coworker snapped at me.") || !strings.Contains(got, "actually, it was my manager") {
			t.Errorf("restarted request's user turn = %q", got)
		}
		var kinds []string
		for _, e := range *evs {
			if e.Type == "rewind" || e.Type == "joined" {
				kinds = append(kinds, e.Type+":"+e.Text)
			}
		}
		if want := "rewind:So the first thing joined:actually, it was my manager"; strings.Join(kinds, " ") != want {
			t.Errorf("events = %v", kinds)
		}
	})

	t.Run("joins after a tool round", func(t *testing.T) {
		var m *stepModel
		svc, m, id, _ = setup(
			func(context.Context, func(string)) (Reply, error) {
				join("and she's my aunt") // the call finishes anyway: no restart
				return toolCall("t1", "read_person", `{"person_id":999999999}`), nil
			},
			func(context.Context, func(string)) (Reply, error) { return textReply("Your aunt."), nil },
		)
		if err := svc.Send(ctx, id, "Talking about Marisol again.", nil, false, func(Event) {}); err != nil {
			t.Fatal(err)
		}
		if len(m.reqs) != 2 || lastUser(m.reqs[1]) != "and she's my aunt" {
			t.Errorf("%d requests; second's user turn = %q", len(m.reqs), lastUser(m.reqs[len(m.reqs)-1]))
		}
	})

	t.Run("words before any of the reply was heard take its text back", func(t *testing.T) {
		var m *stepModel
		var evs *[]Event
		svc, m, id, evs = setup(
			func(_ context.Context, onText func(string)) (Reply, error) {
				onText("A short walk sounds good.")
				r := toolCall("t1", "read_person", `{"person_id":999999999}`)
				r.Text = "A short walk sounds good."
				r.Blocks = json.RawMessage(`[{"type":"text","text":"A short walk sounds good."},` + strings.TrimPrefix(string(r.Blocks), "["))
				if !svc.Join(id, "and maybe some stretching", true) {
					t.Fatal("no running reply to join")
				}
				return r, nil
			},
			func(_ context.Context, onText func(string)) (Reply, error) {
				onText("Walking and stretching, then.")
				return textReply("Walking and stretching, then."), nil
			},
		)
		if err := svc.Send(ctx, id, "I could take a walk after lunch.", nil, false, func(e Event) { *evs = append(*evs, e) }); err != nil {
			t.Fatal(err)
		}
		msgs, _ := store.Messages(ctx, id)
		var shape []string
		for _, msg := range msgs {
			shape = append(shape, string(msg.Role)+":"+msg.Text)
		}
		// The tool call and its result stay; the unheard sentence before it goes.
		if want := "user:I could take a walk after lunch. assistant: user: user:and maybe some stretching assistant:Walking and stretching, then."; strings.Join(shape, " ") != want {
			t.Errorf("messages = %q", shape)
		}
		if !strings.Contains(string(msgs[1].Blocks), `"tool_use"`) || strings.Contains(string(msgs[1].Blocks), `"text"`) {
			t.Errorf("retracted turn's blocks = %s", msgs[1].Blocks)
		}
		var kinds []string
		for _, e := range *evs {
			if e.Type == "rewind" || e.Type == "joined" || (e.Type == "text" && e.Text != "") {
				kinds = append(kinds, e.Type+":"+e.Text)
			}
		}
		// The next text starts afresh: no separator from the taken-back text.
		if want := "text:A short walk sounds good. rewind:A short walk sounds good. joined:and maybe some stretching text:Walking and stretching, then."; strings.Join(kinds, " ") != want {
			t.Errorf("events = %q", kinds)
		}
		if len(m.reqs) != 2 {
			t.Errorf("%d requests", len(m.reqs))
		}
	})

	t.Run("words at the end get one more round", func(t *testing.T) {
		var m *stepModel
		svc, m, id, _ = setup(
			func(context.Context, func(string)) (Reply, error) {
				join("oh, and thanks")
				return textReply("Glad it helped."), nil
			},
			func(context.Context, func(string)) (Reply, error) { return textReply("Anytime."), nil },
		)
		if err := svc.Send(ctx, id, "That helped.", nil, false, func(Event) {}); err != nil {
			t.Fatal(err)
		}
		msgs, _ := store.Messages(ctx, id)
		var shape []string
		for _, msg := range msgs {
			shape = append(shape, string(msg.Role)+":"+msg.Text)
		}
		if want := "user:That helped. assistant:Glad it helped. user:oh, and thanks assistant:Anytime."; strings.Join(shape, " ") != want || len(m.reqs) != 2 {
			t.Errorf("messages = %v (%d requests)", shape, len(m.reqs))
		}
		if svc.Join(id, "too late", false) {
			t.Error("Join succeeded with no reply running")
		}
	})
}
