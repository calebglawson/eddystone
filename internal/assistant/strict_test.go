package assistant

import (
	"context"
	"os"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// TestToolsAcceptedByAPI sends the chat's tool set to the API, which refuses a
// request whose strict schemas compile to too large a grammar.
func TestToolsAcceptedByAPI(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("ANTHROPIC_API_KEY not set")
	}
	svc := NewService(nil, testLibrary(t), testInstruments(t), nil)
	c := NewClaude(key, "claude-opus-5-5", nil)
	_, err := c.client.Beta.Messages.New(context.Background(), anthropic.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 16,
		Tools:     toolParams(append(svc.tools(), svc.webToolDefs()...)),
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("Hi"))},
	})
	if err != nil {
		t.Fatal(err)
	}
}
