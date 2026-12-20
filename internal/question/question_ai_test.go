package question

import (
	"testing"

	"github.com/google/uuid"
)

func TestQuestionAIOutputReusesPublicationRules(t *testing.T) {
	index := 0
	r := questionAIRequest{Count: 4, OptionCount: 2, IncludeExplanation: true, Exclude: []string{"Lama\nあい"}}
	out := questionAIOutput{Questions: []questionAICandidate{
		{Prompt: "Lama", Stimulus: "あい", Options: []string{"ai", "ao"}, Correct: &index, Explanation: "Lama"},
		{Prompt: "Duplikat opsi", Stimulus: "あい", Options: []string{" ai ", "ＡＩ"}, Correct: &index, Explanation: "Ditolak"},
		{Prompt: "Tanpa kunci", Stimulus: "あい", Options: []string{"ai", "ao"}, Explanation: "Ditolak"},
		{Prompt: "Bacaan yang tepat?", Stimulus: "あい", Options: []string{"ai", "ao"}, Correct: &index, Explanation: "あ + い."},
	}}
	if produced, valid := r.validateQuestions(&out); produced != 4 || valid != 1 {
		t.Fatalf("produced=%d valid=%d", produced, valid)
	}
	lesson := uuid.New()
	set := SetInput{Kind: "practice", Skill: "reading", Title: "Kana", LessonID: &lesson, Questions: out.Validated}
	if err := set.Validate(true); err != nil {
		t.Fatalf("generated question cannot publish: %v", err)
	}
}
