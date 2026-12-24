package listening

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

// PrepareAgentDraft validates the complete Choukai batch without rendering any audio.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *AdminSetDetail) (SetInput, error) {
	var r listeningAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return SetInput{}, fmt.Errorf("request: %w", err)
	}
	if err := r.validate(); err != nil {
		return SetInput{}, err
	}
	var out listeningAIOutput
	if err := ai.Decode(candidate, &out); err != nil {
		return SetInput{}, fmt.Errorf("candidate: %w", err)
	}

	in := SetInput{Level: r.Level, ItemType: r.ItemType}
	if current == nil {
		var dest struct {
			OrderIndex int `json:"order_index"`
		}
		if err := ai.Decode(destination, &dest); err != nil {
			return SetInput{}, fmt.Errorf("destination: %w", err)
		}
		in.OrderIndex = dest.OrderIndex
	} else {
		if err := ai.Decode(destination, &struct{}{}); err != nil {
			return SetInput{}, fmt.Errorf("destination: %w", err)
		}
		if current.Level != r.Level || current.ItemType != r.ItemType {
			return SetInput{}, errors.New("level dan tipe harus sama dengan set Choukai tujuan")
		}
		if current.IsPublished || current.ID == uuid.Nil || current.LevelID == uuid.Nil || current.ItemCount != len(current.Items) {
			return SetInput{}, errors.New("set Choukai sudah terbit atau detail draf tidak lengkap")
		}
		levelID := current.LevelID
		in.Title, in.Description, in.LevelID = current.Title, current.Description, &levelID
		in.OrderIndex, in.Version = current.OrderIndex, current.Version
		in.Items = make([]ItemInput, 0, len(current.Items)+r.Count)
		for _, item := range current.Items {
			id := item.ID
			options := make([]OptionInput, 0, len(item.Options))
			for _, opt := range item.Options {
				options = append(options, OptionInput{Index: opt.Index, Label: opt.Label,
					ImageMediaID: opt.ImageMediaID, ScriptText: opt.ScriptText, Voice: opt.Voice})
			}
			in.Items = append(in.Items, ItemInput{ID: &id, ItemType: item.ItemType, OrderIndex: item.OrderIndex,
				PromptText: item.PromptText, QuestionPosition: item.QuestionPosition, Script: slices.Clone(item.Script),
				SituationImageMediaID: item.SituationImageMediaID, Options: options,
				CorrectIndex: item.CorrectIndex, ExplanationHTML: item.ExplanationHTML})
			r.Exclude = append(r.Exclude, item.PromptText)
		}
	}

	produced, valid := r.validateOutput(&out)
	if produced != r.Count || valid != r.Count {
		return SetInput{}, fmt.Errorf("soal Choukai: diminta %d, diterima %d, valid %d; periksa duplikat, naskah, opsi dan kunci", r.Count, produced, valid)
	}
	if current == nil {
		in.Title, in.Description, in.Items = out.Title, out.Description, out.Valid
	} else {
		in.Items = append(in.Items, out.Valid...)
	}
	if err := in.Validate(current != nil); err != nil {
		return SetInput{}, err
	}
	return in, nil
}
