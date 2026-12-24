package reading

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type readingAIRequest struct {
	Mode               string   `json:"mode"`
	Level              string   `json:"level"`
	Topic              string   `json:"topic,omitempty"`
	BodyRaw            string   `json:"body_raw,omitempty"`
	Source             string   `json:"source,omitempty"`
	PassageType        string   `json:"passage_type,omitempty"`
	ParagraphCount     int      `json:"paragraph_count,omitempty"`
	QuestionCount      int      `json:"question_count,omitempty"`
	OptionCount        int      `json:"option_count,omitempty"`
	Difficulty         string   `json:"difficulty,omitempty"`
	IncludeTranslation bool     `json:"include_translation"`
	IncludeExplanation bool     `json:"include_explanation"`
	Exclude            []string `json:"exclude,omitempty"`
}

type readingAIQuestion struct {
	Prompt      string   `json:"prompt_text"`
	Options     []string `json:"options"`
	Correct     *int     `json:"correct_index"`
	Explanation string   `json:"explanation"`
	Evidence    string   `json:"evidence"`
}

type readingAIOutput struct {
	Title      string `json:"title"`
	Paragraphs []struct {
		Japanese   string `json:"japanese"`
		Indonesian string `json:"indonesian"`
	} `json:"paragraphs"`
	Questions []readingAIQuestion `json:"questions"`
	Validated readingAIResult     `json:"-"`
}

type readingAIResult struct {
	Title        string                    `json:"title"`
	BodyRaw      string                    `json:"body_raw"`
	Translations []string                  `json:"translations"`
	Questions    []readingAIResultQuestion `json:"questions"`
}

type readingAIResultQuestion struct {
	QuestionInput
	Evidence string `json:"evidence"`
}

func (r readingAIRequest) validate() error {
	if !validLevel(r.Level) || !ai.ValidDifficulty(r.Difficulty) || len(r.Exclude) > 100 || utf8.RuneCountInString(r.Source) > 8000 {
		return errors.New("level, kesulitan, atau daftar soal yang dikecualikan tidak valid")
	}
	switch r.Mode {
	case "full", "passage":
		if strings.TrimSpace(r.Topic) == "" || utf8.RuneCountInString(r.Topic) > 160 ||
			r.ParagraphCount < 1 || r.ParagraphCount > 8 {
			return errors.New("isi topik dan pilih 1–8 paragraf")
		}
		switch r.PassageType {
		case "", "short_story", "announcement", "email", "article", "dialogue", "information":
		default:
			return errors.New("jenis bacaan tidak valid")
		}
	case "questions":
		if strings.TrimSpace(r.BodyRaw) == "" || utf8.RuneCountInString(r.BodyRaw) > 20000 {
			return errors.New("isi teks sumber (maksimal 20.000 karakter)")
		}
	default:
		return errors.New("mode generasi Dokkai tidak valid")
	}
	if r.Mode != "passage" && (r.QuestionCount < 1 || r.QuestionCount > 10 || r.OptionCount < 2 || r.OptionCount > 6) {
		return errors.New("pilih 1–10 soal dengan 2–6 opsi")
	}
	return nil
}

// generateReading godoc
// @Summary Buat kandidat bacaan atau soal Dokkai
// @Tags Admin Dokkai
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body readingAIRequest true "Parameter generasi bacaan"
// @Success 200 {object} ai.Response{data=readingAIResult}
// @Failure 400 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Failure 429,502,503 {object} ai.ErrorResponse
// @Router /admin/readings/ai/generate [post]
func (h *Handler) generateReading() fiber.Handler {
	return ai.Handler(h.generator, "reading", func(ctx context.Context, user uuid.UUID, r readingAIRequest) (readingAIResult, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return readingAIResult{}, ai.Meta{}, err
		}
		prompt := AgentPrompt()
		count := r.QuestionCount
		if r.Mode == "passage" {
			count = 1
		}
		result, meta, err := ai.Generate(ctx, h.generator, user, "reading", r.Mode, r, prompt, count, r.validateReading)
		return result.Validated, meta, err
	})
}

// AgentPrompt describes the raw Dokkai candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	return ai.Prompt{
		Name: "dokkai_v1", MaxOutputTokens: 8500,
		Instructions: "Mode full atau passage: buat judul dan paragraph_count paragraf bahasa Jepang, tanpa baris kosong di dalam satu paragraf; gunakan source sebagai referensi jika diberikan dan terjemahkan dalam bahasa Indonesia bila include_translation aktif. Mode questions: jangan buat judul atau paragraf, gunakan body_raw sebagai satu-satunya sumber. Mode passage: questions harus kosong. Selain mode passage, buat question_count soal yang hanya dapat dijawab berdasarkan bacaan, dengan option_count opsi unik, satu jawaban benar dan correct_index berbasis nol. evidence wajib berupa kutipan verbatim singkat dari bacaan yang mendukung jawaban. Isi explanation bila diminta; jika tidak, gunakan string kosong. Hindari mengulang pertanyaan di exclude.",
		Schema: ai.Object(map[string]ai.Schema{
			"title":      ai.String(),
			"paragraphs": ai.Array(ai.Object(map[string]ai.Schema{"japanese": ai.String(), "indonesian": ai.String()})),
			"questions": ai.Array(ai.Object(map[string]ai.Schema{
				"prompt_text": ai.String(), "options": ai.Array(ai.String()), "correct_index": ai.Integer(),
				"explanation": ai.String(), "evidence": ai.String(),
			})),
		}),
	}
}

func (r readingAIRequest) validateReading(out *readingAIOutput) (int, int) {
	result := readingAIResult{Translations: []string{}, Questions: []readingAIResultQuestion{}}
	body := r.BodyRaw
	produced := len(out.Questions)
	if r.Mode == "passage" && len(out.Paragraphs) > 0 {
		produced = 1
	}
	if r.Mode != "questions" {
		result.Title = strings.TrimSpace(out.Title)
		if result.Title == "" || utf8.RuneCountInString(result.Title) > 160 || len(out.Paragraphs) != r.ParagraphCount {
			return produced, 0
		}
		paragraphs := make([]string, 0, len(out.Paragraphs))
		for _, paragraph := range out.Paragraphs {
			translation := strings.TrimSpace(paragraph.Indonesian)
			if len(SplitParagraphs(paragraph.Japanese)) != 1 || (r.IncludeTranslation && translation == "") {
				return produced, 0
			}
			paragraphs = append(paragraphs, strings.TrimSpace(paragraph.Japanese))
			if r.IncludeTranslation {
				result.Translations = append(result.Translations, translation)
			}
		}
		body = strings.Join(paragraphs, "\n\n")
		if utf8.RuneCountInString(body) > 20000 || len(SplitParagraphs(body)) != r.ParagraphCount {
			return produced, 0
		}
		result.BodyRaw = body
	}
	if r.Mode == "passage" {
		out.Validated = result
		return produced, 1
	}
	seen := make(map[string]bool)
	for _, key := range r.Exclude {
		seen[ai.Key(key)] = true
	}
	for _, q := range out.Questions {
		prompt, evidence, explanation := strings.TrimSpace(q.Prompt), strings.TrimSpace(q.Evidence), strings.TrimSpace(q.Explanation)
		if prompt == "" || seen[ai.Key(prompt)] || evidence == "" || !strings.Contains(body, evidence) ||
			q.Correct == nil || *q.Correct < 0 || *q.Correct >= len(q.Options) ||
			len(q.Options) != r.OptionCount || !ai.Distinct(q.Options) || (r.IncludeExplanation && explanation == "") {
			continue
		}
		seen[ai.Key(prompt)] = true
		item := QuestionInput{PromptText: prompt, CorrectIndex: int16(*q.Correct), OrderIndex: len(result.Questions) + 1}
		if r.IncludeExplanation {
			item.Explanation = explanation
		}
		for _, label := range q.Options {
			item.Options = append(item.Options, QuestionOption{Label: strings.TrimSpace(label)})
		}
		result.Questions = append(result.Questions, readingAIResultQuestion{item, evidence})
		if len(result.Questions) == r.QuestionCount {
			break
		}
	}
	out.Validated = result
	return produced, len(result.Questions)
}
