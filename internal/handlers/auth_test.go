package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

type authRig struct {
	t  *testing.T
	r  *gin.Engine
	db *sql.DB
}

// newAuthRig starts with no login and no sign-ins, and a protected /api/x route.
func newAuthRig(t *testing.T) *authRig {
	store := dbStore(t)
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	wipe := func() { _, _ = db.Exec(`DELETE FROM sign_in; DELETE FROM login`) }
	wipe()
	t.Cleanup(wipe)
	gin.SetMode(gin.TestMode)
	a := NewAuth(store, "secret", "Call the crisis line.")
	a.cost = bcrypt.MinCost
	r := gin.New()
	a.RegisterPublic(r.Group("/api"))
	api := r.Group("/api", a.Require())
	a.RegisterSignedIn(api)
	api.Any("/x", func(c *gin.Context) { c.Status(http.StatusOK) })
	return &authRig{t: t, r: r, db: db}
}

// do sends a request with the cookie (if any) and extra headers as "Name: value" pairs.
func (g *authRig) do(method, path, body, cookie string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	for _, h := range headers {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	g.r.ServeHTTP(w, req)
	return w
}

func (g *authRig) want(w *httptest.ResponseRecorder, code int, what string) {
	g.t.Helper()
	if w.Code != code {
		g.t.Fatalf("%s: got %d, want %d (%s)", what, w.Code, code, w.Body.String())
	}
}

func cookieOf(w *httptest.ResponseRecorder) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			return c.Value
		}
	}
	return ""
}

const creds = `{"username":"river","password":"correct horse battery"}`

func TestSignInFlow(t *testing.T) {
	g := newAuthRig(t)
	var st AuthState
	_ = json.Unmarshal(g.do("GET", "/api/auth", "", "").Body.Bytes(), &st)
	if st.Configured || st.SignedIn || st.CrisisResources == "" {
		t.Fatalf("fresh state: %+v", st)
	}
	g.want(g.do("POST", "/api/auth/setup", `{"username":"river","password":"short"}`, ""), 400, "setup with a short password")
	setup := g.do("POST", "/api/auth/setup", creds, "")
	g.want(setup, 204, "setup")
	first := cookieOf(setup)
	if first == "" {
		t.Fatal("setup set no cookie")
	}
	g.want(g.do("POST", "/api/auth/setup", `{"username":"intruder","password":"another long password"}`, ""), 409, "second setup")

	_ = json.Unmarshal(g.do("GET", "/api/auth", "", first).Body.Bytes(), &st)
	if !st.Configured || !st.SignedIn || !st.CanSignOut {
		t.Fatalf("signed-in state: %+v", st)
	}
	g.want(g.do("GET", "/api/x", "", ""), 401, "no cookie")
	g.want(g.do("GET", "/api/x", "", "made-up"), 401, "unknown cookie")
	g.want(g.do("GET", "/api/x", "", first), 200, "cookie")
	g.want(g.do("GET", "/api/x", "", "", "Authorization: Bearer secret"), 200, "bearer")
	g.want(g.do("GET", "/api/x", "", "", "Authorization: Bearer wrong"), 401, "wrong bearer")

	g.want(g.do("POST", "/api/auth/sign-in", `{"username":"river","password":"wrong password!!"}`, ""), 401, "wrong password")
	g.want(g.do("POST", "/api/auth/sign-in", `{"username":"lake","password":"correct horse battery"}`, ""), 401, "wrong username")
	in := g.do("POST", "/api/auth/sign-in", `{"username":" River ","password":"correct horse battery"}`, "")
	g.want(in, 204, "sign-in, username in other case")
	second := cookieOf(in)

	g.want(g.do("POST", "/api/auth/sign-out", "", second), 204, "sign-out")
	g.want(g.do("GET", "/api/x", "", second), 401, "signed-out cookie")
	g.want(g.do("GET", "/api/x", "", first), 200, "other browser still signed in")
}

func TestSignInLockout(t *testing.T) {
	g := newAuthRig(t)
	g.want(g.do("POST", "/api/auth/setup", creds, ""), 204, "setup")
	for range 5 {
		g.want(g.do("POST", "/api/auth/sign-in", `{"username":"river","password":"a wrong guess!!"}`, ""), 401, "wrong guess")
	}
	w := g.do("POST", "/api/auth/sign-in", creds, "")
	g.want(w, 429, "right password while locked")
	if w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	// The lock is per IP: guesses from elsewhere don't lock the owner out.
	g.want(g.do("POST", "/api/auth/sign-in", creds, "", "X-Forwarded-For: 203.0.113.7"), 204, "right password from another IP")
}

// Changing the login checks the current password, keeps this browser and signs out the others.
func TestChangeLogin(t *testing.T) {
	g := newAuthRig(t)
	here := cookieOf(g.do("POST", "/api/auth/setup", creds, ""))
	other := cookieOf(g.do("POST", "/api/auth/sign-in", creds, ""))
	g.want(g.do("PUT", "/api/auth/login", `{"current_password":"not it at all","username":"river","password":"a brand new password"}`, here), 403, "wrong current password")
	g.want(g.do("PUT", "/api/auth/login", `{"current_password":"correct horse battery","username":"brook","password":"a brand new password"}`, here), 204, "change")
	g.want(g.do("GET", "/api/x", "", here), 200, "this browser")
	g.want(g.do("GET", "/api/x", "", other), 401, "other browser")
	g.want(g.do("POST", "/api/auth/sign-in", creds, ""), 401, "old login")
	g.want(g.do("POST", "/api/auth/sign-in", `{"username":"brook","password":"a brand new password"}`, ""), 204, "new login")
}

// A sign-in unused for two days ends; one used within them is renewed, at most hourly.
func TestSignInExpiryAndRenewal(t *testing.T) {
	g := newAuthRig(t)
	c := cookieOf(g.do("POST", "/api/auth/setup", creds, ""))
	if w := g.do("GET", "/api/x", "", c); cookieOf(w) != "" {
		t.Error("renewed a sign-in used just now")
	}
	backdate := func(age string) {
		if _, err := g.db.ExecContext(context.Background(), `UPDATE sign_in SET last_used_at = now() - $1::interval`, age); err != nil {
			t.Fatal(err)
		}
	}
	backdate("2 hours")
	w := g.do("GET", "/api/x", "", c)
	g.want(w, 200, "sign-in used 2 hours ago")
	if cookieOf(w) != c {
		t.Error("cookie not renewed")
	}
	var fresh bool
	_ = g.db.QueryRow(`SELECT last_used_at > now() - interval '1 minute' FROM sign_in`).Scan(&fresh)
	if !fresh {
		t.Error("last_used_at not renewed")
	}
	backdate("49 hours")
	g.want(g.do("GET", "/api/x", "", c), 401, "sign-in unused for 49 hours")
}

func TestCrossSiteRefused(t *testing.T) {
	g := newAuthRig(t)
	g.want(g.do("POST", "/api/auth/setup", creds, "", "Sec-Fetch-Site: cross-site"), 403, "cross-site setup")
	c := cookieOf(g.do("POST", "/api/auth/setup", creds, "", "Sec-Fetch-Site: same-origin"))
	g.want(g.do("POST", "/api/x", "", c, "Sec-Fetch-Site: cross-site"), 403, "cross-site write with the cookie")
	g.want(g.do("POST", "/api/x", "", "", "Sec-Fetch-Site: cross-site", "Authorization: Bearer secret"), 200, "bearer is not a browser")
}
