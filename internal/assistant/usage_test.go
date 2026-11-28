package assistant

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// countServer answers count_tokens with one token per 10 request bytes, or fails.
func countServer(t *testing.T, fail bool) *Claude {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, `{"type":"error","error":{"type":"api_error","message":"down"}}`, http.StatusInternalServerError)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"input_tokens": len(body) / 10})
	}))
	t.Cleanup(srv.Close)
	return &Claude{client: anthropic.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0)), model: "claude-opus-5-5"}
}

func TestRecordUsage(t *testing.T) {
	ctx := context.Background()
	req := Request{Kind: "chat", SessionID: 7,
		System: []SystemBlock{{Text: "be kind", Label: "instructions"}, {Text: "profile text here"}},
		Turns:  []Turn{userText("hi")},
		Tools:  []Tool{{Name: "t", Description: "d", Schema: map[string]any{"properties": map[string]any{}, "required": []string{}}}}}
	usage := anthropic.BetaUsage{InputTokens: 100, CacheReadInputTokens: 800, CacheCreationInputTokens: 100, OutputTokens: 50}

	c := countServer(t, false)
	if got := c.record(ctx, req, "", usage); got != 1000 {
		t.Fatalf("context = %d, want 1000", got)
	}
	c.Debug = NewUsageLog(2)
	c.record(ctx, req, "", usage)
	calls := c.Debug.Recent()
	if len(calls) != 1 || calls[0].Kind != "chat" || calls[0].SessionID != 7 || calls[0].Window != DefaultWindow {
		t.Fatalf("calls = %+v", calls)
	}
	var sum int64
	labels := ""
	for _, p := range calls[0].Parts {
		sum += p.Tokens
		labels += p.Label + ","
		if p.Estimated {
			t.Errorf("part %s estimated with a working endpoint", p.Label)
		}
	}
	if sum != 1000 || labels != "instructions,system 2,tools,conversation," {
		t.Errorf("parts %s sum to %d", labels, sum)
	}
	for range 3 {
		c.record(ctx, req, "", usage)
	}
	if n := len(c.Debug.Recent()); n != 2 {
		t.Errorf("ring kept %d calls, want 2", n)
	}

	down := countServer(t, true)
	down.Debug = NewUsageLog(5)
	down.record(ctx, Request{Kind: "memory", System: []SystemBlock{{Text: "x", Label: "instructions"}}}, "notes", usage)
	for _, p := range down.Debug.Recent()[0].Parts {
		if !p.Estimated {
			t.Errorf("part %s not marked estimated when counting failed", p.Label)
		}
	}
}
