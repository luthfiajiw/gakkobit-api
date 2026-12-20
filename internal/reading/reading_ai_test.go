package reading

import (
	"testing"

	"nihon-no-hikari-api/pkg/ai"
)

func TestReadingAIKeepsOnlyQuestionsWithEvidenceAndAlignedTranslation(t *testing.T) {
	r := readingAIRequest{Mode: "full", Level: "N5", Topic: "Akhir pekan", ParagraphCount: 2, QuestionCount: 2, OptionCount: 2, IncludeTranslation: true}
	var out readingAIOutput
	err := ai.Decode([]byte(`{
		"title":"日曜日",
		"paragraphs":[{"japanese":"九時に駅で会います。","indonesian":"Bertemu di stasiun jam sembilan."},{"japanese":"公園へ行きます。","indonesian":"Pergi ke taman."}],
		"questions":[
			{"prompt_text":"何時？","options":["九時","十時"],"correct_index":0,"explanation":"","evidence":"九時に駅で会います。"},
			{"prompt_text":"どこ？","options":["学校","公園"],"correct_index":0,"explanation":"","evidence":"学校へ行きます。"}
		]
	}`), &out)
	if err != nil {
		t.Fatal(err)
	}
	produced, valid := r.validateReading(&out)
	got := out.Validated
	if produced != 2 || valid != 1 || len(SplitParagraphs(got.BodyRaw)) != 2 ||
		len(got.Translations) != 2 || got.Questions[0].CorrectIndex != 0 {
		t.Fatalf("unexpected output: produced=%d valid=%d %#v", produced, valid, got)
	}
	input := ReadingInput{Title: got.Title, Level: r.Level, OrderIndex: 1, BodyRaw: got.BodyRaw,
		Translations: got.Translations, Questions: []QuestionInput{got.Questions[0].QuestionInput}}
	if err := input.Validate(false); err != nil {
		t.Fatalf("generated reading cannot save: %v", err)
	}
}
