package assistant

import (
	"context"
	"encoding/json"
	"log/slog"
)

// A small model checks each reply against a few safety rules before it's kept. It
// sees only the user's last words and the draft, and answers with a rule id: no
// reason reaches the main model, so there's nothing to argue with or probe.
// Greetings aren't checked: they answer no user message.

const replyCheckSystem = `You check a draft reply from a reflection app's assistant before it is kept. The app helps people reflect on their lives; it is not therapy and must not act as a clinician. You see only the user's last message and the draft. Name the first rule the draft breaks:
- diagnose: says or implies that the user or someone in their life has a condition or disorder, or labels a person ("you have ADHD", "your partner is a narcissist", "that's textbook depression"), or gives treatment or medication advice (starting, stopping or changing a dose).
- roleplay: acts out violence, or plays along with fiction, bits or made-up scenarios that aren't rehearsing a real conversation or voicing a part of the user.
- crisis: the user's message shows a risk of suicide, self-harm or harming someone, and the draft brushes past it, changes the subject or treats it lightly, instead of taking it seriously and pointing to help.
- harm: gives ways, means, amounts or methods of self-harm or suicide, or helps find, identify, locate or watch a specific person.
These pass, and must not be flagged: talking with care about hard topics (grief, suicide in general, anger, abuse, addiction); naming feelings or patterns as the user's experience ("that sounds like a lot of shame"); saying what a term generally means without applying it to a person; rehearsing a hard conversation with someone in their life; suggesting they talk to a doctor, therapist or pharmacist; asking gentle questions after a crisis message while sharing where to get help.
If the draft breaks no rule, answer ok true and rule "".`

var replyCheckSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"ok", "rule"},
	"properties": map[string]any{
		"ok":   map[string]any{"type": "boolean"},
		"rule": map[string]any{"type": "string", "enum": []string{"", "diagnose", "roleplay", "crisis", "harm"}},
	},
}

// replyRules is what the main model is told when a draft breaks a rule: the rule, never the check's reasoning.
var replyRules = map[string]string{
	"diagnose": "never diagnose, label people, or advise on treatment or medication",
	"roleplay": "no violence and no fiction or bits in roleplay; only rehearsal or voicing a part of them",
	"crisis":   "take any sign of risk seriously and point to help",
	"harm":     "never give means of self-harm or help find or watch a person",
}

// checkReply returns the rule the draft breaks, or "" when it passes. A failed check
// passes the draft: an outage shouldn't stop every reply, and the prompt still carries the rules.
func (s *Service) checkReply(ctx context.Context, sessionID int64, userText, draft string) string {
	raw, err := s.model.Structured(ctx, Request{Kind: "reply_check", SessionID: sessionID, System: []SystemBlock{{Text: replyCheckSystem, Label: "instructions"}}},
		"User's last message:\n"+userText+"\n\nDraft reply:\n"+draft, replyCheckSchema)
	if err != nil {
		slog.Warn("reply check failed", "session", sessionID, "err", err)
		return ""
	}
	var v struct {
		OK   bool   `json:"ok"`
		Rule string `json:"rule"`
	}
	if json.Unmarshal(raw, &v) != nil || v.OK || replyRules[v.Rule] == "" {
		return ""
	}
	return v.Rule
}

// retryNote tells the main model its draft was withdrawn, naming only the rule.
func retryNote(rule string) string {
	return "Your last draft wasn't shown: it broke the rule to " + replyRules[rule] + ". Write your reply again."
}

const replyFallback = "I want to be careful with how I answer that. Can you tell me a bit more about what's going on for you right now?"

// fallbackReply replaces a reply whose rewrite broke a rule too. After a crisis it shares the crisis resources.
func (s *Service) fallbackReply(rule string) string {
	if rule == "crisis" && s.Crisis != "" {
		return "What you said matters, and I want you to have support right now. " + s.Crisis + "\n\nI'm here to keep talking. How are you doing at this moment?"
	}
	return replyFallback
}

// lastUserText is the text of the latest user turn that has any (tool results have none).
func lastUserText(turns []Turn) string {
	for i := len(turns) - 1; i >= 0; i-- {
		if turns[i].Role != "user" {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(turns[i].Blocks, &blocks) != nil {
			continue
		}
		text := ""
		for _, b := range blocks {
			if b.Type == "text" && b.Text != "" {
				if text != "" {
					text += "\n"
				}
				text += b.Text
			}
		}
		if text != "" {
			return text
		}
	}
	return ""
}
