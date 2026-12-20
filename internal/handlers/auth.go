package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

const (
	cookieName = "eddystone_sign_in"
	// A sign-in lasts this long after its last use.
	signInAge = 48 * time.Hour
	// Using a sign-in renews it at most this often, to spare a write on every request.
	renewEvery = time.Hour
)

// Auth signs the one user in with a username and password, so a password manager can fill
// the form. The api_token bearer keeps working for scripts and the dev proxy.
type Auth struct {
	Store  *database.Store
	Token  string
	Crisis string

	cost   int
	guard  guard
	origin *http.CrossOriginProtection
}

func NewAuth(store *database.Store, token, crisis string) *Auth {
	return &Auth{Store: store, Token: token, Crisis: crisis, cost: 12, origin: http.NewCrossOriginProtection()}
}

// RegisterPublic adds the routes that work signed out.
func (a *Auth) RegisterPublic(r gin.IRouter) {
	r.GET("/auth", a.state)
	r.POST("/auth/setup", a.sameOrigin, a.setup)
	r.POST("/auth/sign-in", a.sameOrigin, a.signIn)
	r.POST("/auth/sign-out", a.sameOrigin, a.signOut)
}

// RegisterSignedIn adds the routes that need a sign-in; r must use Require.
func (a *Auth) RegisterSignedIn(r gin.IRouter) {
	r.PUT("/auth/login", a.changeLogin)
}

// Require lets through a request with the API token or a current sign-in cookie.
func (a *Auth) Require() gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.bearer(c) {
			c.Next()
			return
		}
		token, hash, ok := cookieToken(c)
		if !ok {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		last, found, err := a.Store.SignInLastUsed(c, hash, signInAge)
		if err != nil {
			fail(c, err)
			c.Abort()
			return
		}
		if !found {
			clearCookie(c)
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		if a.sameOrigin(c); c.IsAborted() {
			return
		}
		if time.Since(last) > renewEvery {
			if err := a.Store.TouchSignIn(c, hash); err != nil {
				fail(c, err)
				c.Abort()
				return
			}
			setCookie(c, token)
		}
		c.Next()
	}
}

func (a *Auth) bearer(c *gin.Context) bool {
	// Constant-time so a caller cannot recover the token byte by byte from response timing.
	return subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+a.Token)) == 1
}

// sameOrigin refuses cross-site writes, so another site can't use the cookie or create the login.
func (a *Auth) sameOrigin(c *gin.Context) {
	if err := a.origin.Check(c.Request); err != nil {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "cross-site request refused"})
	}
}

func (a *Auth) state(c *gin.Context) {
	login, err := a.Store.Login(c)
	if err != nil {
		fail(c, err)
		return
	}
	cookie := false
	if _, hash, ok := cookieToken(c); ok {
		if _, cookie, err = a.Store.SignInLastUsed(c, hash, signInAge); err != nil {
			fail(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, AuthState{Configured: login != nil, SignedIn: cookie || a.bearer(c), CanSignOut: cookie, CrisisResources: a.Crisis})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *Auth) setup(c *gin.Context) {
	var in credentials
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "send a username and password")
		return
	}
	if msg := validLogin(in.Username, in.Password); msg != "" {
		badRequest(c, msg)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), a.cost)
	if err != nil {
		fail(c, err)
		return
	}
	if err := a.Store.CreateLogin(c, strings.TrimSpace(in.Username), string(hash)); errors.Is(err, database.ErrLoginExists) {
		c.JSON(http.StatusConflict, gin.H{"error": "A login already exists. Sign in instead."})
		return
	} else if err != nil {
		fail(c, err)
		return
	}
	a.startSignIn(c)
}

func (a *Auth) signIn(c *gin.Context) {
	var in credentials
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "send a username and password")
		return
	}
	ok, wait, err := a.check(c, c.ClientIP(), in.Username, in.Password)
	if err != nil {
		fail(c, err)
		return
	}
	if wait > 0 {
		tooMany(c, wait)
		return
	}
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "That username and password don't match."})
		return
	}
	a.startSignIn(c)
}

func (a *Auth) signOut(c *gin.Context) {
	if _, hash, ok := cookieToken(c); ok {
		if err := a.Store.DeleteSignIn(c, hash); err != nil {
			fail(c, err)
			return
		}
	}
	clearCookie(c)
	c.Status(http.StatusNoContent)
}

// changeLogin sets a new username and password after checking the current password,
// and signs out every other browser.
func (a *Auth) changeLogin(c *gin.Context) {
	var in struct {
		CurrentPassword string `json:"current_password"`
		credentials
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "send the current password and the new username and password")
		return
	}
	login, err := a.Store.Login(c)
	if err != nil {
		fail(c, err)
		return
	}
	if login == nil {
		badRequest(c, "there is no login to change yet")
		return
	}
	ok, wait, err := a.check(c, c.ClientIP(), login.Username, in.CurrentPassword)
	if err != nil {
		fail(c, err)
		return
	}
	if wait > 0 {
		tooMany(c, wait)
		return
	}
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "The current password isn't right."})
		return
	}
	if msg := validLogin(in.Username, in.Password); msg != "" {
		badRequest(c, msg)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), a.cost)
	if err != nil {
		fail(c, err)
		return
	}
	_, keep, _ := cookieToken(c)
	if err := a.Store.ReplaceLogin(c, strings.TrimSpace(in.Username), string(hash), keep); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// check compares the credentials with the login. Checks run one at a time, and a run of
// wrong ones from ip locks checking for it a while: wait is how long, when it's locked.
func (a *Auth) check(ctx context.Context, ip, username, password string) (ok bool, wait time.Duration, err error) {
	wait = a.guard.try(ip, func() bool {
		var login *database.Login
		if login, err = a.Store.Login(ctx); err != nil || login == nil {
			return false
		}
		// The password is checked even for a wrong username, so timing doesn't tell which was wrong.
		pass := bcrypt.CompareHashAndPassword([]byte(login.PasswordHash), []byte(password)) == nil
		user := strings.EqualFold(strings.TrimSpace(username), login.Username)
		ok = pass && user
		return ok
	})
	return ok, wait, err
}

func (a *Auth) startSignIn(c *gin.Context) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	if err := a.Store.AddSignIn(c, hash[:], signInAge); err != nil {
		fail(c, err)
		return
	}
	setCookie(c, token)
	c.Status(http.StatusNoContent)
}

// SetLogin replaces the login and signs out every browser, for -reset-login.
func SetLogin(ctx context.Context, store *database.Store, username, password string) error {
	if msg := validLogin(username, password); msg != "" {
		return errors.New(msg)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	return store.ReplaceLogin(ctx, strings.TrimSpace(username), string(hash), nil)
}

func validLogin(username, password string) string {
	switch u := strings.TrimSpace(username); {
	case u == "":
		return "Choose a username."
	case len(u) > 100:
		return "Choose a username under 100 characters."
	case len(password) < 12:
		return "Use a password of at least 12 characters."
	case len(password) > 72:
		// bcrypt reads only the first 72 bytes.
		return "Use a password of at most 72 bytes (fewer characters if it has accents or emoji)."
	}
	return ""
}

func tooMany(c *gin.Context, wait time.Duration) {
	c.Header("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many wrong tries. Wait a minute, then try again."})
}

// cookieToken returns the sign-in cookie's token and its hash, as stored.
func cookieToken(c *gin.Context) (string, []byte, bool) {
	token, err := c.Cookie(cookieName)
	if err != nil || token == "" {
		return "", nil, false
	}
	hash := sha256.Sum256([]byte(token))
	return token, hash[:], true
}

func setCookie(c *gin.Context, token string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: cookieName, Value: token, Path: "/api", MaxAge: int(signInAge.Seconds()),
		HttpOnly: true, Secure: secure(c), SameSite: http.SameSiteStrictMode,
	})
}

func clearCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Path: "/api", MaxAge: -1, HttpOnly: true, Secure: secure(c), SameSite: http.SameSiteStrictMode})
}

// secure: served over HTTPS (Caddy says so in X-Forwarded-Proto). Plain-HTTP dev gets a cookie without Secure.
func secure(c *gin.Context) bool {
	return c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https"
}

// guard serializes password checks and locks them for a minute after five wrong in a row
// from one IP, so a stranger's guesses can't lock the owner out.
type guard struct {
	mu sync.Mutex
	by map[string]*tries
}

type tries struct {
	wrong        int
	last, locked time.Time
}

func (g *guard) try(ip string, check func() bool) (wait time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.by == nil {
		g.by = map[string]*tries{}
	}
	// Forget IPs idle a minute and not locked, so the map stays small.
	for k, t := range g.by {
		if now.Sub(t.last) > time.Minute && now.After(t.locked) {
			delete(g.by, k)
		}
	}
	t := g.by[ip]
	if t == nil {
		t = &tries{}
		g.by[ip] = t
	}
	if wait := t.locked.Sub(now); wait > 0 {
		return wait
	}
	t.last = now
	if check() {
		delete(g.by, ip)
		return 0
	}
	if t.wrong++; t.wrong >= 5 {
		t.wrong = 0
		t.locked = now.Add(time.Minute)
	}
	return 0
}
