package assistant

import (
	"context"
	"encoding/json"
	"fmt"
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
}

// CallSettings picks the model and effort for one kind of call; empty fields keep the default.
type CallSettings struct {
	Model  string
	Effort string
}

// defaultEffort sets effort per Request.Kind; unlisted kinds run at high.
// note and memory replay the chat's turns, so they keep chat's effort: a
// different effort would miss the conversation's cache.
var defaultEffort = map[string]string{
	"greeting":       "medium",
	"explain":        "medium",
	"reshape":        "medium",
	"import_digest":  "medium",
	"find_people":    "low",
	"identity":       "low",
	"person":         "low",
	"skill_overlap":  "low",
	"skill_retag":    "low",
	"image_describe": "low",
}

func NewClaude(apiKey, model string, calls map[string]CallSettings) *Claude {
	var opts []option.RequestOption
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	return &Claude{client: anthropic.NewClient(opts...), model: model, calls: calls}
}

// settings resolves the model and effort for a kind of call.
func (c *Claude) settings(kind string) (model string, effort anthropic.BetaOutputConfigEffort) {
	model, e := c.model, "high"
	if d, ok := defaultEffort[kind]; ok {
		e = d
	}
	if o, ok := c.calls[kind]; ok {
		if o.Model != "" {
			model = o.Model
		}
		if o.Effort != "" {
			e = o.Effort
		}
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
			"type": "object", "additionalProperties": false, "required": []string{"name", "about", "intensity"},
			"properties": map[string]any{
				"name":      map[string]any{"type": "string", "description": "One plain feeling, lowercase, without who or what it's about: anger, guilt, shame, sadness, fear, anxiety, relief, hope, affirmed, ambivalent, lonely."},
				"about":     map[string]any{"type": "string", "description": "Who or what the feeling is about: a person's name exactly as written in people (e.g. Priya), never a nickname, relationship or description; otherwise a short topic, or empty."},
				"intensity": map[string]any{"type": "integer", "description": "0-10 as the user expressed or rated it"},
			},
		}, "description": "Each feeling once; the same feeling about two people is two entries."},
		"skills_discussed": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Library slugs discussed; outside frameworks by name."},
	},
}

func (c *Claude) params(req Request, extra ...Turn) (anthropic.BetaMessageNewParams, error) {
	// The SDK has no JSON decoder for a single message param, so the stored
	// wire-format turns are decoded through the request root.
	raw, err := json.Marshal(map[string]any{"messages": append(append([]Turn{}, req.Turns...), extra...)})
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
	p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
	p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: effort}
	p.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
	for _, s := range req.System {
		b := anthropic.BetaTextBlockParam{Text: s.Text}
		if s.Cache {
			b.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
			if s.LongCache {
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
	p.Tools = toolParams(req.Tools)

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
	p, err := c.params(req, userText(prompt))
	if err != nil {
		return nil, err
	}
	p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: schema}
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
	if msg.StopReason == anthropic.BetaStopReasonRefusal || msg.StopReason == anthropic.BetaStopReasonMaxTokens {
		return nil, fmt.Errorf("structured output stopped: %s", msg.StopReason)
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	if !json.Valid([]byte(text.String())) {
		return nil, fmt.Errorf("structured output is not valid JSON")
	}
	return json.RawMessage(text.String()), nil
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
			Strict:              anthropic.Bool(true),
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
