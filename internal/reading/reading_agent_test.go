package reading

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestReadingAgentDraft(t *testing.T) {
	const body = "九時に駅で会います。"
	prepare := func(r readingAIRequest, questions, paragraphs int, evidence string, current *AdminReadingDetail) (ReadingInput, error) {
		raw, _ := json.Marshal(r)
		q := make([]string, 0, questions)
		for i := range questions {
			q = append(q, fmt.Sprintf(`{"prompt_text":"何時ですか %d","options":["九時","十時"],"correct_index":0,"explanation":"九時です。","evidence":%q}`, i, evidence))
		}
		p := make([]string, 0, paragraphs)
		for range paragraphs {
			p = append(p, fmt.Sprintf(`{"japanese":%q,"indonesian":"Bertemu pukul sembilan."}`, body))
		}
		title, dest := "駅で会います", json.RawMessage(`{"order_index":1}`)
		if current != nil {
			title, dest = "", json.RawMessage(`{}`)
		}
		candidate := json.RawMessage(fmt.Sprintf(`{"title":%q,"paragraphs":[%s],"questions":[%s]}`, title, strings.Join(p, ","), strings.Join(q, ",")))
		return PrepareAgentDraft(raw, candidate, dest, current)
	}
	r := readingAIRequest{Mode: "full", Level: "N5", Topic: "Stasiun", ParagraphCount: 8, QuestionCount: 10,
		OptionCount: 2, IncludeTranslation: true, IncludeExplanation: true}
	in, err := prepare(r, 10, 8, body, nil)
	if err != nil || in.IsPublished || len(in.Questions) != 10 || len(in.Translations) != 8 || in.Questions[9].OrderIndex != 10 {
		t.Fatalf("max create: %+v; %v", in, err)
	}
	for _, supplied := range [][2]int{{11, 8}, {10, 9}, {9, 8}} {
		if _, err := prepare(r, supplied[0], supplied[1], body, nil); err == nil {
			t.Fatalf("accepted wrong candidate count %v", supplied)
		}
	}
	r.QuestionCount++
	if _, err := prepare(r, 11, 8, body, nil); err == nil {
		t.Fatal("accepted request for 11 questions")
	}
	r.QuestionCount, r.ParagraphCount = 10, 9
	if _, err := prepare(r, 10, 9, body, nil); err == nil {
		t.Fatal("accepted request for 9 paragraphs")
	}
	r.Mode, r.ParagraphCount, r.QuestionCount = "passage", 1, 0
	in, err = prepare(r, 0, 1, "", nil)
	if err != nil || in.BodyRaw != body || len(in.Questions) != 0 {
		t.Fatalf("passage: %+v; %v", in, err)
	}
	if _, err := prepare(r, 1, 1, body, nil); err == nil {
		t.Fatal("accepted a question in passage-only mode")
	}

	reading := "えき"
	current := &AdminReadingDetail{AdminReadingSummary: AdminReadingSummary{ID: uuid.New(), Title: "Judul lama", Level: "N5", LevelID: uuid.New(), OrderIndex: 4, Version: 8, QuestionCount: 1},
		BodyRaw: body, TokenOverrides: []TokenOverride{{Paragraph: 0, Sentence: 0, Token: 1, Reading: &reading}}, Translations: []string{"Terjemahan lama"},
		Questions: []ReadingQuestion{{PromptText: "Soal lama", Options: []QuestionOption{{Label: "駅"}, {Label: "家"}}, OrderIndex: 1}}}
	r.Mode, r.QuestionCount, r.BodyRaw = "questions", 1, "十時に駅で会います。"
	if _, err := prepare(r, 1, 0, r.BodyRaw, current); err == nil {
		t.Fatal("accepted quote that appeared only in the agent-supplied body")
	}
	in, err = prepare(r, 1, 0, body, current)
	if err != nil || in.Version != 8 || in.OrderIndex != 4 || in.BodyRaw != body || in.Title != current.Title || in.Translations[0] != "Terjemahan lama" || *in.TokenOverrides[0].Reading != reading || len(in.Questions) != 2 || in.Questions[0].PromptText != "Soal lama" || in.Questions[1].OrderIndex != 2 {
		t.Fatalf("append: %+v; %v", in, err)
	}
	payload, _ := json.Marshal(in)
	if strings.Contains(string(payload), `"evidence"`) {
		t.Fatal("editor payload contains review-only evidence")
	}
	in.Questions[0].Options[0].Label = "changed"
	if current.Questions[0].Options[0].Label != "駅" {
		t.Fatal("appended questions alias the original options")
	}
}
