package kotoba

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"nihon-no-hikari-api/pkg/ai"
	"nihon-no-hikari-api/pkg/jatokenizer"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type kotobaAIRequest struct {
	Mode    string           `json:"mode"`
	Topic   string           `json:"topic,omitempty"`
	Source  string           `json:"source,omitempty"`
	Level   string           `json:"level"`
	Count   int              `json:"count"`
	Types   []VocabularyType `json:"types,omitempty"`
	Words   []string         `json:"words,omitempty"`
	Exclude []string         `json:"exclude,omitempty"`
}

type kotobaAIOutput struct {
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Vocabulary  []WordFields `json:"vocabulary"`
}

func (r kotobaAIRequest) validate() error {
	switch r.Mode {
	case "generate_topic", "generate_vocabulary":
		if strings.TrimSpace(r.Topic) == "" || utf8.RuneCountInString(r.Topic) > 160 {
			return errors.New("isi topik kosakata (maksimal 160 karakter)")
		}
	case "from_list":
		if r.Count != len(r.Words) || !ai.Distinct(r.Words) {
			return errors.New("jumlah kata tidak cocok, atau ada kata kosong/duplikat")
		}
		for _, word := range r.Words {
			if utf8.RuneCountInString(word) > 80 {
				return errors.New("kata sumber maksimal 80 karakter")
			}
		}
	default:
		return errors.New("mode generasi Kotoba tidak valid")
	}
	if !validLevel(r.Level) || r.Count < 1 || r.Count > 50 ||
		len(r.Types) > len(VocabularyTypes) || len(r.Exclude) > 200 || utf8.RuneCountInString(r.Source) > 8000 {
		return errors.New("level, jumlah kosakata, atau filter tidak valid")
	}
	for _, kind := range r.Types {
		if !kind.Valid() {
			return errors.New("jenis kosakata tidak valid")
		}
	}
	return nil
}

// generateVocabulary godoc
// @Summary Buat kandidat topik atau kosakata Kotoba
// @Tags Admin Kotoba
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body kotobaAIRequest true "Parameter generasi kosakata"
// @Success 200 {object} ai.Response{data=kotobaAIOutput}
// @Failure 400 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Failure 429,502,503 {object} ai.ErrorResponse
// @Router /admin/kotoba/ai/generate [post]
func (h *Handler) generateVocabulary() fiber.Handler {
	return ai.Handler(h.generator, "kotoba", func(ctx context.Context, user uuid.UUID, r kotobaAIRequest) (kotobaAIOutput, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return kotobaAIOutput{}, ai.Meta{}, err
		}
		prompt := AgentPrompt()
		return ai.Generate(ctx, h.generator, user, "kotoba", r.Mode, r, prompt, r.Count, r.validateVocabulary)
	})
}

// AgentPrompt describes the raw Kotoba candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	wordType := ai.String()
	wordType["enum"] = VocabularyTypes
	return ai.Prompt{
		Name: "kotoba_v1", MaxOutputTokens: 16000,
		Instructions: "Buat count entri kosakata. Gunakan source sebagai referensi jika diberikan. kanji adalah ejaan Jepang: bila tidak punya kanji tulis ejaan kana aslinya. hiragana adalah bacaan hiragana, romaji mengikuti bacaan. Pisahkan segmen furigana, gabungan text harus sama persis dengan kanji; gunakan reading kosong untuk kana. Buat contoh kalimat alami memakai kata atau konjugasinya dan terjemahkan. Jika mode from_list, pertahankan persis ejaan dari words dan jangan tambah kata lain. Patuhi daftar jenis bila diberikan. Jangan ulangi entri di exclude (ejaan dan bacaan dipisah baris baru). Isi title dan description (maksimal 200 karakter) hanya dalam mode generate_topic, jika tidak isi keduanya dengan string kosong.",
		Schema: ai.Object(map[string]ai.Schema{
			"title": ai.String(), "description": ai.String(), "vocabulary": ai.Array(ai.Object(map[string]ai.Schema{
				"kanji": ai.String(), "hiragana": ai.String(), "romaji": ai.String(), "translation": ai.String(), "type": wordType,
				"furigana": ai.Array(ai.Object(map[string]ai.Schema{"text": ai.String(), "reading": ai.String()})),
				"example":  ai.Object(map[string]ai.Schema{"japanese": ai.String(), "indonesian": ai.String()}),
			})),
		}),
	}
}

func (r kotobaAIRequest) validateVocabulary(out *kotobaAIOutput) (int, int) {
	produced := len(out.Vocabulary)
	out.Title, out.Description = strings.TrimSpace(out.Title), strings.TrimSpace(out.Description)
	if r.Mode != "generate_topic" {
		out.Title, out.Description = "", ""
	} else if out.Title == "" || out.Description == "" || utf8.RuneCountInString(out.Title) > 160 ||
		utf8.RuneCountInString(out.Description) > 200 {
		return produced, 0
	}
	seen := make(map[string]bool)
	for _, key := range r.Exclude {
		seen[ai.Key(key)] = true
	}
	allowed := make(map[string]bool)
	for _, word := range r.Words {
		allowed[ai.Key(word)] = true
	}
	valid := out.Vocabulary[:0]
	for _, word := range out.Vocabulary {
		fields := FieldErrors{}
		word.validate("", fields)
		surface := ai.Key(word.Kanji)
		key := ai.Key(word.Kanji + "\n" + word.Hiragana)
		if len(fields) > 0 || seen[key] || !validGeneratedReadings(word) ||
			(len(r.Types) > 0 && !slices.Contains(r.Types, word.Type)) ||
			(r.Mode == "from_list" && !allowed[surface]) {
			continue
		}
		seen[key] = true
		delete(allowed, surface)
		valid = append(valid, word)
		if len(valid) == r.Count {
			break
		}
	}
	out.Vocabulary = valid
	return produced, len(valid)
}

func validGeneratedReadings(word WordFields) bool {
	readingKey := func(value string) string {
		value = jatokenizer.KatakanaToHiragana(ai.Key(value))
		return strings.ReplaceAll(strings.ReplaceAll(value, " ", ""), "・", "")
	}
	reading := readingKey(word.Hiragana)
	if reading == "" || strings.ContainsFunc(reading, func(r rune) bool {
		return r != 'ー' && !unicode.Is(unicode.Hiragana, r)
	}) {
		return false
	}
	var furigana strings.Builder
	for _, part := range word.Furigana {
		if part.Reading != "" {
			furigana.WriteString(part.Reading)
		} else {
			furigana.WriteString(part.Text)
		}
	}
	romaji := ai.Key(word.Romaji)
	return readingKey(furigana.String()) == reading && !strings.ContainsFunc(romaji, func(r rune) bool {
		return !unicode.Is(unicode.Latin, r) && r != ' ' && r != '-' && r != '\'' && r != '’'
	})
}
