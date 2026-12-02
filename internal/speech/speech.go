// Package speech turns reply text into audio with a local Kokoro-FastAPI server.
package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

const MaxChars = 6000

type Client interface {
	Speak(ctx context.Context, text, voice string) (io.ReadCloser, error)
	Voices(ctx context.Context) ([]string, error)
}

type Kokoro struct {
	URL  string
	HTTP *http.Client
}

// NewKokoro allows 90 s per request, which covers a cold start of the container.
func NewKokoro(url string) *Kokoro {
	return &Kokoro{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: 90 * time.Second}}
}

// Speak returns an MP3 stream; the caller closes it.
func (k *Kokoro) Speak(ctx context.Context, text, voice string) (io.ReadCloser, error) {
	body, _ := json.Marshal(map[string]any{"model": "kokoro", "input": text, "voice": voice, "response_format": "mp3", "speed": 1.0})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, k.URL+"/v1/audio/speech", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := k.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close() //nolint:errcheck
		return nil, fmt.Errorf("kokoro returned %s", resp.Status)
	}
	return resp.Body, nil
}

var englishVoice = regexp.MustCompile(`^[ab][fm]_`)

// Voices lists Kokoro's American and British English voices.
func (k *Kokoro) Voices(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.URL+"/v1/audio/voices", nil)
	if err != nil {
		return nil, err
	}
	resp, err := k.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kokoro returned %s", resp.Status)
	}
	var out struct {
		Voices []json.RawMessage `json:"voices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	var ids []string
	for _, v := range out.Voices {
		// Versions differ: entries are either "af_heart" or {"id": "af_heart", ...}.
		var id string
		if json.Unmarshal(v, &id) != nil {
			var obj struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(v, &obj)
			id = obj.ID
		}
		if englishVoice.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

var (
	fenceRe    = regexp.MustCompile("(?s)```.*?```")
	linkRe     = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	headingRe  = regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]*`)
	bulletRe   = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+]|\d+[.)])[ \t]+`)
	quoteRe    = regexp.MustCompile(`(?m)^[ \t]*>[ \t]?`)
	emphasisRe = regexp.MustCompile(`(\*\*|__|\*|_|~~|` + "`" + `)`)
	ruleRe     = regexp.MustCompile(`(?m)^[ \t]*([-*_][ \t]*){3,}$`)
	// A bare or <angled> URL; the host is captured without "www.".
	urlRe = regexp.MustCompile(`<?https?://(?:www\.)?([^/\s<>()]+)[^\s<>]*>?`)
)

// StripMarkdown leaves the words of a reply so the voice doesn't read symbols aloud.
func StripMarkdown(s string) string {
	s = fenceRe.ReplaceAllString(s, " ")
	s = linkRe.ReplaceAllString(s, "$1")
	// Nobody wants a URL read out letter by letter: say only the site.
	s = urlRe.ReplaceAllStringFunc(s, func(u string) string {
		host := strings.TrimRight(urlRe.FindStringSubmatch(u)[1], ".,;:!?")
		// Keep the sentence's own punctuation that the match swallowed.
		return host + u[len(strings.TrimRight(u, ".,;:!?")):]
	})
	s = ruleRe.ReplaceAllString(s, "")
	s = headingRe.ReplaceAllString(s, "")
	s = bulletRe.ReplaceAllString(s, "")
	s = quoteRe.ReplaceAllString(s, "")
	s = emphasisRe.ReplaceAllString(s, "")
	return strings.TrimSpace(regexp.MustCompile(`\n{3,}`).ReplaceAllString(s, "\n\n"))
}
