package listening

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestListeningAgentDraft(t *testing.T) {
	prepare := func(count, supplied, turns int, voice string, options []string, current *AdminSetDetail) (SetInput, error) {
		raw, _ := json.Marshal(listeningAIRequest{Level: "N5", ItemType: ItemTypeSokuji, Topic: "Salam", Count: count, TurnCount: turns, Voices: []string{voice}})
		out := listeningAIOutput{Title: "Model title", Description: "Model description"}
		correct := 1
		for i := range supplied {
			item := listeningAICandidate{Prompt: fmt.Sprintf("Jawab %d", i), Position: "after", Options: options, Correct: &correct, Explanation: "Pilih salam yang tepat."}
			for range turns {
				item.Script = append(item.Script, AITextTurn{Speaker: "A", Text: "こんにちは。", PauseMs: 300})
			}
			out.Items = append(out.Items, item)
		}
		candidate, _ := json.Marshal(out)
		dest := json.RawMessage(`{"order_index":4}`)
		if current != nil {
			dest = json.RawMessage(`{}`)
		}
		return PrepareAgentDraft(raw, candidate, dest, current)
	}
	options := []string{"こんばんは", "こんにちは", "おやすみ"}
	in, err := prepare(8, 8, 16, DefaultVoiceName, options, nil)
	if err != nil || in.IsPublished || len(in.Items) != 8 || len(in.Items[0].Script) != 16 || len(in.Items[0].Options) != 3 || in.Items[0].Options[1].ScriptText != "こんにちは" || in.Items[0].Options[1].Voice != DefaultVoiceName {
		t.Fatalf("max sokuji: %+v; %v", in, err)
	}
	for _, bad := range []struct{ count, supplied, turns int }{{9, 9, 1}, {8, 9, 1}, {1, 1, 17}} {
		if _, err := prepare(bad.count, bad.supplied, bad.turns, DefaultVoiceName, options, nil); err == nil {
			t.Fatalf("accepted invalid count %+v", bad)
		}
	}
	if _, err := prepare(1, 1, 1, "unknown", options, nil); err == nil {
		t.Fatal("accepted unknown Azure voice")
	}
	if _, err := prepare(1, 1, 1, DefaultVoiceName, append(options, "はじめまして"), nil); err == nil {
		t.Fatal("accepted a fourth sokuji option")
	}

	id, image, audio := uuid.New(), uuid.New(), uuid.New()
	current := &AdminSetDetail{AdminSetSummary: AdminSetSummary{ID: uuid.New(), LevelID: uuid.New(), Level: "N5", ItemType: ItemTypeSokuji,
		Title: "Set lama", Description: "Deskripsi lama", OrderIndex: 2, Version: 5, ItemCount: 1},
		Items: []AdminItem{{ID: id, ItemType: ItemTypeSokuji, OrderIndex: 1, PromptText: "Soal lama", QuestionPosition: "both",
			Script: []ScriptTurn{{Speaker: "A", Voice: DefaultVoiceName, Text: "こんばんは。"}}, AudioMediaID: &audio, ScriptHash: "known", AudioURL: "https://example.org/audio",
			SituationImageMediaID: &image, SituationImageURL: "https://example.org/image", CorrectIndex: 0,
			Options: []AdminOption{{StoredOption: StoredOption{ImageMediaID: &image, Label: "A"}}, {StoredOption: StoredOption{Index: 1, Label: "B"}}}}}}
	in, err = prepare(1, 1, 1, DefaultVoiceName, options, current)
	if err != nil || in.Version != 5 || in.Title != "Set lama" || in.Description != "Deskripsi lama" || len(in.Items) != 2 || *in.Items[0].ID != id || *in.Items[0].SituationImageMediaID != image || *in.Items[0].Options[0].ImageMediaID != image || in.Items[0].Script[0].Text != "こんばんは。" || in.Items[1].ID != nil || in.Items[1].OrderIndex != 2 {
		t.Fatalf("append: %+v; %v", in, err)
	}
	payload, _ := json.Marshal(in)
	if strings.Contains(string(payload), "https://") || strings.Contains(string(payload), "script_hash") || strings.Contains(string(payload), "audio_media_id") {
		t.Fatalf("editor payload includes derived audio fields: %s", payload)
	}
	in.Items[0].Script[0].Text = "modified"
	if current.Items[0].Script[0].Text != "こんばんは。" {
		t.Fatal("appended script aliases the original")
	}
	current.IsPublished = true
	if _, err := prepare(1, 1, 1, DefaultVoiceName, options, current); err == nil {
		t.Fatal("accepted append to published set")
	}
}
