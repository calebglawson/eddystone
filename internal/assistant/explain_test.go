package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eddystone/internal/database"
)

func TestExplainStoresAndUsesInterpretation(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	reg := testInstruments(t)
	phq, _ := reg.Get("phq-9")
	ans := map[int]int{}
	for i := 1; i <= 9; i++ {
		ans[i] = 2 // total 18: moderately severe, above the cutoff
	}
	res, _ := phq.Score(ans)
	saved, err := store.SaveQuestionnaireResponse(ctx, "phq-9", ans, res)
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{structured: json.RawMessage(`{"explanation_md":"Your score is 18."}`)}
	svc := NewService(store, testLibrary(t), reg, model)

	md, err := svc.Explain(ctx, phq, saved.ID)
	if err != nil || md != "Your score is 18." {
		t.Fatalf("explain = %q, %v", md, err)
	}
	prompt := model.prompts[0]
	for _, want := range []string{"(the result to explain)", "published cutoff 10", "Moderately severe"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	rs, _ := store.Responses(ctx, "phq-9")
	if got := rs[len(rs)-1]; got.ExplanationMd == nil || *got.ExplanationMd != md {
		t.Errorf("stored explanation = %v", got.ExplanationMd)
	}
	gad, _ := reg.Get("gad-7")
	if _, err := svc.Explain(ctx, gad, saved.ID); !errors.Is(err, database.ErrNotFound) {
		t.Errorf("explain under wrong instrument: %v", err)
	}
}
