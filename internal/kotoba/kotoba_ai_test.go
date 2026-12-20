package kotoba

import "testing"

func TestKotobaAIListMatchesSourceAndUsesWordValidation(t *testing.T) {
	r := kotobaAIRequest{Mode: "from_list", Level: "N5", Count: 2, Words: []string{"学校", "先生"}}
	if err := r.validate(); err != nil {
		t.Fatal(err)
	}
	school := WordFields{Kanji: "学校", Hiragana: "がっこう", Romaji: "gakkou", Translation: "Sekolah", Type: TypeNoun,
		Example: Example{Japanese: "学校へ行きます。", Indonesian: "Pergi ke sekolah."}}
	wrong := school
	wrong.Kanji = "病院"
	teacher := school
	teacher.Kanji = "先生"
	teacher.Furigana = []Furigana{{Text: "学", Reading: "せんせい"}}
	out := kotobaAIOutput{Vocabulary: []WordFields{wrong, teacher, school, school}}
	if produced, valid := r.validateVocabulary(&out); produced != 4 || valid != 1 || out.Vocabulary[0].Kanji != "学校" {
		t.Fatalf("unexpected candidates: produced=%d valid=%d %#v", produced, valid, out)
	}
}
