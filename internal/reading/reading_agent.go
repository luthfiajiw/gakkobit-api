package reading

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/google/uuid"
)

// PrepareAgentDraft validates a passage or appends questions based on the saved passage.
func PrepareAgentDraft(request, candidate, destination json.RawMessage, current *AdminReadingDetail) (ReadingInput, error) {
	var r readingAIRequest
	if err := ai.Decode(request, &r); err != nil {
		return ReadingInput{}, fmt.Errorf("request: %w", err)
	}
	if current != nil && r.Mode == "questions" {
		// Only the persisted passage is a source for append evidence.
		r.BodyRaw = current.BodyRaw
	}
	if err := r.validate(); err != nil {
		return ReadingInput{}, err
	}
	var out readingAIOutput
	if err := ai.Decode(candidate, &out); err != nil {
		return ReadingInput{}, fmt.Errorf("candidate: %w", err)
	}

	in := ReadingInput{Level: r.Level}
	if current == nil {
		if r.Mode == "questions" {
			return ReadingInput{}, errors.New("buat bacaan baru dengan mode full atau passage")
		}
		var dest struct {
			OrderIndex int `json:"order_index"`
		}
		if err := ai.Decode(destination, &dest); err != nil {
			return ReadingInput{}, fmt.Errorf("destination: %w", err)
		}
		in.OrderIndex = dest.OrderIndex
	} else {
		if err := ai.Decode(destination, &struct{}{}); err != nil {
			return ReadingInput{}, fmt.Errorf("destination: %w", err)
		}
		if r.Mode != "questions" || current.Level != r.Level {
			return ReadingInput{}, errors.New("gunakan mode questions pada level bacaan tujuan")
		}
		if current.IsPublished || current.ID == uuid.Nil || current.LevelID == uuid.Nil || current.QuestionCount != len(current.Questions) {
			return ReadingInput{}, errors.New("bacaan sudah terbit atau detail draf tidak lengkap")
		}
		if len(out.Paragraphs) != 0 || out.Title != "" {
			return ReadingInput{}, errors.New("kandidat mode questions tidak boleh memuat judul atau paragraf baru")
		}
		levelID := current.LevelID
		in.Title, in.BodyRaw, in.Version = current.Title, current.BodyRaw, current.Version
		in.LevelID, in.OrderIndex = &levelID, current.OrderIndex
		in.Translations = slices.Clone(current.Translations)
		in.TokenOverrides = slices.Clone(current.TokenOverrides)
		in.Questions = make([]QuestionInput, 0, len(current.Questions)+r.QuestionCount)
		for _, q := range current.Questions {
			in.Questions = append(in.Questions, QuestionInput{
				PromptText: q.PromptText, Options: slices.Clone(q.Options), CorrectIndex: q.CorrectIndex,
				Explanation: q.Explanation, OrderIndex: q.OrderIndex,
			})
			r.Exclude = append(r.Exclude, q.PromptText)
		}
	}

	want := r.QuestionCount
	if r.Mode == "passage" {
		if len(out.Questions) != 0 || r.QuestionCount != 0 {
			return ReadingInput{}, fmt.Errorf("mode passage: diminta 0 soal; request %d, kandidat %d", r.QuestionCount, len(out.Questions))
		}
		want = 1
	}
	if current == nil && len(out.Paragraphs) != r.ParagraphCount {
		return ReadingInput{}, fmt.Errorf("paragraf: diminta %d, diterima %d", r.ParagraphCount, len(out.Paragraphs))
	}
	produced, valid := r.validateReading(&out)
	if produced != want || valid != want {
		return ReadingInput{}, fmt.Errorf("Dokkai: diminta %d, diterima %d, valid %d; periksa teks, kutipan, duplikat, opsi dan kunci", want, produced, valid)
	}
	if current == nil {
		in.Title, in.BodyRaw, in.Translations = out.Validated.Title, out.Validated.BodyRaw, out.Validated.Translations
		in.Questions = make([]QuestionInput, 0, len(out.Validated.Questions))
	}
	for _, q := range out.Validated.Questions {
		in.Questions = append(in.Questions, q.QuestionInput)
	}
	if err := in.Validate(current != nil); err != nil {
		return ReadingInput{}, err
	}
	return in, nil
}
