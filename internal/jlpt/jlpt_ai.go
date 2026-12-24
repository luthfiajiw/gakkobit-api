package jlpt

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/ai"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type questionAIRequest struct {
	Level           string        `json:"level"`
	Section         Section       `json:"section"`
	Mondai          MondaiType    `json:"mondai_type"`
	Usage           QuestionUsage `json:"usage"`
	Topic           string        `json:"topic"`
	Difficulty      string        `json:"difficulty"`
	Count           int           `json:"count"`
	Source          string        `json:"source,omitempty"`
	StimulusGroupID *uuid.UUID    `json:"stimulus_group_id,omitempty"`
	Exclude         []string      `json:"exclude,omitempty"`
}

type questionAICandidate struct {
	Prompt      string                 `json:"prompt"`
	Stimulus    string                 `json:"stimulus"`
	Slots       NarabekaeSlots         `json:"slots"`
	Options     []string               `json:"options"`
	Correct     *int                   `json:"correct_index"`
	Explanation string                 `json:"explanation"`
	Script      []listening.AITextTurn `json:"script"`
	Difficulty  string                 `json:"difficulty"`
	Rationale   string                 `json:"difficulty_rationale"`
}

type questionAIDraft struct {
	Question   QuestionInput `json:"question"`
	Difficulty string        `json:"difficulty"`
	Rationale  string        `json:"difficulty_rationale"`
}

type questionAIOutput struct {
	Candidates []questionAICandidate `json:"questions"`
	Valid      []questionAIDraft     `json:"-"`
}

type questionAIResult struct {
	Questions []questionAIDraft `json:"questions"`
}

// @Summary Buat kandidat soal bank Mock atau Placement JLPT
// @Tags Admin JLPT
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param input body questionAIRequest true "Parameter generasi soal JLPT"
// @Param background query int false "Isi 1 untuk menambahkan pekerjaan ke antrean"
// @Success 200 {object} ai.Response{data=questionAIResult}
// @Success 202 {object} ai.Response{data=ai.Job}
// @Failure 400,429,502,503 {object} ai.ErrorResponse
// @Failure 401,403 {object} object{success=bool,error=string}
// @Router /admin/jlpt/questions/ai/generate [post]
func (h *Handler) generateQuestions() fiber.Handler {
	return ai.Handler(h.generator, "jlpt", func(ctx context.Context, user uuid.UUID, r questionAIRequest) (questionAIResult, ai.Meta, error) {
		if err := r.validate(); err != nil {
			return questionAIResult{}, ai.Meta{}, err
		}
		stimulus, err := h.aiStimulus(ctx, r)
		if err != nil {
			return questionAIResult{}, ai.Meta{}, err
		}
		spec, _ := MondaiSpecFor(r.Mondai)
		input := struct {
			questionAIRequest
			Format       MondaiSpec `json:"format"`
			SharedSource string     `json:"shared_source"`
		}{r, spec, stimulus}
		// The model needs the text but does not need internal identifiers.
		input.StimulusGroupID = nil
		prompt := AgentPrompt()
		out, meta, err := ai.Generate(ctx, h.generator, user, "jlpt", string(r.Usage), input, prompt, r.Count, r.validateOutput)
		return questionAIResult{Questions: out.Valid}, meta, err
	})
}

func (r *questionAIRequest) validate() error {
	r.Topic = strings.TrimSpace(r.Topic)
	isValidMondai := IsMondaiValidForLevelAndSection(r.Mondai, r.Level, r.Section)
	if r.Level == "KANA" {
		isValidMondai = r.Usage == UsagePlacement && r.Section == SectionMojiGoi &&
			(r.Mondai == MondaiKanjiYomi || r.Mondai == MondaiHyouki || r.Mondai == MondaiBunmyakuKitei)
	}
	if !isValidMondai || !r.Usage.Valid() || !ai.ValidDifficulty(r.Difficulty) || r.Count < 1 || r.Count > 5 ||
		utf8.RuneCountInString(r.Topic) > 160 || utf8.RuneCountInString(r.Source) > 8000 ||
		len(r.Exclude) > 100 || (r.Topic == "" && strings.TrimSpace(r.Source) == "" && r.StimulusGroupID == nil) {
		return errors.New("isi klasifikasi JLPT yang valid, materi atau topik, dan jumlah kandidat 1–5")
	}
	return nil
}

// AgentPrompt describes the raw JLPT candidate accepted from a model.
func AgentPrompt() ai.Prompt {
	return ai.Prompt{
		Name: "jlpt_question_v1", MaxOutputTokens: 9500,
		Instructions: `Buat count soal orisinal sesuai format, level, dan difficulty. Jangan salin ujian resmi. Untuk KANA, gunakan hiragana/katakana, bukan kanji. Berikan tepat format.option_count opsi unik, correct_index berbasis nol, pembahasan Indonesia, perkiraan kesulitan easy/medium/hard dan alasannya berdasarkan bahasa serta pengecoh. Hindari prompt di exclude.
Jika shared_source terisi, gunakan sebagai stimulus tanpa menulis ulang stimulus atau script. Jika tidak, isi stimulus (teks polos) untuk Dokkai dan bunshou_bunpou. Untuk Dokkai terpadu beri teks A/B; untuk pencarian informasi beri jadwal atau pengumuman yang lengkap. Untuk moji_goi dan bunpou, gunakan stimulus bila diperlukan untuk membedakan soal. Untuk Choukai, isi script Jepang lengkap (maksimal 16 giliran, dua pembicara), jeda dalam ms 0–5000, dan jangan bocorkan isi audio dalam stimulus. Hatsuwa dapat memakai deskripsi situasi lisan tanpa gambar. Sokuji: opsi adalah respons lisan.
Narabekae: berikan prefix, suffix, dan star_slot 0–3. Keempat opsi adalah empat potongan berbeda yang semuanya membentuk satu urutan alami; correct_index menunjuk potongan yang jatuh pada posisi ★. Untuk jenis lain slots boleh kosong dengan star_slot 0. Gunakan source sebagai referensi jika diberikan.`,
		Schema: ai.Object(map[string]ai.Schema{
			"questions": ai.Array(ai.Object(map[string]ai.Schema{
				"prompt": ai.String(), "stimulus": ai.String(), "options": ai.Array(ai.String()),
				"correct_index": ai.Integer(), "explanation": ai.String(), "difficulty": ai.String(), "difficulty_rationale": ai.String(),
				"slots":  ai.Object(map[string]ai.Schema{"prefix": ai.String(), "suffix": ai.String(), "star_slot": ai.Integer()}),
				"script": ai.Array(listening.AITextTurnSchema()),
			})),
		}),
	}
}

func (h *Handler) aiStimulus(ctx context.Context, r questionAIRequest) (string, error) {
	if r.StimulusGroupID == nil {
		return "", nil
	}
	group, err := h.service.GetStimulusGroup(ctx, *r.StimulusGroupID)
	if err != nil {
		return "", errors.New("grup stimulus tidak tersedia untuk level dan bagian ini")
	}
	return r.stimulusText(group)
}

func (r questionAIRequest) stimulusText(group AdminStimulusGroup) (string, error) {
	if group.Level != r.Level || group.Section != r.Section {
		return "", errors.New("grup stimulus tidak tersedia untuk level dan bagian ini")
	}
	if r.Section == SectionChoukai {
		var script []string
		for _, turn := range group.AudioScript {
			script = append(script, turn.Speaker+": "+turn.Text)
		}
		group.ContentHTML = strings.Join(script, "\n")
	}
	if strings.TrimSpace(group.ContentHTML) == "" || utf8.RuneCountInString(group.ContentHTML) > 12000 {
		return "", errors.New("grup stimulus memerlukan teks atau transkrip yang dapat dipakai AI (maksimal 12.000 karakter)")
	}
	return group.ContentHTML, nil
}

func (r questionAIRequest) validateOutput(out *questionAIOutput) (int, int) {
	seen := ai.Exclusions(r.Exclude)
	expected := ExpectedOptionCount(r.Mondai)
	for _, candidate := range out.Candidates {
		explanation := ai.ParagraphHTML(candidate.Explanation)
		rationale := strings.TrimSpace(candidate.Rationale)
		if explanation == "" || rationale == "" || !ai.ValidDifficulty(candidate.Difficulty) ||
			candidate.Difficulty == "" || candidate.Difficulty == "mixed" ||
			(r.Difficulty != "" && r.Difficulty != "mixed" && r.Difficulty != candidate.Difficulty) ||
			len(candidate.Options) != expected || !ai.Distinct(candidate.Options) ||
			candidate.Correct == nil || *candidate.Correct < 0 || *candidate.Correct >= expected {
			continue
		}
		active := false
		q := QuestionInput{
			Level: r.Level, Section: r.Section, MondaiType: r.Mondai, Usage: r.Usage,
			StimulusGroupID: r.StimulusGroupID, PromptText: candidate.Prompt, CorrectIndex: int16(*candidate.Correct),
			ExplanationHTML: explanation, IsActive: &active,
		}
		if r.StimulusGroupID == nil {
			q.PromptHTML = ai.ParagraphHTML(candidate.Stimulus)
			if (r.Section == SectionDokkai || r.Mondai == MondaiBunshouBunpou) && q.PromptHTML == "" {
				continue
			}
			if r.Section == SectionChoukai {
				script, ok := listening.AssignAIScript(candidate.Script, []string{listening.DefaultVoiceName, "ja-JP-KeitaNeural"})
				if !ok || len(script) > 16 {
					continue
				}
				q.AudioScript = script
				q.PromptHTML = ""
			}
		}
		if r.Mondai == MondaiNarabekae {
			q.NarabekaeSlots = &candidate.Slots
		}
		for _, option := range candidate.Options {
			value := QuestionOptionInput{Label: strings.TrimSpace(option)}
			if r.Mondai == MondaiSokujiOutou {
				value = QuestionOptionInput{ScriptText: strings.TrimSpace(option), Voice: listening.DefaultVoiceName}
			}
			q.Options = append(q.Options, value)
		}
		q, _, issues := ValidateQuestionInput(q)
		keyParts := []string{q.PromptText, q.PromptHTML}
		for _, turn := range q.AudioScript {
			keyParts = append(keyParts, turn.Text)
		}
		for _, option := range q.Options {
			keyParts = append(keyParts, option.Label+option.ScriptText)
		}
		key := ai.Key(strings.Join(keyParts, "\n"))
		if len(issues) != 0 || seen[key] {
			continue
		}
		seen[key] = true
		out.Valid = append(out.Valid, questionAIDraft{Question: q, Difficulty: candidate.Difficulty, Rationale: rationale})
		if len(out.Valid) == r.Count {
			break
		}
	}
	return len(out.Candidates), len(out.Valid)
}

type packageSuggestionInput struct {
	Sessions []PackageSessionUpdateInput `json:"sessions"`
	PerType  int                         `json:"per_mondai"`
}

type packageShortage struct {
	Session TimedSessionCode `json:"session_code"`
	Section Section          `json:"section"`
	Mondai  MondaiType       `json:"mondai_type"`
	Missing int              `json:"missing"`
}

type packageSuggestion struct {
	Sessions  []AdminPackageSession `json:"sessions"`
	Shortages []packageShortage     `json:"shortages"`
}

// @Summary Pratinjau susunan soal yang belum dipakai untuk paket mock
// @Tags Admin JLPT
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "UUID paket"
// @Param input body packageSuggestionInput true "Target per mondai dan susunan sesi draf"
// @Success 200 {object} object{success=bool,data=packageSuggestion}
// @Failure 400,401,403,404,500 {object} ErrorResponse
// @Router /admin/jlpt/packages/{id}/suggest-questions [post]
func (h *Handler) adminSuggestQuestions(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return respondError(c, FieldErrors{"id": "ID paket tidak valid."})
	}
	var in packageSuggestionInput
	if len(c.Body()) > 96*1024 || ai.Decode(c.Body(), &in) != nil || in.PerType < 1 || in.PerType > 5 {
		return respondError(c, FieldErrors{"per_mondai": "Gunakan 1–5 soal per tipe mondai."})
	}
	out, err := h.service.SuggestPackage(c.Context(), id, in)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(Envelope[packageSuggestion]{Success: true, Data: out})
}

func (s *service) SuggestPackage(ctx context.Context, id uuid.UUID, in packageSuggestionInput) (packageSuggestion, error) {
	out := packageSuggestion{Sessions: []AdminPackageSession{}, Shortages: []packageShortage{}}
	pkg, err := s.GetAdminPackage(ctx, id)
	if err != nil {
		return out, err
	}
	if pkg.IsPublished {
		return out, FieldErrors{"id": "Tarik paket ke draf untuk menyusun ulang soal."}
	}
	bp, ok := BlueprintForLevel(pkg.Level)
	if !ok || len(in.Sessions) != len(bp.TimedSessions) {
		return out, FieldErrors{"sessions": "Sesi paket harus sesuai blueprint."}
	}
	selected := make(map[uuid.UUID]bool)
	var ids []uuid.UUID
	for _, session := range in.Sessions {
		for _, item := range session.Questions {
			if item.QuestionID == uuid.Nil || selected[item.QuestionID] {
				return out, FieldErrors{"sessions": "ID soal terpilih tidak valid atau duplikat."}
			}
			selected[item.QuestionID] = true
			ids = append(ids, item.QuestionID)
		}
	}
	questionByID, err := s.repo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return out, err
	}
	current := make(map[TimedSessionCode]map[MondaiType]int)
	for _, session := range in.Sessions {
		if current[session.SessionCode] != nil {
			return out, FieldErrors{"sessions": "Sesi paket harus sesuai blueprint."}
		}
		counts := make(map[MondaiType]int)
		current[session.SessionCode] = counts
		for _, item := range session.Questions {
			q, exists := questionByID[item.QuestionID]
			if !exists {
				return out, ErrNotFound
			}
			if q.LevelCode != pkg.Level || q.Usage != UsageMock ||
				!SectionMatchesTimedSession(pkg.Level, q.Section, session.SessionCode) ||
				(q.AssignedPackageID != nil && *q.AssignedPackageID != pkg.ID) {
				return out, FieldErrors{"sessions": "Soal terpilih tidak sesuai dengan sesi paket."}
			}
			if q.IsActive {
				counts[q.MondaiType]++
			}
		}
	}
	for _, session := range pkg.Sessions {
		counts, ok := current[session.SessionCode]
		if !ok {
			return out, FieldErrors{"sessions": "Sesi paket harus sesuai blueprint."}
		}
		session.Questions = []AdminPackageSessionQuestion{}
		for _, mondai := range OfficialMondaiSpecs {
			if !SectionMatchesTimedSession(pkg.Level, mondai.Section, session.SessionCode) ||
				!IsMondaiValidForLevelAndSection(mondai.Type, pkg.Level, mondai.Section) {
				continue
			}
			missing := in.PerType - counts[mondai.Type]
			if missing <= 0 {
				continue
			}
			for page := 1; missing > 0; page++ {
				questions, _, err := s.ListQuestions(ctx, QuestionFilter{
					Level: pkg.Level, Section: string(mondai.Section), MondaiType: string(mondai.Type),
					UnassignedMock: true, Pagination: utils.PaginationParams{Page: page, Limit: 50, Paginated: true},
				})
				if err != nil {
					return out, err
				}
				for _, q := range questions {
					if selected[q.ID] || (q.Section == SectionChoukai && !q.HasAudio && q.StimulusGroupID == nil) {
						continue
					}
					if q.Section == SectionChoukai && !q.HasAudio {
						group, err := s.GetStimulusGroup(ctx, *q.StimulusGroupID)
						if err != nil {
							return out, err
						}
						q.HasAudio = group.AudioMediaID != nil || len(group.AudioScript) > 0
						if !q.HasAudio {
							continue
						}
					}
					session.Questions = append(session.Questions, AdminPackageSessionQuestion{
						QuestionID: q.ID, OrderIndex: len(session.Questions), PointsWeight: q.PointsWeight,
						Section: q.Section, MondaiType: q.MondaiType, PromptText: q.PromptText,
						HasAudio: q.HasAudio,
					})
					selected[q.ID] = true
					missing--
					if missing == 0 {
						break
					}
				}
				if len(questions) < 50 {
					break
				}
			}
			if missing > 0 {
				out.Shortages = append(out.Shortages, packageShortage{session.SessionCode, mondai.Section, mondai.Type, missing})
			}
		}
		out.Sessions = append(out.Sessions, session)
	}
	return out, nil
}
