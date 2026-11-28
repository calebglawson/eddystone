package reminders

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	loc := time.FixedZone("MST", -7*3600)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, loc)
	if got := Next(now, "09:00"); !got.Equal(time.Date(2026, 11, 28, 9, 0, 0, 0, loc)) {
		t.Errorf("past today's time: %v", got)
	}
	if got := Next(now, "18:30"); !got.Equal(time.Date(2026, 11, 27, 18, 30, 0, 0, loc)) {
		t.Errorf("later today: %v", got)
	}
}

func TestDigestAndSend(t *testing.T) {
	body, path := Digest{CheckIns: []string{"PHQ-9", "GAD-7"}, Commitments: 1}.Text()
	if body != "2 check-ins due (PHQ-9, GAD-7) · 1 commitment to check in on" || path != "/progress" {
		t.Errorf("text = %q %q", body, path)
	}
	if _, path := (Digest{Commitments: 2}).Text(); path != "/trying" {
		t.Errorf("commitments only links %q", path)
	}
	var got *http.Request
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
	}))
	defer srv.Close()
	if err := (Ntfy{URL: srv.URL + "/", Topic: "eddy", Token: "tk"}).Send(context.Background(), "Eddystone", "hi", "https://app/progress"); err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/eddy" || got.Header.Get("Authorization") != "Bearer tk" || got.Header.Get("Click") != "https://app/progress" || gotBody != "hi" {
		t.Errorf("request = %s %v %q", got.URL.Path, got.Header, gotBody)
	}
}
