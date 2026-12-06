package assistant

import (
	"errors"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Problem explains an Anthropic API failure in words the app can show, or
// returns "" when err isn't one it recognizes (callers then use their own
// message). Request bodies and keys never appear in the text.
func Problem(err error) string {
	var e *anthropic.Error
	if !errors.As(err, &e) {
		return ""
	}
	const prefix = "Eddy can't reach Claude: "
	switch {
	case e.StatusCode == http.StatusUnauthorized:
		return prefix + "the Anthropic API key was rejected. Check anthropic_api_key in the server's config."
	case e.StatusCode == http.StatusForbidden:
		return prefix + "the Anthropic API key isn't allowed to do this (" + e.Message + ")."
	case e.StatusCode == http.StatusTooManyRequests:
		return "Claude is rate-limiting Eddystone right now. Wait a minute and try again."
	case e.StatusCode == 529 || e.Type() == "overloaded_error":
		return "Claude is overloaded right now. Try again in a minute."
	case e.StatusCode >= 500:
		return "Claude had a server error. Try again in a minute."
	case e.StatusCode == http.StatusBadRequest && accountProblem(e.Message):
		// The API sends no error code for these, so the message is matched; its own
		// wording says when access returns, so it's passed on as is.
		return prefix + strings.TrimSuffix(e.Message, ".") + ". Check limits and billing in the Anthropic Console."
	}
	return ""
}

func accountProblem(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "usage limit") || strings.Contains(m, "credit balance") || strings.Contains(m, "billing")
}
