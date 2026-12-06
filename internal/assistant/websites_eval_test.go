//go:build eval

package assistant

import (
	"context"
	"os"
	"strings"
	"testing"
)

// Every web tool's site list must be one the search accepts: the API refuses the whole
// request when a listed site can't be crawled. Run after editing a list.
func TestWebSites(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("no Anthropic API key")
	}
	c := NewClaude(key, "claude-opus-5-5", nil)
	for _, w := range (&Service{}).webSpecs() {
		t.Run(w.name, func(t *testing.T) {
			_, err := c.Chat(context.Background(), Request{Kind: "web_lookup", System: []SystemBlock{{Text: w.system}},
				Turns: []Turn{userText(w.ask + "grief")}, WebSearches: 1, WebAllowed: w.allowed, WebBlocked: w.blocked}, func(string) {})
			if err != nil && strings.Contains(err.Error(), "400") {
				t.Errorf("search refused the site list: %v", err)
			}
		})
	}
}
