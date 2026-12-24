package grammar

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

type agentGrammarCandidate struct {
	MeaningShort string   `json:"meaning_short"`
	Formula      []string `json:"formula"`
	Explanation  string   `json:"explanation_html"`
	Notes        string   `json:"notes_html"`
	Examples     []struct {
		Japanese      string     `json:"japanese"`
		Indonesian    string     `json:"indonesian"`
		HighlightText string     `json:"highlight_text"`
		Tokens        []string   `json:"tokens"`
		Distractors   []string   `json:"distractors"`
		Furigana      []Furigana `json:"furigana"`
	} `json:"examples"`
}

// PrepareAgentDraft validates the complete Bunpou batch and preserves existing point metadata on append.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *AdminPointDetail) (PointInput, error) {
	var r grammarAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return PointInput{}, fmt.Errorf("request: %w", err)
	}
	if err := r.validate(); err != nil {
		return PointInput{}, err
	}
	var raw agentGrammarCandidate
	if err := ai.Decode(candidate, &raw); err != nil {
		return PointInput{}, fmt.Errorf("candidate: %w", err)
	}

	in := PointInput{Level: r.Level, Pattern: r.Pattern}
	selfID := uuid.Nil
	if current == nil {
		if r.Mode != "full" {
			return PointInput{}, errors.New("buat pola baru dengan mode full")
		}
		var dest struct {
			TopicID    uuid.UUID `json:"topic_id"`
			OrderIndex int       `json:"order_index"`
		}
		if err := ai.Decode(destination, &dest); err != nil {
			return PointInput{}, fmt.Errorf("destination: %w", err)
		}
		in.TopicID, in.OrderIndex = dest.TopicID, dest.OrderIndex
	} else {
		if err := ai.Decode(destination, &struct{}{}); err != nil {
			return PointInput{}, fmt.Errorf("destination: %w", err)
		}
		if r.Mode != "examples" || current.Level != r.Level || current.Pattern != r.Pattern {
			return PointInput{}, errors.New("gunakan mode examples pada pola dan level tujuan")
		}
		if current.IsPublished || current.ID == uuid.Nil || current.LevelID == uuid.Nil || current.ExampleCount != len(current.Examples) {
			return PointInput{}, errors.New("pola sudah terbit atau detail draf tidak lengkap")
		}
		selfID = current.ID
		levelID := current.LevelID
		in.TopicID, in.LevelID, in.OrderIndex, in.Version = current.TopicID, &levelID, current.OrderIndex, current.Version
		in.MeaningShort, in.Formula = current.MeaningShort, current.Formula
		in.ExplanationHTML, in.NotesHTML, in.RelatedPointIDs = current.ExplanationHTML, current.NotesHTML, current.RelatedPointIDs
		in.Examples = make([]ExampleInput, 0, len(current.Examples)+r.Count)
		for _, ex := range current.Examples {
			in.Examples = append(in.Examples, ExampleInput{
				Japanese: ex.Japanese, Indonesian: ex.Indonesian, HighlightText: ex.HighlightText,
				HighlightStart: ex.HighlightStart, HighlightEnd: ex.HighlightEnd, OrderIndex: ex.OrderIndex,
				Tokens: ex.Tokens, Distractors: ex.Distractors, Furigana: slices.Clone(ex.Furigana),
			})
			r.Exclude = append(r.Exclude, ex.Japanese)
		}
	}

	out := grammarAIResult{MeaningShort: raw.MeaningShort, Formula: raw.Formula, Explanation: raw.Explanation, Notes: raw.Notes,
		Examples: make([]ExampleInput, 0, len(raw.Examples))}
	for _, ex := range raw.Examples {
		out.Examples = append(out.Examples, ExampleInput{Japanese: ex.Japanese, Indonesian: ex.Indonesian,
			HighlightText: ex.HighlightText, Tokens: ex.Tokens, Distractors: ex.Distractors, Furigana: ex.Furigana})
	}
	produced, valid := r.validateOutput(&out)
	if produced != r.Count || valid != r.Count {
		return PointInput{}, fmt.Errorf("contoh: diminta %d, diterima %d, valid %d; periksa duplikat, susunan token, highlight dan furigana", r.Count, produced, valid)
	}
	if current == nil {
		in.MeaningShort, in.Formula = out.MeaningShort, out.Formula
		in.ExplanationHTML, in.NotesHTML = out.Explanation, out.Notes
	}
	in.Examples = append(in.Examples, out.Examples...)
	if err := in.Validate(current != nil, selfID); err != nil {
		return PointInput{}, err
	}
	return in, nil
}
