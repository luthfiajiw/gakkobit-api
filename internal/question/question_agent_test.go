package question

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestQuestionAgentDraft(t *testing.T) {
	lesson := uuid.New()
	dest := json.RawMessage(fmt.Sprintf(`{"title":" Bacaan ","kind":"practice","lesson_id":%q,"order_index":0,"passing_score":75}`, lesson))
	prepare := func(count, supplied int, correct int, target *ContentDetailResponse) (SetInput, error) {
		var candidate questionAIOutput
		for i := range supplied {
			candidate.Questions = append(candidate.Questions, questionAICandidate{Prompt: fmt.Sprintf("Soal %d?", i), Stimulus: "駅", Options: []string{"えき", "いえ"}, Correct: &correct})
		}
		raw, _ := json.Marshal(candidate)
		r := json.RawMessage(fmt.Sprintf(`{"source_type":"topic","topic":"Stasiun","level":"N5","count":%d,"option_count":2,"instruction_language":"id"}`, count))
		d := dest
		if target != nil {
			d = json.RawMessage(`{}`)
		}
		return PrepareAgentDraft(r, raw, d, target)
	}
	in, err := prepare(20, 20, 0, nil)
	if err != nil || in.Title != "Bacaan" || in.Skill != "reading" || in.TotalQuestions != nil || in.TimeLimitSeconds != nil || in.MaxAttempts != nil || in.ShuffleQuestions || len(in.Questions) != 20 || !in.Questions[19].Options[0].IsCorrect {
		t.Fatalf("create: %+v; %v", in, err)
	}
	for _, bad := range []struct{ count, supplied, correct int }{{21, 21, 0}, {20, 21, 0}, {2, 1, 0}, {1, 1, 2}} {
		if got, err := prepare(bad.count, bad.supplied, bad.correct, nil); err == nil || len(got.Questions) > 0 {
			t.Fatalf("invalid batch %+v: %+v; %v", bad, got, err)
		}
	}

	old := validReadingSet(lesson)
	old.Title, old.OrderIndex, old.CooldownMinutes = "Judul yang masih draf", 3, 17
	old.ShuffleQuestions = true
	draft, _ := json.Marshal(old)
	live := json.RawMessage(fmt.Sprintf(`{"id":%q,"title":"Title persisted","skill":"reading","kind":"practice","lesson_id":%q,"is_published":false,"archived_at":null,"questions":[]}`, uuid.New(), lesson))
	target := &ContentDetailResponse{Success: true, Data: live, Draft: draft}
	in, err = prepare(1, 1, 0, target)
	if err != nil || in.Title != old.Title || in.OrderIndex != 3 || in.CooldownMinutes != 17 || !in.ShuffleQuestions || len(in.Questions) != 2 || in.Questions[0].PromptText != old.Questions[0].PromptText || in.Questions[1].PromptText != "Soal 0?" {
		t.Fatalf("append: %+v; %v", in, err)
	}
	target.Draft = nil
	in, err = prepare(1, 1, 0, target)
	if err != nil || in.Title != "Title persisted" || len(in.Questions) != 1 {
		t.Fatalf("append without draft: %+v; %v", in, err)
	}
	old.Questions[0].PromptText = "Ｓｏａｌ 0?"
	*old.Questions[0].StimulusText = "駅"
	target.Draft, _ = json.Marshal(old)
	if _, err := prepare(1, 1, 0, target); err == nil {
		t.Fatal("accepted a normalized duplicate of a draft question")
	}
	for _, change := range [][2]string{{`"reading"`, `"writing"`}, {`false`, `true`}, {`"archived_at":null`, `"archived_at":"2025-01-01T00:00:00Z"`}} {
		target.Data, target.Draft = json.RawMessage(strings.Replace(string(live), change[0], change[1], 1)), draft
		if _, err := prepare(1, 1, 0, target); err == nil {
			t.Fatalf("accepted unavailable set %s", target.Data)
		}
	}
}
