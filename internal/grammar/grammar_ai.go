package grammar

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type grammarAIRequest struct {
	Level   string   `json:"level"`
	Pattern string   `json:"pattern"`
	Mode    string   `json:"mode"`
	Count   int      `json:"count"`
	Source  string   `json:"source,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

type grammarAIResult struct {
	MeaningShort string         `json:"meaning_short"`
	Formula      []string       `json:"formula"`
	Explanation  string         `json:"explanation_html"`
	Notes        string         `json:"notes_html"`
	Examples     []ExampleInput `json:"examples"`
}

// @Summary Buat draf pola atau contoh Bunpou
// @Tags Admin Bunpou
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body grammarAIRequest true "Parameter generasi Bunpou"
// @Success 200 {object} ai.Response{data=grammarAIResult}
// @Failure 400,429,502,503 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Router /admin/grammar/ai/generate [post]
func (h *Handler) generateGrammar() fiber.Handler {
	return ai.Handler(h.generator, "grammar", func(ctx context.Context, user uuid.UUID, r grammarAIRequest) (grammarAIResult, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return grammarAIResult{}, ai.Meta{}, err
		}
		prompt := AgentPrompt()
		return ai.Generate(ctx, h.generator, user, "grammar", r.Mode, r, prompt, r.Count, r.validateOutput)
	})
}

func (r *grammarAIRequest) validate() error {
	r.Pattern = strings.TrimSpace(r.Pattern)
	if !ai.ValidLevel(r.Level) || r.Pattern == "" || utf8.RuneCountInString(r.Pattern) > 160 ||
		(r.Mode != "full" && r.Mode != "examples") || r.Count < 1 || r.Count > 8 ||
		utf8.RuneCountInString(r.Source) > 8000 || len(r.Exclude) > 100 {
		return errors.New("isi pola, level JLPT, mode, dan jumlah contoh 1–8")
	}
	return nil
}

// AgentPrompt describes the raw Bunpou candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	return ai.Prompt{
		Name: "bunpou_v1", MaxOutputTokens: 5500,
		Instructions: "Buat contoh kalimat Jepang yang benar-benar memakai pola pattern, dengan arti Indonesia dan kutipan highlight_text persis dari kalimat. tokens berisi potongan susun kalimat dalam urutan benar, minimal 4 potongan termasuk tanda baca bila perlu; gabungkan kembali menjadi kalimat utuh. distractors tidak boleh sama dengan token. Jangan masukkan koma ASCII, pipa, atau baris baru ke dalam potongan. Gabungan text dari furigana harus sama persis dengan japanese; isi reading kosong untuk kana. Jangan ulangi kalimat di exclude. Mode full: isi arti singkat, rumus, penjelasan dan catatan dalam teks polos. Mode examples: kosongkan metadata tersebut. Gunakan source jika diberikan.",
		Schema: ai.Object(map[string]ai.Schema{
			"meaning_short": ai.String(), "formula": ai.Array(ai.String()), "explanation_html": ai.String(), "notes_html": ai.String(),
			"examples": ai.Array(ai.Object(map[string]ai.Schema{
				"japanese": ai.String(), "indonesian": ai.String(), "highlight_text": ai.String(),
				"tokens": ai.Array(ai.String()), "distractors": ai.Array(ai.String()),
				"furigana": ai.Array(ai.Object(map[string]ai.Schema{"text": ai.String(), "reading": ai.String()})),
			})),
		}),
	}
}

func (r grammarAIRequest) validateOutput(out *grammarAIResult) (int, int) {
	produced := len(out.Examples)
	if r.Mode == "full" {
		out.MeaningShort = strings.TrimSpace(out.MeaningShort)
		out.Formula = cleanTrimmedList(out.Formula, false)
		out.Explanation = ai.ParagraphHTML(out.Explanation)
		out.Notes = ai.ParagraphHTML(out.Notes)
		if out.MeaningShort == "" || utf8.RuneCountInString(out.MeaningShort) > 240 || len(out.Formula) == 0 || out.Explanation == "" {
			return produced, 0
		}
	} else {
		out.MeaningShort, out.Explanation, out.Notes = "", "", ""
		out.Formula = []string{}
	}
	seen := ai.Exclusions(r.Exclude)
	valid := out.Examples[:0]
	for _, ex := range out.Examples {
		ex.Japanese, ex.Indonesian, ex.HighlightText = strings.TrimSpace(ex.Japanese), strings.TrimSpace(ex.Indonesian), strings.TrimSpace(ex.HighlightText)
		ex.Tokens, ex.Distractors = cleanTrimmedList(ex.Tokens, false), cleanTrimmedList(ex.Distractors, true)
		key := ai.Key(ex.Japanese)
		if key == "" || seen[key] || ex.Indonesian == "" || ex.HighlightText == "" ||
			!strings.Contains(ex.Japanese, ex.HighlightText) || len(ex.Tokens) < 4 ||
			strings.Join(ex.Tokens, "") != strings.Join(strings.Fields(ex.Japanese), "") ||
			slices.ContainsFunc(ex.Tokens, hasEditorDelimiter) || slices.ContainsFunc(ex.Distractors, hasEditorDelimiter) ||
			slices.ContainsFunc(ex.Furigana, func(part Furigana) bool { return part.Text == "" || strings.TrimSpace(part.Text) != part.Text }) ||
			slices.ContainsFunc(ex.Distractors, func(item string) bool { return slices.Contains(ex.Tokens, item) }) {
			continue
		}
		var rebuilt strings.Builder
		for _, part := range ex.Furigana {
			rebuilt.WriteString(part.Text)
		}
		if rebuilt.String() != ex.Japanese {
			continue
		}
		ex.HighlightStart, ex.HighlightEnd, ex.OrderIndex = nil, nil, len(valid)+1
		seen[key] = true
		valid = append(valid, ex)
		if len(valid) == r.Count {
			break
		}
	}
	out.Examples = valid
	return produced, len(valid)
}

func hasEditorDelimiter(token string) bool {
	return strings.ContainsAny(token, "|,\r\n")
}
