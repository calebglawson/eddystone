package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// DefaultWindow is the context window assumed when the Models API can't be read.
const DefaultWindow = 1_000_000

// Part is one labelled piece of a request's context and its size in tokens.
type Part struct {
	Label     string `json:"label"`
	Tokens    int64  `json:"tokens"`
	Estimated bool   `json:"estimated,omitempty"`
}

// Usage is one model call's token counts. It never holds content.
type Usage struct {
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	SessionID  int64     `json:"session_id,omitempty"`
	Input      int64     `json:"input"`
	CacheRead  int64     `json:"cache_read"`
	CacheWrite int64     `json:"cache_write"`
	Output     int64     `json:"output"`
	Context    int64     `json:"context"`
	Window     int64     `json:"window"`
	Parts      []Part    `json:"parts"`
}

// UsageLog keeps the most recent calls in memory, for debugging only.
type UsageLog struct {
	mu    sync.Mutex
	size  int
	calls []Usage
}

func NewUsageLog(size int) *UsageLog { return &UsageLog{size: size} }

func (l *UsageLog) add(u Usage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, u)
	if len(l.calls) > l.size {
		l.calls = l.calls[len(l.calls)-l.size:]
	}
}

// Recent returns the kept calls, newest first.
func (l *UsageLog) Recent() []Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Usage, len(l.calls))
	for i, u := range l.calls {
		out[len(out)-1-i] = u
	}
	return out
}

// LoadWindow reads the model's context window from the Models API.
func (c *Claude) LoadWindow(ctx context.Context) {
	m, err := c.client.Models.Get(ctx, c.model, anthropic.ModelGetParams{})
	if err != nil || m.MaxInputTokens <= 0 {
		slog.Warn("could not read the context window; assuming the default", "model", c.model, "default", DefaultWindow, "err", err)
		return
	}
	c.window = m.MaxInputTokens
}

// Window is the model's context window in tokens.
func (c *Claude) Window() int64 {
	if c.window <= 0 {
		return DefaultWindow
	}
	return c.window
}

// record logs a call's token counts and, when debugging, keeps it with its parts.
// prompt is the extra user text a structured call adds; it is counted, never stored.
func (c *Claude) record(ctx context.Context, req Request, prompt string, u anthropic.BetaUsage) int64 {
	size := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	kind := req.Kind
	if kind == "" {
		kind = "unlabelled"
	}
	slog.Info("claude usage", "kind", kind, "session", req.SessionID, "input", u.InputTokens, "cache_read", u.CacheReadInputTokens,
		"cache_write", u.CacheCreationInputTokens, "output", u.OutputTokens)
	if c.Debug == nil {
		return size
	}
	c.Debug.add(Usage{
		At: time.Now(), Kind: kind, SessionID: req.SessionID, Input: u.InputTokens, CacheRead: u.CacheReadInputTokens,
		CacheWrite: u.CacheCreationInputTokens, Output: u.OutputTokens, Context: size, Window: c.Window(),
		Parts: c.parts(ctx, req, prompt, size),
	})
	return size
}

// parts splits a call's context into its labelled system blocks, tools, the
// structured call's input, and the conversation (whatever is left of the total).
func (c *Claude) parts(ctx context.Context, req Request, prompt string, total int64) []Part {
	var parts []Part
	for i, b := range req.System {
		label := b.Label
		if label == "" {
			label = "system " + strconv.Itoa(i+1)
		}
		parts = append(parts, c.measure(ctx, label, "system", b.Text))
	}
	if len(req.Tools) > 0 {
		raw, _ := json.Marshal(toolParams(req.Tools))
		parts = append(parts, c.measure(ctx, "tools", "tools", string(raw)))
	}
	if prompt != "" {
		parts = append(parts, c.measure(ctx, "input", "message", prompt))
	}
	rest := total
	for _, p := range parts {
		rest -= p.Tokens
	}
	if len(req.Turns) > 0 || rest > 0 {
		conv := Part{Label: "conversation", Tokens: max(rest, 0)}
		for _, p := range parts {
			conv.Estimated = conv.Estimated || p.Estimated
		}
		parts = append(parts, conv)
	}
	return parts
}

// measure counts one piece's tokens with the free count_tokens endpoint, as the
// difference from a request without it. Counts are cached by content; when the
// endpoint fails, the size is estimated from its length and marked as such.
func (c *Claude) measure(ctx context.Context, label, kind, text string) Part {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(kind+"\x00"+text)))
	c.countMu.Lock()
	n, ok := c.counts[key]
	c.countMu.Unlock()
	if ok {
		return Part{Label: label, Tokens: n}
	}
	base, err := c.count(ctx, "base", "")
	if err == nil {
		var with int64
		if with, err = c.count(ctx, kind, text); err == nil {
			n = max(with-base, 0)
			c.countMu.Lock()
			if c.counts == nil {
				c.counts = map[string]int64{}
			}
			c.counts[key] = n
			c.countMu.Unlock()
			return Part{Label: label, Tokens: n}
		}
	}
	slog.Warn("count_tokens failed; estimating", "part", label, "err", err)
	return Part{Label: label, Tokens: int64(len(text)+3) / 4, Estimated: true}
}

func (c *Claude) count(ctx context.Context, kind, text string) (int64, error) {
	p := anthropic.BetaMessageCountTokensParams{Model: c.model}
	msg := "."
	switch kind {
	case "system":
		p.System = anthropic.BetaMessageCountTokensParamsSystemUnion{OfBetaTextBlockArray: []anthropic.BetaTextBlockParam{{Text: text}}}
	case "tools":
		var tools []anthropic.BetaToolUnionParam
		if err := json.Unmarshal([]byte(text), &tools); err != nil {
			return 0, err
		}
		for _, t := range tools {
			p.Tools = append(p.Tools, anthropic.BetaMessageCountTokensParamsToolUnion{OfTool: t.OfTool})
		}
	case "message":
		msg = text
	}
	p.Messages = []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(msg))}
	res, err := c.client.Beta.Messages.CountTokens(ctx, p)
	if err != nil {
		return 0, err
	}
	return res.InputTokens, nil
}
