package listening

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

type listeningAIRequest struct {
	Level     string   `json:"level"`
	ItemType  ItemType `json:"item_type"`
	Topic     string   `json:"topic"`
	Count     int      `json:"count"`
	TurnCount int      `json:"turn_count"`
	Voices    []string `json:"voices"`
	Source    string   `json:"source,omitempty"`
	Exclude   []string `json:"exclude,omitempty"`
}

type listeningAICandidate struct {
	Prompt      string       `json:"prompt_text"`
	Position    string       `json:"question_position"`
	Script      []AITextTurn `json:"script"`
	Options     []string     `json:"options"`
	Correct     *int         `json:"correct_index"`
	Explanation string       `json:"explanation"`
}

type listeningAIOutput struct {
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Items       []listeningAICandidate `json:"items"`
	Valid       []ItemInput            `json:"-"`
}

type listeningAIResult struct {
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Items       []ItemInput `json:"items"`
}

// AITextTurn keeps provider-authored text separate from voice and media settings.
type AITextTurn struct {
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
	PauseMs int    `json:"pause_ms"`
}

func AITextTurnSchema() ai.Schema {
	return ai.Object(map[string]ai.Schema{"speaker": ai.String(), "text": ai.String(), "pause_ms": ai.Integer()})
}

func AssignAIScript(script []AITextTurn, voices []string) ([]ScriptTurn, bool) {
	if len(script) == 0 || len(voices) == 0 {
		return nil, false
	}
	speakers := make(map[string]string, len(voices))
	turns := make([]ScriptTurn, 0, len(script))
	for _, turn := range script {
		speaker, text := strings.TrimSpace(turn.Speaker), strings.TrimSpace(turn.Text)
		key := ai.Key(speaker)
		if key == "" || text == "" || turn.PauseMs < 0 || turn.PauseMs > MaxPauseMs {
			return nil, false
		}
		voice, exists := speakers[key]
		if !exists {
			if len(speakers) == len(voices) {
				return nil, false
			}
			voice = voices[len(speakers)]
			speakers[key] = voice
		}
		turns = append(turns, ScriptTurn{Speaker: speaker, Text: text, Voice: voice, PauseMs: turn.PauseMs, Furigana: []Furigana{}})
	}
	return turns, true
}

// @Summary Buat draf naskah dan latihan Choukai
// @Tags Admin Choukai
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body listeningAIRequest true "Parameter generasi Choukai"
// @Success 200 {object} ai.Response{data=listeningAIResult}
// @Failure 400,429,502,503 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Router /admin/listening/ai/generate [post]
func (h *Handler) generateListening() fiber.Handler {
	return ai.Handler(h.generator, "listening", func(ctx context.Context, user uuid.UUID, r listeningAIRequest) (listeningAIResult, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return listeningAIResult{}, ai.Meta{}, err
		}
		prompt := AgentPrompt()
		out, meta, err := ai.Generate(ctx, h.generator, user, "listening", "generate", r, prompt, r.Count, r.validateOutput)
		return listeningAIResult{Title: out.Title, Description: out.Description, Items: out.Valid}, meta, err
	})
}

func (r *listeningAIRequest) validate() error {
	r.Topic = strings.TrimSpace(r.Topic)
	if !ai.ValidLevel(r.Level) || !r.ItemType.Valid() || r.Topic == "" || utf8.RuneCountInString(r.Topic) > 160 ||
		r.Count < 1 || r.Count > 8 || r.TurnCount < 1 || r.TurnCount > 16 ||
		len(r.Voices) < 1 || len(r.Voices) > 4 || !ai.Distinct(r.Voices) ||
		slices.ContainsFunc(r.Voices, func(voice string) bool { return !IsValidVoice(voice) }) ||
		utf8.RuneCountInString(r.Source) > 8000 || len(r.Exclude) > 100 {
		return errors.New("isi level, tipe, situasi, 1–8 soal, 1–16 giliran, dan 1–4 suara Azure berbeda")
	}
	return nil
}

// AgentPrompt describes the raw Choukai candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	return ai.Prompt{
		Name: "choukai_v1", MaxOutputTokens: 11000,
		Instructions: "Buat judul, deskripsi, dan count soal sesuai item_type. Kadai: tindakan apa yang harus dilakukan; point: detail penting; gaiyou: ide utama; hatsuwa: ungkapan sesuai situasi lisan yang dijelaskan dalam prompt tanpa gambar; sokuji: respons cepat yang tepat; tougou: simpulkan beberapa informasi. Setiap soal punya naskah Jepang dengan turn_count giliran, maksimal sebanyak daftar voices pembicara, nama pembicara harus konsisten. Gunakan jeda 0–5000 ms. Pertanyaan ditampilkan before/after/both. Buat 4 opsi unik (3 untuk sokuji) dengan correct_index berbasis nol serta pembahasan bahasa Indonesia. Gunakan source jika diberikan dan hindari pertanyaan di exclude.",
		Schema: ai.Object(map[string]ai.Schema{
			"title": ai.String(), "description": ai.String(),
			"items": ai.Array(ai.Object(map[string]ai.Schema{
				"prompt_text": ai.String(), "question_position": ai.String(), "script": ai.Array(AITextTurnSchema()),
				"options": ai.Array(ai.String()), "correct_index": ai.Integer(), "explanation": ai.String(),
			})),
		}),
	}
}

func (r listeningAIRequest) validateOutput(out *listeningAIOutput) (int, int) {
	produced := len(out.Items)
	seen := ai.Exclusions(r.Exclude)
	optionCount := 4
	if r.ItemType == ItemTypeSokuji {
		optionCount = 3
	}
	for _, q := range out.Items {
		key := ai.Key(q.Prompt)
		if key == "" || seen[key] || len(q.Script) != r.TurnCount || len(q.Options) != optionCount ||
			!ai.Distinct(q.Options) || q.Correct == nil || *q.Correct < 0 || *q.Correct >= optionCount ||
			strings.TrimSpace(q.Explanation) == "" {
			continue
		}
		script, ok := AssignAIScript(q.Script, r.Voices)
		if !ok {
			continue
		}
		qIn := ItemInput{ItemType: r.ItemType, PromptText: q.Prompt, QuestionPosition: q.Position, Script: script,
			CorrectIndex: int16(*q.Correct), ExplanationHTML: ai.ParagraphHTML(q.Explanation)}
		for _, option := range q.Options {
			opt := OptionInput{Label: option}
			if r.ItemType == ItemTypeSokuji {
				opt = OptionInput{ScriptText: option, Voice: r.Voices[0]}
			}
			qIn.Options = append(qIn.Options, opt)
		}
		set := SetInput{Title: out.Title, Description: out.Description, Level: r.Level, ItemType: r.ItemType, OrderIndex: 1, Items: []ItemInput{qIn}}
		if set.Validate(false) != nil {
			continue
		}
		out.Title, out.Description = set.Title, set.Description
		seen[key] = true
		qIn = set.Items[0]
		qIn.OrderIndex = len(out.Valid) + 1
		out.Valid = append(out.Valid, qIn)
		if len(out.Valid) == r.Count {
			break
		}
	}
	return produced, len(out.Valid)
}
