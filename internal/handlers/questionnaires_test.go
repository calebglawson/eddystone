package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"eddystone/internal/instruments"

	"github.com/gin-gonic/gin"
)

// The list carries each questionnaire's description and length, so it can be read before taking it.
func TestQuestionnaireListDescribes(t *testing.T) {
	reg, err := instruments.Load("")
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Handler{Store: dbStore(t), Instruments: reg}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/questionnaires", nil))
	var out []QuestionnaireSummary
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, q := range out {
		if q.Code == "phq-9" && (q.ItemCount != 9 || q.About == "") {
			t.Errorf("phq-9: item_count %d, about %q", q.ItemCount, q.About)
		}
	}
}
