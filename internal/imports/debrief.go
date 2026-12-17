package imports

import (
	"context"
	"fmt"
	"strings"

	"eddystone/internal/assistant"
	"eddystone/internal/database"
)

// Limits on the full text a debrief session carries. Past them, Eddy works from the
// summary and search. An hour-long session is about 50k characters.
const (
	debriefMaxChars    = 200_000
	debriefMaxMessages = 2000
	debriefMaxDays     = 7
)

// Render writes turns as "Speaker: text" lines, with a line naming each new day of a chat.
func Render(turns []Turn) string {
	var b strings.Builder
	lastDay := ""
	for _, t := range turns {
		if t.At != nil {
			if day := t.At.Format("Mon 2 Jan 2006"); day != lastDay {
				fmt.Fprintf(&b, "— %s —\n", day)
				lastDay = day
			}
		}
		b.WriteString(t.Speaker)
		b.WriteString(": ")
		b.WriteString(t.Text)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// debriefFits decides whether turns are small enough to give Eddy in full.
func debriefFits(kind database.DocumentKind, turns []Turn, text string) (bool, string) {
	if len(text) > debriefMaxChars {
		return false, fmt.Sprintf("it's too long to read in full (%d characters; the limit is %d)", len(text), debriefMaxChars)
	}
	if kind != database.DocumentKindConversation || len(turns) <= debriefMaxMessages {
		return true, ""
	}
	var first, last *Turn
	for i := range turns {
		if turns[i].At != nil {
			if first == nil {
				first = &turns[i]
			}
			last = &turns[i]
		}
	}
	if first != nil && last.At.Sub(*first.At).Hours() <= debriefMaxDays*24 {
		return true, ""
	}
	return false, fmt.Sprintf("the chat has %d messages over more than %d days (full text is limited to %d messages or %d days)",
		len(turns), debriefMaxDays, debriefMaxMessages, debriefMaxDays)
}

// Debrief returns a transcript's or conversation's full text, cleaned and with media
// filled in, when it's within the debrief limits.
func (p *Processor) Debrief(ctx context.Context, id int64) (assistant.DebriefText, error) {
	doc, err := p.Store.Document(ctx, id)
	if err != nil {
		return assistant.DebriefText{}, err
	}
	if doc.Kind != database.DocumentKindTranscript && doc.Kind != database.DocumentKindConversation {
		return assistant.DebriefText{}, fmt.Errorf("document %d is a %s, not a transcript or conversation", id, doc.Kind)
	}
	content, err := p.Store.DocumentContent(ctx, id)
	if err != nil {
		return assistant.DebriefText{}, err
	}
	turns, err := p.turns(ctx, doc, content)
	if err != nil {
		return assistant.DebriefText{}, err
	}
	text := Render(turns)
	full, reason := debriefFits(doc.Kind, turns, text)
	if !full {
		text = ""
	}
	return assistant.DebriefText{Text: text, Full: full, Reason: reason}, nil
}
