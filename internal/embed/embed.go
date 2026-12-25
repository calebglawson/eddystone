// Package embed turns text into vectors with a local llama.cpp server, for search by meaning.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// ErrRejected means the server is up but refused this text, usually because it is too long.
var ErrRejected = errors.New("embedding server rejected the text")

type Client struct {
	URL  string
	HTTP *http.Client
}

func New(url string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// Query embeds a search. It gives up after 2 seconds, so a stuck server can't hold up a search.
func (c *Client) Query(ctx context.Context, text string) ([]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := c.embed(ctx, "search_query: ", []string{text})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// Documents embeds passages to be searched, in order.
func (c *Client) Documents(ctx context.Context, texts []string) ([][]float32, error) {
	return c.embed(ctx, "search_document: ", texts)
}

// embed adds the prefix nomic-embed-text was trained with and returns unit-length vectors.
// Errors never carry the response body: it could quote the text.
func (c *Client) embed(ctx context.Context, prefix string, texts []string) ([][]float32, error) {
	input := make([]string, len(texts))
	for i, t := range texts {
		input[i] = prefix + t
	}
	body, err := json.Marshal(map[string]any{"input": input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusInternalServerError: // llama-server uses either for a text that doesn't fit
		return nil, fmt.Errorf("%w (%d)", ErrRejected, resp.StatusCode)
	default:
		return nil, fmt.Errorf("embedding server returned %d", resp.StatusCode)
	}
	var res struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, fmt.Errorf("decode embeddings: %w", err)
	}
	out := make([][]float32, len(texts))
	for _, d := range res.Data {
		if d.Index < 0 || d.Index >= len(out) {
			return nil, errors.New("embedding server returned an unknown index")
		}
		out[d.Index] = unit(d.Embedding)
	}
	for _, v := range out {
		if len(v) == 0 {
			return nil, errors.New("embedding server returned too few vectors")
		}
	}
	return out, nil
}

func unit(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return v
	}
	n := float32(math.Sqrt(sum))
	for i := range v {
		v[i] /= n
	}
	return v
}
