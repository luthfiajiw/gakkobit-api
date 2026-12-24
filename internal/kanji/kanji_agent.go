package kanji

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/ai"
)

type agentKanjiCandidate struct {
	Meanings []string `json:"meanings_id"`
	Examples []struct {
		Word      string `json:"word"`
		Reading   string `json:"reading"`
		MeaningID string `json:"meaning_id"`
	} `json:"examples"`
}

// PrepareAgentDraft validates suggestions against the saved reference character.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *AdminKanjiDetail) (UpdateKanjiInput, error) {
	var r kanjiAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return UpdateKanjiInput{}, fmt.Errorf("request: %w", err)
	}
	if err := r.validate(); err != nil {
		return UpdateKanjiInput{}, err
	}
	if err := ai.Decode(destination, &struct{}{}); err != nil {
		return UpdateKanjiInput{}, fmt.Errorf("destination: %w", err)
	}
	if current == nil || current.ID != r.ID || current.IsPublished || utf8.RuneCountInString(current.Character) != 1 {
		return UpdateKanjiInput{}, errors.New("pilih referensi kanji yang belum terbit dan sesuai dengan ID permintaan")
	}
	if (current.Level != "" && current.Level != r.Level) || (current.Level == "" && current.LevelID != nil) {
		return UpdateKanjiInput{}, errors.New("level permintaan tidak cocok dengan referensi kanji")
	}
	var raw agentKanjiCandidate
	if err := ai.Decode(candidate, &raw); err != nil {
		return UpdateKanjiInput{}, fmt.Errorf("candidate: %w", err)
	}

	in := UpdateKanjiInput{Level: r.Level, LevelID: current.LevelID, OrderIndex: current.OrderIndex,
		Onyomi: current.Onyomi, Kunyomi: current.Kunyomi, Frequency: current.Frequency, Version: current.Version,
		ManualExamples: make([]ManualExampleInput, 0, len(current.ManualExamples)+r.Count)}
	if current.Radical != nil {
		id := current.Radical.ID
		in.RadicalID = &id
	}
	for _, ex := range current.KotobaExamples {
		r.Exclude = append(r.Exclude, ex.Kanji)
	}
	for _, ex := range current.ManualExamples {
		in.ManualExamples = append(in.ManualExamples, ManualExampleInput{Word: ex.Word, Reading: ex.Reading,
			MeaningID: ex.MeaningID, OrderIndex: ex.OrderIndex, Furigana: slices.Clone(ex.Furigana)})
		r.Exclude = append(r.Exclude, ex.Word)
	}

	out := kanjiAIResult{Meanings: raw.Meanings, Examples: make([]ManualExampleInput, 0, len(raw.Examples))}
	for _, ex := range raw.Examples {
		out.Examples = append(out.Examples, ManualExampleInput{Word: ex.Word, Reading: ex.Reading, MeaningID: ex.MeaningID})
	}
	produced, valid := validateKanjiAIOutput(&out, current.Character, r.Count, r.Exclude)
	if produced != r.Count || valid != r.Count {
		return UpdateKanjiInput{}, fmt.Errorf("contoh kanji: diminta %d, diterima %d, valid %d; periksa karakter, bacaan, arti dan duplikat", r.Count, produced, valid)
	}
	in.MeaningsID = make([]string, 0, len(current.MeaningsID)+len(out.Meanings))
	in.MeaningsID = append(in.MeaningsID, current.MeaningsID...)
	seen := ai.Exclusions(current.MeaningsID)
	for _, meaning := range out.Meanings {
		key := ai.Key(meaning)
		if key != "" && !seen[key] {
			in.MeaningsID = append(in.MeaningsID, meaning)
			seen[key] = true
		}
	}
	in.ManualExamples = append(in.ManualExamples, out.Examples...)
	if err := in.Validate(); err != nil {
		return UpdateKanjiInput{}, err
	}
	return in, nil
}
