package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient(t *testing.T) {
	var got []string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Input []string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		got = in.Input
		w.WriteHeader(status)
		if status != http.StatusOK {
			_, _ = w.Write([]byte(strings.Join(in.Input, " ")))
			return
		}
		// Out of order and not unit length.
		_, _ = w.Write([]byte(`{"data":[{"index":1,"embedding":[0,2]},{"index":0,"embedding":[3,4]}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL + "/")
	vecs, err := c.Documents(context.Background(), []string{"the heron", "the kettle"})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "search_document: the heron" || vecs[0][0] != 0.6 || vecs[0][1] != 0.8 || vecs[1][1] != 1 {
		t.Errorf("sent %q, got %v", got, vecs)
	}
	status = http.StatusBadRequest
	_, err = c.Query(context.Background(), "secret heron")
	if got[0] != "search_query: secret heron" {
		t.Errorf("sent %q", got)
	}
	if !errors.Is(err, ErrRejected) || strings.Contains(err.Error(), "heron") {
		t.Errorf("err = %v", err)
	}
	status = http.StatusServiceUnavailable
	if _, err = c.Query(context.Background(), "x"); err == nil || errors.Is(err, ErrRejected) {
		t.Errorf("loading server: err = %v", err)
	}
}
