package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

type Claude struct {
	client anthropic.Client
	model  string
	// calls overrides model and effort per Request.Kind.
	calls  map[string]CallSettings
	window int64
	// Debug, when set, keeps recent calls with their context parts (debug_usage).
	Debug   *UsageLog
	countMu sync.Mutex
	counts  map[string]int64
	// ShortCache keeps the profile and conversation cache for 5 minutes instead of an hour.
	ShortCache bool
}

// CallSettings picks the model and effort for one kind of call; empty fields keep the default.
type CallSettings struct {
	Model  string
	Effort string
}

// defaultEffort sets effort per Request.Kind; unlisted kinds run at high.
// note and memory replay the chat's turns, so they keep chat's top-level effort
// (a different one would miss the conversation's cache) and lower it with a
// per-message effort instead; see defaultTurnEffort.
var defaultEffort = map[string]string{
	"greeting":       "medium",
	"explain":        "medium",
	"reshape":        "medium",
	"import_digest":  "medium",
	"find_people":    "low",
	"identity":       "low",
	"person":         "low",
	"skill_overlap":  "medium",
	"skill_retag":    "low",
	"skill_search":   "low",
	"image_describe": "low",
	"web_lookup":     "medium",
	"web_screen":     "low",
}

// defaultTurnEffort is the per-message effort for kinds that replay the chat.
// calls.<kind>.effort overrides it; their top-level effort stays chat's.
var defaultTurnEffort = map[string]string{
	"note":   "low",
	"memory": "medium",
}

// defaultModel sends simple or bulk kinds to a cheaper model than Claude.model;
// calls.<kind>.model still overrides it.
var defaultModel = map[string]string{
	"image_describe": "claude-haiku-5-5",
	"import_digest":  "claude-sonnet-5-6",
	"find_people":    "claude-sonnet-5-6",
	"skill_overlap":  "claude-sonnet-5-6",
	"skill_retag":    "claude-sonnet-5-6",
	"skill_search":   "claude-haiku-5-5",
	"web_lookup":     "claude-sonnet-5-6",
	"web_screen":     "claude-haiku-5-5",
}

func NewClaude(apiKey, model string, calls map[string]CallSettings) *Claude {
	var opts []option.RequestOption
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	return &Claude{client: anthropic.NewClient(opts...), model: model, calls: calls}
}

// turnEffort is the per-message effort for kind, or "" for none.
func (c *Claude) turnEffort(kind string) string {
	e, ok := defaultTurnEffort[kind]
	if !ok {
		return ""
	}
	if o, ok := c.calls[kind]; ok && o.Effort != "" {
		e = o.Effort
	}
	return e
}

// settings resolves the model and effort for a kind of call. Kinds with a
// per-message effort (turnEffort) take chat's top-level effort, so they read
// the chat's cache; calls.<kind>.effort sets their per-message effort instead.
func (c *Claude) settings(kind string) (model string, effort anthropic.BetaOutputConfigEffort) {
	model, e := c.model, "high"
	if m, ok := defaultModel[kind]; ok {
		model = m
	}
	if d, ok := defaultEffort[kind]; ok {
		e = d
	}
	o := c.calls[kind]
	if o.Model != "" {
		model = o.Model
	}
	if o.Effort != "" {
		e = o.Effort
	}
	if _, ok := defaultTurnEffort[kind]; ok {
		_, effort = c.settings("chat")
		return model, effort
	}
	return model, anthropic.BetaOutputConfigEffort(e)
}

var noteSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"title", "summary_md", "themes", "feelings", "skills_discussed"},
	"properties": map[string]any{
		"title":      map[string]any{"type": "string", "description": "A short title for the session, 3-8 words."},
		"summary_md": map[string]any{"type": "string", "description": "What was explored, insights, and anything to pick up next time. Markdown, under 250 words, second person."},
		"themes":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Recurring patterns or topics, e.g. perfectionism, boundaries at work."},
		"feelings": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"name", "about", "intensity", "rated"},
			"properties": map[string]any{
				"name":  map[string]any{"type": "string", "description": "One plain feeling, lowercase, without who or what it's about: anger, guilt, shame, sadness, fear, anxiety, relief, hope, affirmed, ambivalent, lonely."},
				"about": map[string]any{"type": "string", "description": "Who or what the feeling is about: a person's name exactly as written in people (e.g. Priya), never a nickname, relationship or description; otherwise a short topic, or empty."},
				// The anchors follow the subjective units of distress scale (Wolpe, The Practice of Behavior Therapy, 1969), in our words.
				"intensity": map[string]any{"type": "integer", "description": "How strong it was, 0-10: 0 not at all; 1-3 mild, noticeable but manageable; 4-6 moderate, hard to set aside; 7-9 strong, takes over their attention; 10 as intense as it gets. Use the user's own number when they gave one; otherwise estimate from their words against these anchors."},
				"rated":     map[string]any{"type": "boolean", "description": "True only if the user gave this number themselves (e.g. 'about a 7'); false if you estimated it."},
			},
		}, "description": "Each feeling once; the same feeling about two people is two entries."},
		"skills_discussed": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Slugs of library skills discussed. Leave out techniques that aren't in the library."},
	},
}

// stopSchemaFailed ends a reply whose JSON or strict tool input never matched its
// schema. SDK v2.15.0 has no constant for it.
const stopSchemaFailed = "schema_enforcement_failed"

// tailText joins the blocks sent after the conversation (SystemBlock.Tail).
func tailText(system []SystemBlock) string {
	var tail []string
	for _, s := range system {
		if s.Tail {
			tail = append(tail, s.Text)
		}
	}
	return strings.Join(tail, "\n\n")
}

// tailTurn is the system turn that carries tailText. The model sees it only until
// the next user turn; after that it stays in the history, hidden and unbilled.
func tailTurn(text string) Turn {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	return Turn{Role: "system", Blocks: b, ClearAt: "next_user_message"}
}

func (c *Claude) params(req Request, extra ...Turn) (anthropic.BetaMessageNewParams, error) {
	var system []SystemBlock
	for _, s := range req.System {
		if !s.Tail {
			system = append(system, s)
		}
	}
	tail := tailText(req.System)
	turns := append([]Turn{}, req.Turns...)
	// With a tail, the cache breakpoint goes on the last stored turn instead of the
	// last block, so the next request (same turns plus more, new tail) reads it.
	explicit := tail != "" && len(turns) > 0
	if explicit {
		last, err := withCacheControl(turns[len(turns)-1], !c.ShortCache)
		if err != nil {
			return anthropic.BetaMessageNewParams{}, err
		}
		turns[len(turns)-1] = last
	}
	turns = append(turns, extra...)
	// Directly after the prompt's user turn, a system turn's effort sets this
	// reply's level without touching the cached prefix. It rides on the tail's
	// system turn when there is one: two system turns in a row aren't allowed.
	var turnCfg map[string]string
	if e := c.turnEffort(req.Kind); e != "" && len(extra) > 0 && turns[len(turns)-1].Role == "user" {
		turnCfg = map[string]string{"effort": e}
	}
	perTurn := turnCfg != nil
	if tail != "" {
		if n := len(turns); n > 0 && turns[n-1].Role == "user" {
			t := tailTurn(tail)
			if turnCfg != nil {
				// The API doesn't take clear_at with an effort; this turn is never replayed anyway.
				t.ClearAt, t.OutputConfig, turnCfg = "", turnCfg, nil
			}
			turns = append(turns, t)
		} else {
			// A system message must follow a user turn; otherwise keep it in the system prompt.
			system = append(system, SystemBlock{Text: tail})
		}
	}
	if turnCfg != nil {
		turns = append(turns, Turn{Role: "system", Blocks: json.RawMessage("[]"), OutputConfig: turnCfg})
	}
	// The SDK has no JSON decoder for a single message param, so the stored
	// wire-format turns are decoded through the request root.
	raw, err := json.Marshal(map[string]any{"messages": turns})
	if err != nil {
		return anthropic.BetaMessageNewParams{}, err
	}
	var p anthropic.BetaMessageNewParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("decode history: %w", err)
	}
	model, effort := c.settings(req.Kind)
	p.Model = model
	p.MaxTokens = 64000
	if !strings.HasPrefix(model, "claude-haiku") { // Haiku has no server-side fallback
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: effort}
	if perTurn {
		p.Betas = append(p.Betas, anthropic.AnthropicBetaMidConversationOutputConfig2026_07_01)
	}
	if slices.ContainsFunc(turns, func(t Turn) bool { return t.ClearAt != "" }) {
		p.Betas = append(p.Betas, anthropic.AnthropicBetaMidConversationSystemClearAt2026_08_21)
	}
	if hasAssistantTurn(turns) {
		// Some history does change: web tools go after a safety concern, a talk-over takes
		// text back, a restart rebuilds the profile. Drop the thinking that no longer fits
		// instead of failing the request.
		p.Betas = append(p.Betas, anthropic.AnthropicBetaThinkingBindingControls2026_08_01)
		p.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{
			BlockBinding: anthropic.BetaThinkingBlockBindingParam{PrefixMismatchBehavior: anthropic.BetaThinkingPrefixMismatchBehaviorDropBlock}}}
	}
	// A note replaying a chat sends the chat's tools too: tools come first in the
	// cached prefix, so without them nothing is read from the chat's cache.
	if len(req.Tools) > 0 {
		p.Tools = toolParams(req.Tools)
		if req.NoToolCalls {
			p.ToolChoice = anthropic.BetaToolChoiceUnionParam{OfNone: &anthropic.BetaToolChoiceNoneParam{}}
		}
	}
	if req.WebSearches > 0 {
		p.Tools = append(p.Tools, anthropic.BetaToolUnionParam{OfWebSearchTool20250305: &anthropic.BetaWebSearchTool20250305Param{
			MaxUses: anthropic.Int(int64(req.WebSearches)), AllowedDomains: req.WebAllowed, BlockedDomains: req.WebBlocked}})
	}
	if !explicit {
		p.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
	}
	for _, s := range system {
		b := anthropic.BetaTextBlockParam{Text: s.Text}
		if s.Cache {
			b.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
			// Hour-long entries must come before 5-minute ones, so the profile and
			// debrief follow the conversation breakpoint's TTL.
			if s.LongCache || (explicit && !c.ShortCache) {
				b.CacheControl.TTL = anthropic.BetaCacheControlEphemeralTTLTTL1h
			}
		}
		p.System = append(p.System, b)
	}
	return p, nil
}

func (c *Claude) Chat(ctx context.Context, req Request, onText func(string)) (Reply, error) {
	p, err := c.params(req)
	if err != nil {
		return Reply{}, err
	}

	stream := c.client.Beta.Messages.NewStreaming(ctx, p)
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return Reply{}, err
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok {
				onText(t.Text)
			}
		}
	}
	if err := stream.Err(); err != nil {
		return Reply{}, err
	}

	contextTokens := c.record(ctx, req, "", msg.Usage)
	logDropped(req, msg)
	if msg.StopReason == stopSchemaFailed {
		// Its tool calls may be cut off or malformed: none may run.
		return Reply{}, fmt.Errorf("reply stopped: %s", msg.StopReason)
	}
	blocks, err := json.Marshal(msg.ToParam().OfAssistant.Content)
	if err != nil {
		return Reply{}, err
	}
	r := Reply{Blocks: blocks, StopReason: string(msg.StopReason), ContextTokens: contextTokens}
	var text strings.Builder
	for _, b := range msg.Content {
		switch v := b.AsAny().(type) {
		case anthropic.BetaTextBlock:
			text.WriteString(v.Text)
		case anthropic.BetaToolUseBlock:
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: v.ID, Name: v.Name, Input: json.RawMessage(v.JSON.Input.Raw())})
		}
	}
	r.Text = text.String()
	return r, nil
}

func (c *Claude) Structured(ctx context.Context, req Request, prompt string, schema map[string]any) (json.RawMessage, error) {
	if len(req.Tools) == 0 {
		return c.structured(ctx, req, prompt, schema, true)
	}
	// Replaying a chat keeps its tools so the conversation is read from cache, but
	// the API won't combine strict tools with a JSON schema: ask for the JSON in
	// words, and fall back to the schema (no tools, uncached) if it doesn't parse.
	b, _ := json.Marshal(schema)
	out, err := c.structured(ctx, req, prompt+"\n\nDon't call any tools. Reply with only a JSON object, no other text, matching this JSON schema:\n"+string(b), schema, false)
	if err == nil {
		return out, nil
	}
	slog.Warn("structured reply without schema failed; retrying with it", "kind", req.Kind, "error", err)
	req.Tools = nil
	return c.structured(ctx, req, prompt, schema, true)
}

func (c *Claude) structured(ctx context.Context, req Request, prompt string, schema map[string]any, format bool) (json.RawMessage, error) {
	p, err := c.params(req, userText(prompt))
	if err != nil {
		return nil, err
	}
	if format {
		p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: schema}
	}
	if !hasAssistantTurn(req.Turns) {
		// A one-off read (a document, an image) is never repeated, so writing a cache would only add cost.
		p.CacheControl = anthropic.BetaCacheControlEphemeralParam{}
	}

	stream := c.client.Beta.Messages.NewStreaming(ctx, p)
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return nil, err
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	c.record(ctx, req, prompt, msg.Usage)
	logDropped(req, msg)
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal, anthropic.BetaStopReasonMaxTokens, stopSchemaFailed:
		return nil, fmt.Errorf("structured output stopped: %s", msg.StopReason)
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	out := text.String()
	if !format {
		out = jsonObject(out)
	}
	if !json.Valid([]byte(out)) {
		return nil, fmt.Errorf("structured output is not valid JSON")
	}
	if !format {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(out), &obj) != nil {
			return nil, errors.New("structured output is not a JSON object")
		}
		if req, ok := schema["required"].([]string); ok {
			for _, k := range req {
				if _, ok := obj[k]; !ok {
					return nil, fmt.Errorf("structured output lacks %q", k)
				}
			}
		}
	}
	return json.RawMessage(out), nil
}

// logDropped reports earlier thinking the API dropped, by reason and never content. On
// every reply of a session it means something is editing the history (see mergeTurns).
func logDropped(req Request, msg anthropic.BetaMessage) {
	if n := len(msg.InputTransformations); n > 0 {
		t := msg.InputTransformations[0]
		slog.Info("earlier thinking dropped", "kind", req.Kind, "session", req.SessionID, "blocks", n, "type", t.Type, "reason", t.Reason, "first", t.Path)
	}
}

// jsonObject trims text around the outermost {...}, such as a code fence.
func jsonObject(s string) string {
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return s
	}
	return s[i : j+1]
}

// withCacheControl puts a cache breakpoint on t's last block that can carry one.
func withCacheControl(t Turn, long bool) (Turn, error) {
	var blocks []map[string]any
	if err := json.Unmarshal(t.Blocks, &blocks); err != nil {
		return t, fmt.Errorf("decode turn: %w", err)
	}
	cc := map[string]any{"type": "ephemeral"}
	if long {
		cc["ttl"] = "1h"
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		if ty, _ := blocks[i]["type"].(string); ty != "thinking" && ty != "redacted_thinking" {
			blocks[i]["cache_control"] = cc
			break
		}
	}
	raw, err := json.Marshal(blocks)
	if err != nil {
		return t, err
	}
	t.Blocks = raw
	return t, nil
}

func hasAssistantTurn(turns []Turn) bool {
	for _, t := range turns {
		if t.Role == "assistant" {
			return true
		}
	}
	return false
}

func toolParams(tools []Tool) []anthropic.BetaToolUnionParam {
	out := make([]anthropic.BetaToolUnionParam, len(tools))
	for i, t := range tools {
		props, _ := t.Schema["properties"].(map[string]any)
		req, _ := t.Schema["required"].([]string)
		tp := anthropic.BetaToolParam{
			Name:                t.Name,
			Description:         anthropic.String(t.Description),
			Strict:              anthropic.Bool(t.Strict),
			EagerInputStreaming: anthropic.Bool(true),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  props,
				Required:    req,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
		}
		out[i] = anthropic.BetaToolUnionParam{OfTool: &tp}
	}
	return out
}
