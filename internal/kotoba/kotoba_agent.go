package kotoba

import (
	"encoding/json"
	"errors"
	"fmt"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

type agentTopicDestination struct {
	Category     string    `json:"category"`
	OrderIndex   int       `json:"order_index"`
	CoverMediaID uuid.UUID `json:"cover_media_id"`
}

// PrepareAgentDraft validates the entire batch and returns an inactive topic payload.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *Topic) (TopicInput, error) {
	var r kotobaAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return TopicInput{}, fmt.Errorf("request: %w", err)
	}
	if err := r.validate(); err != nil {
		return TopicInput{}, err
	}
	var out kotobaAIOutput
	if err := ai.Decode(candidate, &out); err != nil {
		return TopicInput{}, fmt.Errorf("candidate: %w", err)
	}

	in := TopicInput{Level: r.Level}
	switch {
	case current != nil:
		if err := ai.Decode(destination, &struct{}{}); err != nil {
			return TopicInput{}, fmt.Errorf("destination: %w", err)
		}
		if r.Mode == "generate_topic" || current.Level != r.Level {
			return TopicInput{}, errors.New("gunakan from_list atau generate_vocabulary pada level topik tujuan")
		}
		if current.ID == uuid.Nil || current.IsActive == nil || current.IsVisible == nil ||
			current.CoverMediaID == nil || current.Version == nil || current.VocabularyCount != len(current.Vocabulary) {
			return TopicInput{}, errors.New("detail topik tidak lengkap")
		}
		if *current.IsActive {
			return TopicInput{}, errors.New("topik aktif tidak dapat ditambah")
		}
		in.Title, in.Description, in.Category = current.Title, current.Description, current.Category
		in.OrderIndex, in.CoverMediaID = current.OrderIndex, *current.CoverMediaID
		in.Version, in.IsVisible = *current.Version, *current.IsVisible
		in.Vocabulary = make([]VocabularyInput, 0, len(current.Vocabulary)+r.Count)
		for _, word := range current.Vocabulary {
			id := word.ID
			in.Vocabulary = append(in.Vocabulary, VocabularyInput{ID: &id, WordFields: word.WordFields})
			r.Exclude = append(r.Exclude, word.Kanji+"\n"+word.Hiragana)
		}
	case r.Mode == "generate_topic":
		var dest agentTopicDestination
		if err := ai.Decode(destination, &dest); err != nil {
			return TopicInput{}, fmt.Errorf("destination: %w", err)
		}
		in.Category, in.OrderIndex, in.CoverMediaID = dest.Category, dest.OrderIndex, dest.CoverMediaID
	default:
		var dest struct {
			agentTopicDestination
			Title       string `json:"title"`
			Description string `json:"description"`
		}
		if err := ai.Decode(destination, &dest); err != nil {
			return TopicInput{}, fmt.Errorf("destination: %w", err)
		}
		in.Category, in.OrderIndex, in.CoverMediaID = dest.Category, dest.OrderIndex, dest.CoverMediaID
		in.Title, in.Description = dest.Title, dest.Description
	}
	if in.CoverMediaID == uuid.Nil {
		return TopicInput{}, errors.New("cover_media_id wajib menunjuk sampul yang sudah siap")
	}

	produced, valid := r.validateVocabulary(&out)
	if produced != r.Count || valid != r.Count {
		return TopicInput{}, fmt.Errorf("kosakata: diminta %d, diterima %d, valid %d; periksa duplikat, bacaan, jenis dan kata sumber", r.Count, produced, valid)
	}
	if r.Mode == "generate_topic" {
		in.Title, in.Description = out.Title, out.Description
	}
	if in.Vocabulary == nil {
		in.Vocabulary = make([]VocabularyInput, 0, valid)
	}
	for _, word := range out.Vocabulary {
		in.Vocabulary = append(in.Vocabulary, VocabularyInput{WordFields: word})
	}
	if err := in.Validate(current != nil); err != nil {
		return TopicInput{}, err
	}
	return in, nil
}
