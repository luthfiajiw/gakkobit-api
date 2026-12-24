package jlpt

import (
	"encoding/json"
	"errors"
	"fmt"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

// PrepareAgentDraft validates every bank question and sets each one explicitly inactive.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *AdminStimulusGroup) ([]QuestionInput, error) {
	var r questionAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	if err := r.validate(); err != nil {
		return nil, err
	}
	if err := ai.Decode(destination, &struct{}{}); err != nil {
		return nil, fmt.Errorf("destination: %w", err)
	}
	if r.StimulusGroupID != nil {
		if *r.StimulusGroupID == uuid.Nil || current == nil || current.ID != *r.StimulusGroupID {
			return nil, errors.New("detail grup stimulus tidak cocok dengan permintaan")
		}
		if _, err := r.stimulusText(*current); err != nil {
			return nil, err
		}
	} else if current != nil {
		return nil, errors.New("stimulus_group_id wajib diisi untuk menggunakan grup stimulus")
	}
	var out questionAIOutput
	if err := ai.Decode(candidate, &out); err != nil {
		return nil, fmt.Errorf("candidate: %w", err)
	}
	produced, valid := r.validateOutput(&out)
	if produced != r.Count || valid != r.Count {
		return nil, fmt.Errorf("soal JLPT: diminta %d, diterima %d, valid %d; periksa duplikat, opsi, stimulus dan kesulitan", r.Count, produced, valid)
	}
	questions := make([]QuestionInput, 0, valid)
	for _, draft := range out.Valid {
		questions = append(questions, draft.Question)
	}
	return questions, nil
}
