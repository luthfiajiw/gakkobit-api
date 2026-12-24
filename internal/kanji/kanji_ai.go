package kanji

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/ai"
	"nihon-no-hikari-api/pkg/jatokenizer"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type kanjiAIRequest struct {
	ID      uuid.UUID `json:"id"`
	Level   string    `json:"level"`
	Count   int       `json:"count"`
	Exclude []string  `json:"exclude,omitempty"`
}

type kanjiAIResult struct {
	Meanings []string             `json:"meanings_id"`
	Examples []ManualExampleInput `json:"examples"`
}

// @Summary Sarankan arti dan contoh kosakata untuk Kanji
// @Tags Admin Kanji
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body kanjiAIRequest true "Parameter generasi Kanji"
// @Success 200 {object} ai.Response{data=kanjiAIResult}
// @Failure 400,429,502,503 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Router /admin/kanji/ai/generate [post]
func (h *Handler) generateKanji() fiber.Handler {
	return ai.Handler(h.generator, "kanji", func(ctx context.Context, user uuid.UUID, r kanjiAIRequest) (kanjiAIResult, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return kanjiAIResult{}, ai.Meta{}, err
		}
		detail, err := h.service.GetAdminDetail(ctx, r.ID)
		if err != nil {
			return kanjiAIResult{}, ai.Meta{}, errors.New("entri kanji belum dapat dibaca")
		}
		input := struct {
			Character string   `json:"character"`
			Level     string   `json:"level"`
			Count     int      `json:"count"`
			Onyomi    []string `json:"onyomi"`
			Kunyomi   []string `json:"kunyomi"`
			Exclude   []string `json:"exclude"`
		}{detail.Character, r.Level, r.Count, detail.Onyomi, detail.Kunyomi, r.Exclude}
		for _, ex := range detail.KotobaExamples {
			input.Exclude = append(input.Exclude, ex.Kanji)
		}
		for _, ex := range detail.ManualExamples {
			input.Exclude = append(input.Exclude, ex.Word)
		}
		prompt := AgentPrompt()
		return ai.Generate(ctx, h.generator, user, "kanji", "generate", input, prompt, r.Count, func(out *kanjiAIResult) (int, int) {
			return validateKanjiAIOutput(out, detail.Character, r.Count, input.Exclude)
		})
	})
}

func (r kanjiAIRequest) validate() error {
	if r.ID == uuid.Nil || !ai.ValidLevel(r.Level) || r.Count < 1 || r.Count > 12 || len(r.Exclude) > 100 {
		return errors.New("pilih kanji, level JLPT, dan 1–12 contoh")
	}
	return nil
}

// AgentPrompt describes the raw Kanji candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	return ai.Prompt{
		Name: "kanji_v1", MaxOutputTokens: 3000,
		Instructions: "Sarankan arti Indonesia ringkas kanji character dan count kosakata Jepang sungguhan yang mengandung kanji tersebut. Tiap contoh berisi bacaan hiragana dan arti sesuai konteks. Gunakan bacaan referensi jika relevan. Jangan ulangi kata dari exclude.",
		Schema: ai.Object(map[string]ai.Schema{
			"meanings_id": ai.Array(ai.String()),
			"examples": ai.Array(ai.Object(map[string]ai.Schema{
				"word": ai.String(), "reading": ai.String(), "meaning_id": ai.String(),
			})),
		}),
	}
}

func validateKanjiAIOutput(out *kanjiAIResult, character string, count int, excluded []string) (int, int) {
	produced := len(out.Examples)
	out.Meanings = cleanStringList(out.Meanings)
	seen := ai.Exclusions(excluded)
	filtered := out.Examples[:0]
	for _, ex := range out.Examples {
		ex.Word = strings.TrimSpace(ex.Word)
		ex.Reading = jatokenizer.KatakanaToHiragana(strings.TrimSpace(ex.Reading))
		ex.MeaningID = strings.TrimSpace(ex.MeaningID)
		key := ai.Key(ex.Word)
		if !strings.Contains(ex.Word, character) || seen[key] || ex.Reading == "" || ex.MeaningID == "" ||
			utf8.RuneCountInString(ex.Word) > 80 || strings.ContainsFunc(ex.Reading, func(r rune) bool {
			return (r < 'ぁ' || r > 'ゖ') && r != 'ー'
		}) {
			continue
		}
		seen[key] = true
		ex.Furigana = []Furigana{{Text: ex.Word, Reading: ex.Reading}}
		ex.OrderIndex = len(filtered) + 1
		filtered = append(filtered, ex)
		if len(filtered) == count {
			break
		}
	}
	out.Examples = filtered
	return produced, len(filtered)
}
