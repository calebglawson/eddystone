package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

func apiErr(t *testing.T, status int, body string) error {
	t.Helper()
	e := &anthropic.Error{StatusCode: status}
	if err := json.Unmarshal([]byte(body), e); err != nil {
		t.Fatal(err)
	}
	return fmt.Errorf("reply: %w", e)
}

func TestProblem(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"usage limit", apiErr(t, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"You have reached your specified API usage limits. You will regain access on 2027-01-01 at 00:00 UTC."}}`), "regain access on 2027-01-01"},
		{"bad key", apiErr(t, 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`), "API key was rejected"},
		{"overloaded", apiErr(t, 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`), "overloaded"},
		{"our bug stays generic", apiErr(t, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"messages: roles must alternate"}}`), ""},
		{"not an API error", errors.New("dial tcp: timeout"), ""},
	} {
		got := Problem(c.err)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: Problem = %q, want containing %q", c.name, got, c.want)
		}
	}
}
