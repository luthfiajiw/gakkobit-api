package question

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/ai"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type questionAIRequest struct {
	SourceType            string   `json:"source_type"`
	Topic                 string   `json:"topic,omitempty"`
	SourceText            string   `json:"source_text,omitempty"`
	Level                 string   `json:"level"`
	Count                 int      `json:"count"`
	Difficulty            string   `json:"difficulty,omitempty"`
	OptionCount           int      `json:"option_count"`
	IncludeExplanation    bool     `json:"include_explanation"`
	InstructionLanguage   string   `json:"instruction_language"`
	AdditionalInstruction string   `json:"additional_instruction,omitempty"`
	Exclude               []string `json:"exclude,omitempty"`
}

func (r questionAIRequest) validate() error {
	if (r.SourceType != "topic" && r.SourceType != "text") ||
		(r.SourceType == "topic" && strings.TrimSpace(r.Topic) == "") ||
		(r.SourceType == "text" && strings.TrimSpace(r.SourceText) == "") {
		return errors.New("pilih dan isi topik atau materi sumber")
	}
	if (r.Level != "KANA" && !ai.ValidLevel(r.Level)) || !ai.ValidDifficulty(r.Difficulty) ||
		r.Count < 1 || r.Count > 20 || r.OptionCount < 2 || r.OptionCount > 4 ||
		(r.InstructionLanguage != "id" && r.InstructionLanguage != "ja") {
		return errors.New("level, kesulitan, jumlah soal, opsi, atau bahasa instruksi tidak valid")
	}
	if utf8.RuneCountInString(r.SourceText) > 8000 || utf8.RuneCountInString(r.Topic) > 160 ||
		utf8.RuneCountInString(r.AdditionalInstruction) > 500 || len(r.Exclude) > 100 {
		return errors.New("masukan generasi soal melebihi batas")
	}
	return nil
}

type questionAICandidate struct {
	Prompt      string   `json:"prompt_text"`
	Stimulus    string   `json:"stimulus_text"`
	Options     []string `json:"options"`
	Correct     *int     `json:"correct_index"`
	Explanation string   `json:"explanation"`
}

type questionAIOutput struct {
	Questions []questionAICandidate `json:"questions"`
	Validated []QuestionInput       `json:"-"`
}

type questionAIResult struct {
	Questions []QuestionInput `json:"questions"`
}

// generateQuestions godoc
// @Summary Buat kandidat soal pilihan ganda untuk Question Set
// @Tags Admin Question Sets
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body questionAIRequest true "Parameter generasi soal"
// @Success 200 {object} ai.Response{data=questionAIResult}
// @Failure 400 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Failure 429,502,503 {object} ai.ErrorResponse
// @Router /admin/question-sets/ai/generate [post]
func (h *Handler) generateQuestions() fiber.Handler {
	return ai.Handler(h.generator, "question", func(ctx context.Context, user uuid.UUID, r questionAIRequest) (questionAIResult, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return questionAIResult{}, ai.Meta{}, err
		}
		prompt := AgentPrompt()
		operation := "generate"
		if r.Count == 1 && len(r.Exclude) > 0 {
			operation = "regenerate"
		}
		result, meta, err := ai.Generate(ctx, h.generator, user, "question", operation, r, prompt, r.Count, r.validateQuestions)
		return questionAIResult{Questions: result.Validated}, meta, err
	})
}

// AgentPrompt describes the raw Question Set candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	return ai.Prompt{
		Name: "question_set_v1", MaxOutputTokens: 7000,
		Instructions: "Buat count soal reading pilihan ganda. Gunakan stimulus teks Jepang yang tidak kosong; bila source_type text, gunakan materi itu sebagai sumber fakta. Isi option_count opsi yang unik dengan tepat satu jawaban benar, correct_index berbasis nol. Gunakan bahasa instruction_language hanya untuk instruksi soal. Isi explanation dalam bahasa Indonesia jika include_explanation, atau string kosong. Jangan ulangi pasangan prompt dan stimulus di exclude (dipisah baris baru).",
		Schema: ai.Object(map[string]ai.Schema{"questions": ai.Array(ai.Object(map[string]ai.Schema{
			"prompt_text": ai.String(), "stimulus_text": ai.String(), "options": ai.Array(ai.String()),
			"correct_index": ai.Integer(), "explanation": ai.String(),
		}))}),
	}
}

func (r questionAIRequest) validateQuestions(out *questionAIOutput) (int, int) {
	seen := make(map[string]bool)
	for _, key := range r.Exclude {
		seen[ai.Key(key)] = true
	}
	for _, q := range out.Questions {
		prompt, stimulus, explanation := strings.TrimSpace(q.Prompt), strings.TrimSpace(q.Stimulus), strings.TrimSpace(q.Explanation)
		key := ai.Key(prompt + "\n" + stimulus)
		if prompt == "" || stimulus == "" || seen[key] ||
			(q.Correct == nil || *q.Correct < 0 || *q.Correct >= len(q.Options)) ||
			len(q.Options) != r.OptionCount || !ai.Distinct(q.Options) || (r.IncludeExplanation && explanation == "") {
			continue
		}
		seen[key] = true
		item := QuestionInput{QuestionType: string(QuestionTypeMultipleChoice), PromptText: prompt, StimulusText: &stimulus, Points: 1}
		if r.IncludeExplanation {
			item.Explanation = &explanation
		}
		for i, label := range q.Options {
			item.Options = append(item.Options, OptionInput{Label: strings.TrimSpace(label), IsCorrect: i == *q.Correct})
		}
		out.Validated = append(out.Validated, item)
		if len(out.Validated) == r.Count {
			break
		}
	}
	return len(out.Questions), len(out.Validated)
}
