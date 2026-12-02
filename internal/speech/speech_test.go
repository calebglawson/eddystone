package speech

import "testing"

func TestStripMarkdownURLs(t *testing.T) {
	for in, want := range map[string]string{
		"See https://www.example.com/a_long_path?x=1.":     "See example.com.",
		"From <https://news.example.org/story>, today":     "From news.example.org, today",
		"It's from [example.com](https://example.com/x_y)": "It's from example.com",
		"Try **this** and http://site.test/p_q_r":          "Try this and site.test",
	} {
		if got := StripMarkdown(in); got != want {
			t.Errorf("StripMarkdown(%q) = %q, want %q", in, got, want)
		}
	}
}
