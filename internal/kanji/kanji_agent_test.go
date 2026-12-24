package kanji

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestKanjiAgentDraft(t *testing.T) {
	id, levelID, frequency := uuid.New(), uuid.New(), 15
	current := &AdminKanjiDetail{AdminKanjiSummary: AdminKanjiSummary{ID: id, Character: "学", Level: "N5", LevelID: &levelID, OrderIndex: 9,
		Version: 7, MeaningsID: []string{"Belajar"}, Onyomi: []string{"ガク"}, Kunyomi: []string{"まなぶ"}, Radical: &Radical{ID: 39}, Frequency: &frequency},
		KotobaExamples: []KotobaExample{{Kanji: "学生"}}, ManualExamples: []ManualExample{{Word: "大学", Reading: "だいがく", MeaningID: "Universitas", OrderIndex: 1}}}
	prepare := func(count, supplied int, word, extra string) (UpdateKanjiInput, error) {
		raw, _ := json.Marshal(kanjiAIRequest{ID: id, Level: "N5", Count: count})
		examples := make([]string, 0, supplied)
		for i := range supplied {
			spelling := word
			if i > 0 {
				spelling += fmt.Sprint(i)
			}
			examples = append(examples, fmt.Sprintf(`{"word":%q,"reading":"ガッコウ","meaning_id":"Sekolah"%s}`, spelling, extra))
		}
		candidate := json.RawMessage(fmt.Sprintf(`{"meanings_id":["belajar","Ilmu","ILMU"],"examples":[%s]}`, strings.Join(examples, ",")))
		return PrepareAgentDraft(raw, candidate, json.RawMessage(`{}`), current)
	}
	in, err := prepare(12, 12, "学校", "")
	if err != nil || in.IsPublished || in.OrderIndex != 9 || in.Version != 7 || *in.RadicalID != 39 || *in.Frequency != frequency || *in.LevelID != levelID || !slices.Equal(in.MeaningsID, []string{"Belajar", "Ilmu"}) || !slices.Equal(in.Onyomi, current.Onyomi) || !slices.Equal(in.Kunyomi, current.Kunyomi) || len(in.ManualExamples) != 13 || in.ManualExamples[0].Word != "大学" || in.ManualExamples[1].Word != "学校" || in.ManualExamples[1].Reading != "がっこう" || in.ManualExamples[12].OrderIndex != 13 {
		t.Fatalf("max append: %+v; %v", in, err)
	}
	for _, bad := range []struct {
		count, supplied int
		word, extra     string
	}{
		{13, 13, "学校", ""}, {12, 13, "学校", ""}, {1, 1, "先生", ""}, {1, 1, "学生", ""}, {1, 1, "大学", ""}, {1, 1, "学校", `,"order_index":9`},
	} {
		if _, err := prepare(bad.count, bad.supplied, bad.word, bad.extra); err == nil {
			t.Fatalf("accepted invalid candidate %+v", bad)
		}
	}
	current.Level, current.LevelID = "", nil
	in, err = prepare(1, 1, "学校", "")
	if err != nil || in.Level != "N5" || in.LevelID != nil {
		t.Fatalf("append to unclassified reference: %+v; %v", in, err)
	}
	current.Level = "N3"
	if _, err := prepare(1, 1, "学校", ""); err == nil {
		t.Fatal("accepted append at a different known level")
	}
}
