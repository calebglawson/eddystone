package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"eddystone/internal/database"
)

// undiscussedWindow is how far back a new transcript or conversation counts as
// something to offer a debrief of.
const undiscussedWindow = 7 * 24 * time.Hour

// declinesBeforeAsking is how many offers in a row may go untaken before Eddy asks
// whether to keep offering.
const declinesBeforeAsking = 3

// DebriefText is a document's full text for a debrief session, or why it's left out.
type DebriefText struct {
	Text   string
	Full   bool
	Reason string
}

// DebriefSource reads a transcript's or conversation's full text (imports.Processor).
type DebriefSource interface {
	Debrief(ctx context.Context, documentID int64) (DebriefText, error)
}

// Debrief is the document a session talks through.
type Debrief struct {
	Doc  database.Document
	Text DebriefText
}

// debriefContext fills what the prompt needs about debriefs: the one this session
// talks through, the one its greeting offered, what's new, and whether to ask about offers.
func (s *Service) debriefContext(ctx context.Context, c *Context, sess database.Session) error {
	if sess.DocumentID != nil {
		doc, err := s.store.Document(ctx, *sess.DocumentID)
		if err != nil {
			return err
		}
		d := &Debrief{Doc: doc, Text: DebriefText{Reason: "the full text isn't available here"}}
		if s.Debriefs != nil {
			if d.Text, err = s.Debriefs.Debrief(ctx, doc.ID); err != nil {
				return err
			}
		}
		c.Debrief = d
	}
	if c.Setup {
		return nil
	}
	offered, err := s.store.DebriefOfferedIn(ctx, sess.ID)
	if err != nil {
		return err
	}
	if offered != nil && (sess.DocumentID == nil || *sess.DocumentID != *offered) {
		if doc, err := s.store.Document(ctx, *offered); err == nil {
			c.OfferedDebrief = &doc
		}
	}
	if c.Undiscussed, err = s.store.UndiscussedDocuments(ctx, s.now().Add(-undiscussedWindow)); err != nil {
		return err
	}
	prefs, err := s.store.Preferences(ctx)
	if err != nil {
		return err
	}
	if prefs.DebriefOffers {
		n, err := s.store.DeclinedDebriefOffers(ctx, sess.ID)
		if err != nil {
			return err
		}
		c.AskAboutDebriefOffers = n >= declinesBeforeAsking
	}
	return nil
}

// offerDebrief records, before a regular session's greeting, an offer to debrief the
// newest transcript or conversation nobody has talked through or been offered yet.
func (s *Service) offerDebrief(ctx context.Context, sess database.Session) error {
	if sess.Kind == database.SessionKindSetup {
		return nil
	}
	prefs, err := s.store.Preferences(ctx)
	if err != nil || !prefs.DebriefOffers {
		return err
	}
	if offered, err := s.store.DebriefOfferedIn(ctx, sess.ID); err != nil || offered != nil {
		return err
	}
	docs, err := s.store.UndiscussedDocuments(ctx, s.now().Add(-undiscussedWindow))
	if err != nil || len(docs) == 0 {
		return err
	}
	return s.store.AddDebriefOffer(ctx, sess.ID, docs[0].ID)
}

func docLabel(id int64, kind, title string, on *database.Day) string {
	when := "undated"
	if on != nil {
		when = on.Format("Mon 2006-01-02")
	}
	what := map[string]string{"transcript": "therapy session", "conversation": "conversation"}[kind]
	return fmt.Sprintf("#%d %s %q (%s)", id, what, title, when)
}

// debriefBlock is the document a debrief session talks through. It stays the same for
// the session, so it is cached.
func debriefBlock(d *Debrief) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<debrief>\nThis session is a debrief of %s.\n", docLabel(d.Doc.ID, string(d.Doc.Kind), d.Doc.Title, d.Doc.OccurredOn))
	if d.Doc.Digest != nil {
		digest, _ := json.Marshal(d.Doc.Digest)
		fmt.Fprintf(&b, "\n<summary>\n%s\n</summary>\n", digest)
	}
	if d.Text.Full {
		fmt.Fprintf(&b, "\n<full_text>\n%s\n</full_text>\n", d.Text.Text)
	} else {
		fmt.Fprintf(&b, "\nThe full text isn't here: %s. Work from the summary, and use search_history for specific moments.\n", d.Text.Reason)
	}
	b.WriteString("</debrief>")
	return b.String()
}

// debriefNotes is the part of the recent block about debriefs.
func debriefNotes(c Context) string {
	var b strings.Builder
	if c.OfferedDebrief != nil {
		d := c.OfferedDebrief
		fmt.Fprintf(&b, "\n\n<offered_debrief>This session opened with an offer to talk through %s. If they want to, call start_debrief with it.</offered_debrief>",
			docLabel(d.ID, string(d.Kind), d.Title, d.OccurredOn))
	}
	if len(c.Undiscussed) > 0 {
		b.WriteString("\n\n<not_yet_discussed>\n")
		for _, d := range c.Undiscussed {
			b.WriteString("- ")
			b.WriteString(docLabel(d.ID, d.Kind, d.Title, d.OccurredOn))
			b.WriteString("\n")
		}
		b.WriteString("</not_yet_discussed>")
	}
	if c.AskAboutDebriefOffers {
		fmt.Fprintf(&b, "\n\n<debrief_offers>They haven't taken up the last %d offers to debrief. Once in this session, at a natural moment, ask whether they'd like you to keep offering when a new session or conversation comes in, and call set_debrief_offers with their answer.</debrief_offers>", declinesBeforeAsking)
	}
	return b.String()
}

func (s *Service) startDebrief(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		DocumentID int64 `json:"document_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	d, err := s.store.Document(ctx, in.DocumentID)
	if err != nil || d.Status != database.DocumentStatusDigested || (d.Kind != database.DocumentKindTranscript && d.Kind != database.DocumentKindConversation) {
		return "", fmt.Errorf("no summarized transcript or conversation with id %d", in.DocumentID)
	}
	if err := s.store.SetSessionDocument(ctx, sessionID, d.ID); err != nil {
		return "", err
	}
	emit(Event{Type: "tool", Text: fmt.Sprintf("Opened %q to talk through", d.Title)})
	if s.Debriefs == nil {
		return "Started. Only the summary is available; it's now in debrief.", nil
	}
	t, err := s.Debriefs.Debrief(ctx, d.ID)
	if err != nil {
		return "", err
	}
	if !t.Full {
		return fmt.Sprintf("Started, but the full text isn't available: %s. The summary is now in debrief; use search_history for specific moments.", t.Reason), nil
	}
	return "Started. Its full text is now in debrief.", nil
}

func (s *Service) setDebriefOffers(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if err := s.store.SetDebriefOffers(ctx, in.Enabled); err != nil {
		return "", err
	}
	if in.Enabled {
		emit(Event{Type: "tool", Text: "Debrief offers on"})
		return "Saved: you'll offer a debrief when a new session or conversation comes in.", nil
	}
	emit(Event{Type: "tool", Text: "Debrief offers off"})
	return "Saved: no more debrief offers. They can still ask for one any time, or ask you to start offering again.", nil
}
