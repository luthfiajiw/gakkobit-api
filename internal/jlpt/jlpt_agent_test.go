package jlpt

import (
	"encoding/json"
	"fmt"
	"testing"

	"nihon-no-hikari-api/internal/listening"

	"github.com/google/uuid"
)

func TestJLPTAgentDraft(t *testing.T) {
	makeCandidate := func(count int) questionAIOutput {
		correct := 0
		out := questionAIOutput{}
		for i := range count {
			out.Candidates = append(out.Candidates, questionAICandidate{Prompt: fmt.Sprintf("よみかたをえらんでください %d", i),
				Options: []string{"えき", "えい", "えさ", "いき"}, Correct: &correct, Explanation: "Jawaban pertama.", Difficulty: "easy", Rationale: "Kosakata dasar.", Script: []listening.AITextTurn{}})
		}
		return out
	}
	prepare := func(r questionAIRequest, out questionAIOutput, current *AdminStimulusGroup) ([]QuestionInput, error) {
		raw, _ := json.Marshal(r)
		candidate, _ := json.Marshal(out)
		return PrepareAgentDraft(raw, candidate, json.RawMessage(`{}`), current)
	}
	r := questionAIRequest{Level: "N5", Section: SectionMojiGoi, Mondai: MondaiKanjiYomi, Usage: UsageMock, Topic: "Stasiun", Count: 5}
	for _, usage := range []QuestionUsage{UsageMock, UsagePlacement} {
		r.Usage = usage
		got, err := prepare(r, makeCandidate(5), nil)
		if err != nil || len(got) != 5 {
			t.Fatalf("maximum %s batch: %+v; %v", usage, got, err)
		}
		for i, q := range got {
			if q.Usage != usage || q.IsActive == nil || *q.IsActive || q.PromptText != fmt.Sprintf("よみかたをえらんでください %d", i) {
				t.Fatalf("question %d is not the expected inactive result: %+v", i, q)
			}
		}
	}
	if _, err := prepare(r, makeCandidate(6), nil); err == nil {
		t.Fatal("accepted extra candidate")
	}
	r.Count = 6
	if _, err := prepare(r, makeCandidate(6), nil); err == nil {
		t.Fatal("accepted request above maximum")
	}
	r.Level, r.Count = "KANA", 1
	got, err := prepare(r, makeCandidate(1), nil)
	if err != nil || len(got) != 1 || got[0].Level != "KANA" || *got[0].IsActive {
		t.Fatalf("KANA placement: %+v; %v", got, err)
	}
	r.Usage = UsageMock
	if _, err := prepare(r, makeCandidate(1), nil); err == nil {
		t.Fatal("accepted KANA mock classification")
	}

	groupID := uuid.New()
	r.Level, r.StimulusGroupID = "N5", &groupID
	group := &AdminStimulusGroup{ID: groupID, Level: "N4", Section: r.Section, ContentHTML: "<p>駅</p>"}
	if _, err := prepare(r, makeCandidate(1), group); err == nil {
		t.Fatal("accepted group with a different level")
	}
	group.Level = "N5"
	got, err = prepare(r, makeCandidate(1), group)
	if err != nil || len(got) != 1 || *got[0].StimulusGroupID != groupID || got[0].PromptHTML != "" || *got[0].IsActive {
		t.Fatalf("shared group: %+v; %v", got, err)
	}
	group.ContentHTML = ""
	if _, err := prepare(r, makeCandidate(1), group); err == nil {
		t.Fatal("accepted blank stimulus group")
	}
}
