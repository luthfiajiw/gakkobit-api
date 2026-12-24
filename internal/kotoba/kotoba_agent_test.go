package kotoba

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestKotobaAgentDraft(t *testing.T) {
	cover, oldID := uuid.New(), uuid.New()
	dest := json.RawMessage(fmt.Sprintf(`{"cover_media_id":%q,"category":"Dasar","order_index":4,"title":"Sekolah","description":"Kosakata sekolah"}`, cover))
	word := WordFields{Kanji: "学校", Hiragana: "がっこう", Romaji: "gakkou", Translation: "Sekolah", Type: TypeNoun,
		Furigana: []Furigana{{Text: "学校", Reading: "がっこう"}}, Example: Example{Japanese: "学校へ行きます。", Indonesian: "Saya pergi ke sekolah."}}
	prepare := func(r kotobaAIRequest, supplied int, d json.RawMessage, target *Topic) (TopicInput, error) {
		raw, _ := json.Marshal(r)
		out := kotobaAIOutput{Title: "Judul model", Description: "Deskripsi model"}
		for i := range supplied {
			w := word
			if i != 0 {
				w.Kanji = fmt.Sprintf("学校%d", i)
				w.Furigana = []Furigana{{Text: w.Kanji, Reading: w.Hiragana}}
			}
			out.Vocabulary = append(out.Vocabulary, w)
		}
		candidate, _ := json.Marshal(out)
		return PrepareAgentDraft(raw, candidate, d, target)
	}
	r := kotobaAIRequest{Mode: "generate_vocabulary", Topic: "Sekolah", Level: "N5", Count: 50}
	got, err := prepare(r, 50, dest, nil)
	if err != nil || got.IsActive || got.IsVisible || got.Title != "Sekolah" || got.CoverMediaID != cover || len(got.Vocabulary) != 50 || got.Vocabulary[0].Kanji != "学校" || got.Vocabulary[0].Hiragana != "がっこう" {
		t.Fatalf("max create: %+v; %v", got, err)
	}
	if _, err := prepare(r, 51, dest, nil); err == nil {
		t.Fatal("accepted one extra candidate")
	}
	r.Count++
	if _, err := prepare(r, 51, dest, nil); err == nil {
		t.Fatal("accepted request above maximum")
	}
	r.Count = 1
	missingCover := json.RawMessage(`{"category":"Dasar","order_index":4,"title":"Sekolah","description":"Kosakata sekolah"}`)
	if _, err := prepare(r, 1, missingCover, nil); err == nil {
		t.Fatal("accepted missing cover")
	}
	generatedDest := json.RawMessage(fmt.Sprintf(`{"cover_media_id":%q,"category":"Dasar","order_index":4}`, cover))
	r.Mode = "generate_topic"
	got, err = prepare(r, 1, generatedDest, nil)
	if err != nil || got.Title != "Judul model" || got.Description != "Deskripsi model" {
		t.Fatalf("generated topic: %+v; %v", got, err)
	}

	active, visible, version := false, true, int64(7)
	old := WordFields{Kanji: "本", Hiragana: "ほん", Romaji: "hon", Translation: "Buku", Type: TypeNoun, Example: Example{Japanese: "本を読みます。", Indonesian: "Saya membaca buku."}}
	target := &Topic{ID: uuid.New(), Level: "N5", Title: "Lama", Description: "Deskripsi lama", Category: "Pemula", OrderIndex: 2, CoverMediaID: &cover, Version: &version,
		IsActive: &active, IsVisible: &visible, VocabularyCount: 1, Vocabulary: []Vocabulary{{ID: oldID, WordFields: old, OrderIndex: 1}}}
	r.Mode, r.Words = "from_list", []string{"学校"}
	r.Exclude = make([]string, 200)
	for i := range r.Exclude {
		r.Exclude[i] = fmt.Sprint(i)
	}
	got, err = prepare(r, 1, json.RawMessage(`{}`), target)
	if err != nil || len(got.Vocabulary) != 2 || got.Vocabulary[0].ID == nil || *got.Vocabulary[0].ID != oldID || got.Vocabulary[1].ID != nil || !got.IsVisible || got.IsActive || got.Version != version || got.Title != target.Title || got.CoverMediaID != cover {
		t.Fatalf("append: %+v; %v", got, err)
	}
	target.Vocabulary[0].WordFields = word
	if _, err := prepare(r, 1, json.RawMessage(`{}`), target); err == nil || !strings.Contains(err.Error(), "valid 0") {
		t.Fatalf("duplicate beyond the request exclusion limit must be rejected: %v", err)
	}
	active = true
	if _, err := prepare(r, 1, json.RawMessage(`{}`), target); err == nil {
		t.Fatal("accepted an active topic")
	}
}
