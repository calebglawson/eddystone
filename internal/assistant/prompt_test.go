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

// A style preference can't switch off what's fixed: the instructions and the
// memory rules name the same list.
func TestFixedBehaviorsGuardStylePreferences(t *testing.T) {
	role := BuildSystem("", Context{}, "988")[0].Text
	if !strings.Contains(role, fixedBehaviors) || !strings.Contains(role, "Working together") {
		t.Error("instructions lack the fixed behaviors beside Working together")
	}
	for name, rules := range map[string]string{"full": memoryRules(), "edit": memoryEditRules()} {
		if !strings.Contains(rules, fixedBehaviors) || !strings.Contains(rules, "Working together") {
			t.Errorf("%s memory rules lack the fixed behaviors or the Working together section", name)
		}
	}
}
