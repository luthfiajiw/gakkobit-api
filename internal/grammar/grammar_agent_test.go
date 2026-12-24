package grammar

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestGrammarAgentDraft(t *testing.T) {
	topic, related := uuid.New(), uuid.New()
	prepare := func(mode string, count, supplied int, tokens string, current *AdminPointDetail) (PointInput, error) {
		request := json.RawMessage(fmt.Sprintf(`{"level":"N5","pattern":"～たいです","mode":%q,"count":%d}`, mode, count))
		examples := make([]string, 0, supplied)
		for i := range supplied {
			japanese := fmt.Sprintf("%d杯水を飲みたいです。", i)
			examples = append(examples, fmt.Sprintf(`{"japanese":%q,"indonesian":"Ingin minum air.","highlight_text":"たいです","tokens":["%d杯",%s],"distractors":["ます"],"furigana":[{"text":%q,"reading":""}]}`, japanese, i, tokens, japanese))
		}
		candidate := json.RawMessage(fmt.Sprintf(`{"meaning_short":"Ingin","formula":["V + たい"],"explanation_html":"Untuk menyatakan keinginan.","notes_html":"","examples":[%s]}`, strings.Join(examples, ",")))
		dest := json.RawMessage(fmt.Sprintf(`{"topic_id":%q,"order_index":4}`, topic))
		if current != nil {
			dest = json.RawMessage(`{}`)
		}
		return PrepareAgentDraft(request, candidate, dest, current)
	}
	const tokens = `"水","を","飲み","たい","です。"`
	in, err := prepare("full", 8, 8, tokens, nil)
	if err != nil || in.TopicID != topic || in.IsPublished || len(in.Examples) != 8 || in.Examples[7].OrderIndex != 8 || in.ExplanationHTML != "<p>Untuk menyatakan keinginan.</p>" {
		t.Fatalf("max create: %+v; %v", in, err)
	}
	for _, bad := range [][2]int{{9, 9}, {8, 9}} {
		if _, err := prepare("full", bad[0], bad[1], tokens, nil); err == nil {
			t.Fatalf("accepted excessive count %v", bad)
		}
	}
	if _, err := prepare("full", 1, 1, `"を","水","飲み","たい","です。"`, nil); err == nil {
		t.Fatal("accepted tokens out of sequence")
	}

	start, end := 4, 8
	current := &AdminPointDetail{AdminPointSummary: AdminPointSummary{ID: uuid.New(), TopicID: topic, Level: "N5", LevelID: uuid.New(), Pattern: "～たいです", MeaningShort: "Arti lama", Formula: []string{"Rumus lama"}, OrderIndex: 2, Version: 4, ExampleCount: 1},
		ExplanationHTML: "<p>Penjelasan lama</p>", NotesHTML: "<p>Catatan lama</p>", RelatedPointIDs: []uuid.UUID{related},
		Examples: []GrammarExample{{Japanese: "本を読みたいです。", Indonesian: "Ingin membaca buku.", HighlightStart: &start, HighlightEnd: &end, Tokens: []string{"本", "を", "読み", "たいです。"}, OrderIndex: 1}}}
	in, err = prepare("examples", 1, 1, tokens, current)
	if err != nil || in.Version != 4 || in.TopicID != topic || in.MeaningShort != current.MeaningShort || in.Formula[0] != "Rumus lama" || in.ExplanationHTML != current.ExplanationHTML || in.NotesHTML != current.NotesHTML || len(in.RelatedPointIDs) != 1 || in.RelatedPointIDs[0] != related || len(in.Examples) != 2 || *in.Examples[0].HighlightStart != start || in.Examples[1].OrderIndex != 2 {
		t.Fatalf("append: %+v; %v", in, err)
	}
	current.Pattern = "～たくないです"
	if _, err := prepare("examples", 1, 1, tokens, current); err == nil {
		t.Fatal("accepted append to a different grammar pattern")
	}
}
