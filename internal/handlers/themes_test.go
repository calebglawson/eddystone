package handlers

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// Applying a reviewed theme tidy-up saves the aliases, so the theme counts combine.
func TestApplyTidyThemes(t *testing.T) {
	store := dbStore(t)
	ctx := context.Background()
	db, err := sql.Open("postgres", os.Getenv("EDDYSTONE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM theme_alias WHERE theme = 'zz worry about deadlines'`)
		_ = db.Close()
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: store}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/insights/tidy-themes/apply",
		strings.NewReader(`{"aliases":{"zz worry about deadlines":"zz deadline worry"}}`)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"saved":1`) {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	var canonical string
	if err := db.QueryRowContext(ctx, `SELECT canonical FROM theme_alias WHERE theme = 'zz worry about deadlines'`).Scan(&canonical); err != nil || canonical != "zz deadline worry" {
		t.Fatalf("alias not saved: %q %v", canonical, err)
	}
}
