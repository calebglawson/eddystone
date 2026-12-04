package assistant

import (
	"strings"
	"testing"
)

// The instructions carry the guard against agreeing by default, whatever the assistant is called.
func TestSystemGuardsAgainstAgreeingByDefault(t *testing.T) {
	for _, name := range []string{"", "Juniper"} {
		c := Context{}
		c.Profile.AssistantName = name
		role := BuildSystem("", c, "988")[0].Text
		if !strings.Contains(role, "Don't drift into agreeing by default.") {
			t.Errorf("name %q: instructions lack the agreement guard", name)
		}
	}
}
