package question

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

type agentSetDestination struct {
	Title        string     `json:"title"`
	Kind         string     `json:"kind"`
	OrderIndex   *int16     `json:"order_index"`
	PassingScore *int16     `json:"passing_score"`
	LessonID     *uuid.UUID `json:"lesson_id"`
	ModuleID     *uuid.UUID `json:"module_id"`
}

// PrepareAgentDraft validates the entire batch and returns an unpublished editor payload.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *ContentDetailResponse) (SetInput, error) {
	var r questionAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return SetInput{}, fmt.Errorf("request: %w", err)
	}
	if err := r.validate(); err != nil {
		return SetInput{}, err
	}
	var out questionAIOutput
	if err := ai.Decode(candidate, &out); err != nil {
		return SetInput{}, fmt.Errorf("candidate: %w", err)
	}

	var in SetInput
	if current == nil {
		var dest agentSetDestination
		if err := ai.Decode(destination, &dest); err != nil {
			return SetInput{}, fmt.Errorf("destination: %w", err)
		}
		if dest.OrderIndex == nil || dest.PassingScore == nil {
			return SetInput{}, errors.New("destination memerlukan order_index dan passing_score")
		}
		in = SetInput{Title: strings.TrimSpace(dest.Title), Kind: dest.Kind, Skill: "reading",
			LessonID: dest.LessonID, ModuleID: dest.ModuleID, OrderIndex: *dest.OrderIndex, PassingScore: *dest.PassingScore}
	} else {
		if err := ai.Decode(destination, &struct{}{}); err != nil {
			return SetInput{}, fmt.Errorf("destination: %w", err)
		}
		var err error
		in, err = editableAgentSet(current)
		if err != nil {
			return SetInput{}, err
		}
		for _, q := range in.Questions {
			stimulus := ""
			if q.StimulusText != nil {
				stimulus = *q.StimulusText
			}
			r.Exclude = append(r.Exclude, q.PromptText+"\n"+stimulus)
		}
	}

	produced, valid := r.validateQuestions(&out)
	if produced != r.Count || valid != r.Count {
		return SetInput{}, fmt.Errorf("soal: diminta %d, diterima %d, valid %d; periksa duplikat, stimulus, opsi dan kunci", r.Count, produced, valid)
	}
	in.Questions = append(in.Questions, out.Validated...)
	if (in.LessonID != nil && *in.LessonID == uuid.Nil) || (in.ModuleID != nil && *in.ModuleID == uuid.Nil) {
		return SetInput{}, errors.New("ID penempatan question set tidak valid")
	}
	if err := in.Validate(true); err != nil {
		return SetInput{}, err
	}
	return in, nil
}

func editableAgentSet(current *ContentDetailResponse) (SetInput, error) {
	// Persisted data has extra read-only fields, including IDs on questions and options.
	var live struct {
		SetInput
		IsPublished *bool      `json:"is_published"`
		ArchivedAt  *time.Time `json:"archived_at"`
	}
	if err := json.Unmarshal(current.Data, &live); err != nil || live.IsPublished == nil || live.Questions == nil {
		return SetInput{}, errors.New("detail question set tidak lengkap")
	}
	if *live.IsPublished || live.ArchivedAt != nil || live.Skill != "reading" {
		return SetInput{}, errors.New("hanya question set reading yang belum terbit dan tidak diarsipkan dapat ditambah")
	}
	if draft := bytes.TrimSpace(current.Draft); len(draft) > 0 && !bytes.Equal(draft, []byte("null")) {
		var in SetInput
		if err := ai.Decode(draft, &in); err != nil || in.Skill != "reading" {
			return SetInput{}, errors.New("draf question set reading tidak valid")
		}
		return in, nil
	}
	return live.SetInput, nil
}
