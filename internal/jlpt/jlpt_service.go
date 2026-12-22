package jlpt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	// Reference
	GetBlueprints() BlueprintCatalog
	ListVoices() []listening.VoiceInfo

	// Admin Media
	UploadMedia(ctx context.Context, userID uuid.UUID, kind, filename, contentType string, source io.Reader) (Media, error)

	// Admin Stimulus Groups
	ListStimulusGroups(ctx context.Context, f StimulusGroupFilter) ([]AdminStimulusGroup, utils.PaginationMeta, error)
	GetStimulusGroup(ctx context.Context, id uuid.UUID) (AdminStimulusGroup, error)
	CreateStimulusGroup(ctx context.Context, in StimulusGroupInput) (AdminStimulusGroup, error)
	UpdateStimulusGroup(ctx context.Context, id uuid.UUID, in StimulusGroupInput) (AdminStimulusGroup, error)
	DeleteStimulusGroup(ctx context.Context, id uuid.UUID) error
	RenderStimulusGroupAudio(ctx context.Context, userID, id uuid.UUID) (RenderAudioResult, error)

	// Admin Questions
	ListQuestions(ctx context.Context, f QuestionFilter) ([]AdminQuestionSummary, utils.PaginationMeta, error)
	GetQuestion(ctx context.Context, id uuid.UUID) (AdminQuestionDetail, error)
	CreateQuestion(ctx context.Context, in QuestionInput) (AdminQuestionDetail, error)
	UpdateQuestion(ctx context.Context, id uuid.UUID, in QuestionInput) (AdminQuestionDetail, error)
	DeleteQuestion(ctx context.Context, id uuid.UUID) error
	RenderQuestionAudio(ctx context.Context, userID, id uuid.UUID) (RenderAudioResult, error)

	// Admin Packages
	ListAdminPackages(ctx context.Context, f PackageFilter) ([]AdminPackageSummary, utils.PaginationMeta, error)
	GetAdminPackage(ctx context.Context, id uuid.UUID) (AdminPackageDetail, error)
	SuggestPackage(ctx context.Context, id uuid.UUID, in packageSuggestionInput) (packageSuggestion, error)
	CreatePackage(ctx context.Context, in CreatePackageInput) (AdminPackageDetail, error)
	UpdatePackage(ctx context.Context, id uuid.UUID, in UpdatePackageInput) (AdminPackageDetail, error)
	PublishPackage(ctx context.Context, id uuid.UUID, isPublished bool) (AdminPackageDetail, error)
	DeletePackage(ctx context.Context, id uuid.UUID) error

	// Student Catalog & Exam Runner
	ListStudentPackages(ctx context.Context, userID uuid.UUID, f PackageFilter) ([]StudentPackageSummary, utils.PaginationMeta, error)
	GetStudentPackageDetail(ctx context.Context, userID, packageID uuid.UUID) (StudentPackageDetail, error)
	StartOrResumeAttempt(ctx context.Context, userID, packageID uuid.UUID) (AttemptState, bool, error)
	StartSession(ctx context.Context, userID, attemptID, sessionAttemptID uuid.UUID) (ActiveSessionData, error)
	SaveSessionAnswers(ctx context.Context, userID, attemptID, sessionAttemptID uuid.UUID, req SaveAnswersRequest) (SaveAnswersResponseData, error)
	SubmitSession(ctx context.Context, userID, attemptID, sessionAttemptID uuid.UUID, req SaveAnswersRequest) (SessionSubmitResult, error)
	GetAttemptDetail(ctx context.Context, userID, attemptID uuid.UUID) (AttemptDetailData, error)
	SetMistakesService(ms MistakesService)
}

type service struct {
	tx          db.WithTx
	repo        Repository
	activity    activity.Recorder
	levelAccess LevelAccessChecker
	mistakes    MistakesService
	tts         listening.TTSRenderer
	storage     listening.MediaStorage
	audioBucket string
	imageBucket string
	clock       func() time.Time
}

func (s *service) SetMistakesService(ms MistakesService) {
	s.mistakes = ms
}

func NewService(
	tx db.WithTx,
	repo Repository,
	activityRecorder activity.Recorder,
	levelAccess LevelAccessChecker,
	tts listening.TTSRenderer,
	storage listening.MediaStorage,
	audioBucket string,
	imageBucket string,
) Service {
	if levelAccess == nil {
		levelAccess = AllowAllLevelAccess{}
	}
	if audioBucket == "" {
		audioBucket = "choukai-audio"
	}
	if imageBucket == "" {
		imageBucket = "choukai-images"
	}
	return &service{
		tx:          tx,
		repo:        repo,
		activity:    activityRecorder,
		levelAccess: levelAccess,
		tts:         tts,
		storage:     storage,
		audioBucket: audioBucket,
		imageBucket: imageBucket,
		clock:       time.Now,
	}
}

func (s *service) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *service) execTx(ctx context.Context, fn func(repo Repository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx))
		})
	}
	return fn(s.repo)
}

func (s *service) mediaURL(refs map[uuid.UUID]MediaRef, id *uuid.UUID) string {
	if id == nil || s.storage == nil {
		return ""
	}
	ref, ok := refs[*id]
	if !ok {
		return ""
	}
	return s.storage.PublicURL(ref.Bucket, ref.ObjectPath)
}

func (s *service) GetBlueprints() BlueprintCatalog {
	return GetBlueprintCatalog()
}

func (s *service) ListVoices() []listening.VoiceInfo {
	out := make([]listening.VoiceInfo, len(listening.SupportedVoices))
	copy(out, listening.SupportedVoices)
	return out
}

// --- Media Upload & TTS Rendering ---

func (s *service) UploadMedia(ctx context.Context, userID uuid.UUID, kind, filename, contentType string, source io.Reader) (Media, error) {
	if s.storage == nil || !s.storage.Enabled() {
		return Media{}, ErrServiceUnavailable
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		ext := strings.ToLower(filepath.Ext(filename))
		if ext == ".mp3" || strings.HasPrefix(strings.ToLower(contentType), "audio/") {
			kind = "audio"
		} else {
			kind = "image"
		}
	}

	var (
		data     []byte
		mimeType string
		ext      string
		bucket   string
		err      error
	)
	switch kind {
	case "audio":
		data, mimeType, ext, err = ValidateAudioMP3(filename, contentType, source)
		bucket = s.audioBucket
	case "image":
		data, mimeType, ext, err = ValidateImageMedia(filename, contentType, source)
		bucket = s.imageBucket
	default:
		return Media{}, FieldErrors{"kind": "kind media harus 'image' atau 'audio'."}
	}
	if err != nil {
		return Media{}, err
	}

	mediaID := uuid.New()
	objectPath := fmt.Sprintf("jlpt/%s/%s%s", kind, mediaID.String(), ext)
	if err := s.storage.Upload(ctx, bucket, objectPath, mimeType, bytes.NewReader(data)); err != nil {
		return Media{}, ErrUpstreamFailure
	}
	ref, err := s.repo.InsertMedia(ctx, MediaRef{
		ID:         mediaID,
		Kind:       kind,
		Bucket:     bucket,
		ObjectPath: objectPath,
		MIMEType:   mimeType,
		SizeBytes:  int64(len(data)),
	}, userID)
	if err != nil {
		return Media{}, err
	}
	return Media{
		ID:        ref.ID,
		Kind:      ref.Kind,
		URL:       s.storage.PublicURL(ref.Bucket, ref.ObjectPath),
		MIMEType:  ref.MIMEType,
		SizeBytes: ref.SizeBytes,
	}, nil
}

func (s *service) renderOrReuseTTS(ctx context.Context, repo Repository, userID uuid.UUID, hash, ssml string) (MediaRef, bool, error) {
	objectPath := fmt.Sprintf("jlpt/tts/%s.mp3", hash)
	if existing, ok, err := repo.FindMediaByBucketPath(ctx, s.audioBucket, objectPath); err != nil {
		return MediaRef{}, false, err
	} else if ok {
		return existing, true, nil
	}
	if s.tts == nil || !s.tts.Enabled() || s.storage == nil || !s.storage.Enabled() {
		return MediaRef{}, false, ErrServiceUnavailable
	}
	audio, err := s.tts.RenderSSML(ctx, ssml)
	if err != nil {
		if errors.Is(err, listening.ErrServiceUnavailable) {
			return MediaRef{}, false, ErrServiceUnavailable
		}
		return MediaRef{}, false, ErrUpstreamFailure
	}
	if err := s.storage.Upload(ctx, s.audioBucket, objectPath, "audio/mpeg", bytes.NewReader(audio)); err != nil {
		return MediaRef{}, false, ErrUpstreamFailure
	}
	ref, err := repo.InsertMedia(ctx, MediaRef{
		ID:         uuid.New(),
		Kind:       "audio",
		Bucket:     s.audioBucket,
		ObjectPath: objectPath,
		MIMEType:   "audio/mpeg",
		SizeBytes:  int64(len(audio)),
	}, userID)
	if err != nil {
		return MediaRef{}, false, err
	}
	return ref, false, nil
}

// --- Admin Stimulus Groups ---

func (s *service) hydrateStimulusGroup(ctx context.Context, g StoredStimulusGroup) (AdminStimulusGroup, error) {
	ids := make([]uuid.UUID, 0, 2)
	if g.ImageMediaID != nil {
		ids = append(ids, *g.ImageMediaID)
	}
	if g.AudioMediaID != nil {
		ids = append(ids, *g.AudioMediaID)
	}
	refs, err := s.repo.GetMediaByIDs(ctx, ids)
	if err != nil {
		return AdminStimulusGroup{}, err
	}
	return AdminStimulusGroup{
		ID:              g.ID,
		Level:           g.LevelCode,
		Section:         g.Section,
		Title:           g.Title,
		ContentHTML:     g.ContentHTML,
		ImageMediaID:    g.ImageMediaID,
		ImageURL:        s.mediaURL(refs, g.ImageMediaID),
		AudioMediaID:    g.AudioMediaID,
		AudioURL:        s.mediaURL(refs, g.AudioMediaID),
		AudioScript:     g.AudioScript,
		AudioScriptHash: g.AudioScriptHash,
		CreatedAt:       g.CreatedAt,
		UpdatedAt:       g.UpdatedAt,
		levelID:         g.LevelID,
	}, nil
}

func (s *service) ListStimulusGroups(ctx context.Context, f StimulusGroupFilter) ([]AdminStimulusGroup, utils.PaginationMeta, error) {
	rows, meta, err := s.repo.ListStimulusGroups(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	ids := make([]uuid.UUID, 0)
	for _, g := range rows {
		if g.ImageMediaID != nil {
			ids = append(ids, *g.ImageMediaID)
		}
		if g.AudioMediaID != nil {
			ids = append(ids, *g.AudioMediaID)
		}
	}
	refs, err := s.repo.GetMediaByIDs(ctx, ids)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	out := make([]AdminStimulusGroup, len(rows))
	for i, g := range rows {
		out[i] = AdminStimulusGroup{
			ID:              g.ID,
			Level:           g.LevelCode,
			Section:         g.Section,
			Title:           g.Title,
			ContentHTML:     g.ContentHTML,
			ImageMediaID:    g.ImageMediaID,
			ImageURL:        s.mediaURL(refs, g.ImageMediaID),
			AudioMediaID:    g.AudioMediaID,
			AudioURL:        s.mediaURL(refs, g.AudioMediaID),
			AudioScript:     g.AudioScript,
			AudioScriptHash: g.AudioScriptHash,
			CreatedAt:       g.CreatedAt,
			UpdatedAt:       g.UpdatedAt,
		}
	}
	return out, meta, nil
}

func (s *service) GetStimulusGroup(ctx context.Context, id uuid.UUID) (AdminStimulusGroup, error) {
	g, err := s.repo.GetStimulusGroup(ctx, id)
	if err != nil {
		return AdminStimulusGroup{}, err
	}
	return s.hydrateStimulusGroup(ctx, g)
}

func (s *service) CreateStimulusGroup(ctx context.Context, in StimulusGroupInput) (AdminStimulusGroup, error) {
	clean, ferrs := ValidateStimulusGroupInput(in)
	if ferrs != nil {
		return AdminStimulusGroup{}, ferrs
	}
	levelID, err := s.repo.GetLevelIDByCode(ctx, clean.Level)
	if err != nil {
		return AdminStimulusGroup{}, FieldErrors{"level": "Level JLPT tidak ditemukan di database."}
	}
	hash := ""
	if len(clean.AudioScript) > 0 {
		hash = listening.ComputeScriptHash(clean.AudioScript)
	}
	created, err := s.repo.CreateStimulusGroup(ctx, StoredStimulusGroup{
		LevelID:         levelID,
		LevelCode:       clean.Level,
		Section:         clean.Section,
		Title:           clean.Title,
		ContentHTML:     clean.ContentHTML,
		ImageMediaID:    clean.ImageMediaID,
		AudioMediaID:    clean.AudioMediaID,
		AudioScript:     clean.AudioScript,
		AudioScriptHash: hash,
	})
	if err != nil {
		return AdminStimulusGroup{}, err
	}
	return s.hydrateStimulusGroup(ctx, created)
}

func (s *service) UpdateStimulusGroup(ctx context.Context, id uuid.UUID, in StimulusGroupInput) (AdminStimulusGroup, error) {
	clean, ferrs := ValidateStimulusGroupInput(in)
	if ferrs != nil {
		return AdminStimulusGroup{}, ferrs
	}
	levelID, err := s.repo.GetLevelIDByCode(ctx, clean.Level)
	if err != nil {
		return AdminStimulusGroup{}, FieldErrors{"level": "Level JLPT tidak ditemukan di database."}
	}
	hash := ""
	if len(clean.AudioScript) > 0 {
		hash = listening.ComputeScriptHash(clean.AudioScript)
	}
	updated, err := s.repo.UpdateStimulusGroup(ctx, StoredStimulusGroup{
		ID:              id,
		LevelID:         levelID,
		LevelCode:       clean.Level,
		Section:         clean.Section,
		Title:           clean.Title,
		ContentHTML:     clean.ContentHTML,
		ImageMediaID:    clean.ImageMediaID,
		AudioMediaID:    clean.AudioMediaID,
		AudioScript:     clean.AudioScript,
		AudioScriptHash: hash,
	})
	if err != nil {
		return AdminStimulusGroup{}, err
	}
	return s.hydrateStimulusGroup(ctx, updated)
}

func (s *service) DeleteStimulusGroup(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeleteStimulusGroup(ctx, id)
}

func (s *service) RenderStimulusGroupAudio(ctx context.Context, userID, id uuid.UUID) (RenderAudioResult, error) {
	g, err := s.repo.GetStimulusGroup(ctx, id)
	if err != nil {
		return RenderAudioResult{}, err
	}
	if len(g.AudioScript) == 0 {
		return RenderAudioResult{}, FieldErrors{"audio_script": "Naskah audio stimulus masih kosong."}
	}
	ssml, err := listening.BuildSSML(g.AudioScript)
	if err != nil {
		return RenderAudioResult{}, FieldErrors{"audio_script": err.Error()}
	}
	hash := listening.ComputeScriptHash(g.AudioScript)
	ref, cached, err := s.renderOrReuseTTS(ctx, s.repo, userID, hash, ssml)
	if err != nil {
		return RenderAudioResult{}, err
	}
	if err := s.repo.UpdateStimulusGroupAudio(ctx, id, &ref.ID, hash); err != nil {
		return RenderAudioResult{}, err
	}
	res := RenderAudioResult{AudioURL: s.storage.PublicURL(ref.Bucket, ref.ObjectPath)}
	if cached {
		res.CachedCount = 1
	} else {
		res.RenderedCount = 1
	}
	return res, nil
}

// --- Admin Questions ---

func (s *service) hydrateQuestion(ctx context.Context, q StoredQuestion) (AdminQuestionDetail, error) {
	ids := make([]uuid.UUID, 0, 2+len(q.Options)*2)
	if q.AudioMediaID != nil {
		ids = append(ids, *q.AudioMediaID)
	}
	if q.ImageMediaID != nil {
		ids = append(ids, *q.ImageMediaID)
	}
	for _, o := range q.Options {
		if o.ImageMediaID != nil {
			ids = append(ids, *o.ImageMediaID)
		}
		if o.AudioMediaID != nil {
			ids = append(ids, *o.AudioMediaID)
		}
	}
	refs, err := s.repo.GetMediaByIDs(ctx, ids)
	if err != nil {
		return AdminQuestionDetail{}, err
	}
	opts := make([]AdminOption, len(q.Options))
	for i, o := range q.Options {
		opts[i] = AdminOption{
			StoredOption: o,
			ImageURL:     s.mediaURL(refs, o.ImageMediaID),
			AudioURL:     s.mediaURL(refs, o.AudioMediaID),
		}
	}
	return AdminQuestionDetail{
		ID:                   q.ID,
		Level:                q.LevelCode,
		Section:              q.Section,
		MondaiType:           q.MondaiType,
		Usage:                q.Usage,
		StimulusGroupID:      q.StimulusGroupID,
		PromptText:           q.PromptText,
		PromptHTML:           q.PromptHTML,
		NarabekaeSlots:       q.NarabekaeSlots,
		Options:              opts,
		CorrectIndex:         q.CorrectIndex,
		ExplanationHTML:      q.ExplanationHTML,
		PointsWeight:         q.PointsWeight,
		AudioMediaID:         q.AudioMediaID,
		AudioURL:             s.mediaURL(refs, q.AudioMediaID),
		AudioScript:          q.AudioScript,
		AudioScriptHash:      q.AudioScriptHash,
		AudioPauseSec:        q.AudioPauseSec,
		ImageMediaID:         q.ImageMediaID,
		ImageURL:             s.mediaURL(refs, q.ImageMediaID),
		GrammarPointID:       q.GrammarPointID,
		KanjiID:              q.KanjiID,
		KotobaID:             q.KotobaID,
		IsActive:             q.IsActive,
		Version:              q.Version,
		AssignedPackageID:    q.AssignedPackageID,
		AssignedPackageTitle: q.AssignedPackageTitle,
		CreatedAt:            q.CreatedAt,
		UpdatedAt:            q.UpdatedAt,
		levelID:              q.LevelID,
		storedOptions:        q.Options,
	}, nil
}

func (s *service) ListQuestions(ctx context.Context, f QuestionFilter) ([]AdminQuestionSummary, utils.PaginationMeta, error) {
	rows, meta, err := s.repo.ListQuestions(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	out := make([]AdminQuestionSummary, len(rows))
	for i, q := range rows {
		out[i] = AdminQuestionSummary{
			ID:                   q.ID,
			Level:                q.LevelCode,
			Section:              q.Section,
			MondaiType:           q.MondaiType,
			Usage:                q.Usage,
			StimulusGroupID:      q.StimulusGroupID,
			PromptText:           q.PromptText,
			PointsWeight:         q.PointsWeight,
			HasAudio:             q.AudioMediaID != nil || len(q.AudioScript) > 0,
			IsActive:             q.IsActive,
			Version:              q.Version,
			AssignedPackageID:    q.AssignedPackageID,
			AssignedPackageTitle: q.AssignedPackageTitle,
			CreatedAt:            q.CreatedAt,
			UpdatedAt:            q.UpdatedAt,
		}
	}
	return out, meta, nil
}

func (s *service) GetQuestion(ctx context.Context, id uuid.UUID) (AdminQuestionDetail, error) {
	q, err := s.repo.GetQuestion(ctx, id)
	if err != nil {
		return AdminQuestionDetail{}, err
	}
	return s.hydrateQuestion(ctx, q)
}

func (s *service) CreateQuestion(ctx context.Context, in QuestionInput) (AdminQuestionDetail, error) {
	clean, storedOpts, ferrs := ValidateQuestionInput(in)
	if ferrs != nil {
		return AdminQuestionDetail{}, ferrs
	}
	var levelID uuid.UUID
	if clean.Level != "KANA" {
		var err error
		levelID, err = s.repo.GetLevelIDByCode(ctx, clean.Level)
		if err != nil {
			return AdminQuestionDetail{}, FieldErrors{"level": "Level JLPT tidak ditemukan di database."}
		}
	}
	pauseSec := DefaultAudioPause
	if clean.AudioPauseSec != nil {
		pauseSec = *clean.AudioPauseSec
	}
	isActive := true
	if clean.IsActive != nil {
		isActive = *clean.IsActive
	}
	hash := ""
	if len(clean.AudioScript) > 0 {
		hash = listening.ComputeScriptHash(clean.AudioScript)
	}
	for i := range storedOpts {
		if storedOpts[i].ScriptText != "" {
			storedOpts[i].ScriptHash = listening.ComputeOptionScriptHash(storedOpts[i].Voice, storedOpts[i].ScriptText)
		}
	}

	created, err := s.repo.CreateQuestion(ctx, StoredQuestion{
		LevelID:         levelID,
		LevelCode:       clean.Level,
		Section:         clean.Section,
		MondaiType:      clean.MondaiType,
		Usage:           clean.Usage,
		StimulusGroupID: clean.StimulusGroupID,
		PromptText:      clean.PromptText,
		PromptHTML:      clean.PromptHTML,
		NarabekaeSlots:  clean.NarabekaeSlots,
		Options:         storedOpts,
		CorrectIndex:    clean.CorrectIndex,
		ExplanationHTML: clean.ExplanationHTML,
		PointsWeight:    clean.PointsWeight,
		AudioMediaID:    clean.AudioMediaID,
		AudioScript:     clean.AudioScript,
		AudioScriptHash: hash,
		AudioPauseSec:   pauseSec,
		ImageMediaID:    clean.ImageMediaID,
		GrammarPointID:  clean.GrammarPointID,
		KanjiID:         clean.KanjiID,
		KotobaID:        clean.KotobaID,
		IsActive:        isActive,
	})
	if err != nil {
		return AdminQuestionDetail{}, err
	}
	return s.hydrateQuestion(ctx, created)
}

func (s *service) UpdateQuestion(ctx context.Context, id uuid.UUID, in QuestionInput) (AdminQuestionDetail, error) {
	existing, err := s.repo.GetQuestion(ctx, id)
	if err != nil {
		return AdminQuestionDetail{}, err
	}
	clean, storedOpts, ferrs := ValidateQuestionInput(in)
	if ferrs != nil {
		return AdminQuestionDetail{}, ferrs
	}
	if existing.AssignedPackageID != nil {
		if clean.Usage != UsageMock || clean.Level != existing.LevelCode || clean.Section != existing.Section {
			return AdminQuestionDetail{}, ErrConflict
		}
	}
	var levelID uuid.UUID
	if clean.Level != "KANA" {
		var err error
		levelID, err = s.repo.GetLevelIDByCode(ctx, clean.Level)
		if err != nil {
			return AdminQuestionDetail{}, FieldErrors{"level": "Level JLPT tidak ditemukan di database."}
		}
	}
	pauseSec := existing.AudioPauseSec
	if clean.AudioPauseSec != nil {
		pauseSec = *clean.AudioPauseSec
	}
	isActive := existing.IsActive
	if clean.IsActive != nil {
		isActive = *clean.IsActive
	}
	hash := ""
	if len(clean.AudioScript) > 0 {
		hash = listening.ComputeScriptHash(clean.AudioScript)
	}
	for i := range storedOpts {
		if storedOpts[i].ScriptText != "" {
			storedOpts[i].ScriptHash = listening.ComputeOptionScriptHash(storedOpts[i].Voice, storedOpts[i].ScriptText)
		}
	}

	updated, err := s.repo.UpdateQuestion(ctx, StoredQuestion{
		ID:              id,
		LevelID:         levelID,
		LevelCode:       clean.Level,
		Section:         clean.Section,
		MondaiType:      clean.MondaiType,
		Usage:           clean.Usage,
		StimulusGroupID: clean.StimulusGroupID,
		PromptText:      clean.PromptText,
		PromptHTML:      clean.PromptHTML,
		NarabekaeSlots:  clean.NarabekaeSlots,
		Options:         storedOpts,
		CorrectIndex:    clean.CorrectIndex,
		ExplanationHTML: clean.ExplanationHTML,
		PointsWeight:    clean.PointsWeight,
		AudioMediaID:    clean.AudioMediaID,
		AudioScript:     clean.AudioScript,
		AudioScriptHash: hash,
		AudioPauseSec:   pauseSec,
		ImageMediaID:    clean.ImageMediaID,
		GrammarPointID:  clean.GrammarPointID,
		KanjiID:         clean.KanjiID,
		KotobaID:        clean.KotobaID,
		IsActive:        isActive,
	}, clean.Version)
	if err != nil {
		return AdminQuestionDetail{}, err
	}
	updated.AssignedPackageID = existing.AssignedPackageID
	updated.AssignedPackageTitle = existing.AssignedPackageTitle
	return s.hydrateQuestion(ctx, updated)
}

func (s *service) DeleteQuestion(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeleteQuestion(ctx, id)
}

func (s *service) RenderQuestionAudio(ctx context.Context, userID, id uuid.UUID) (RenderAudioResult, error) {
	q, err := s.repo.GetQuestion(ctx, id)
	if err != nil {
		return RenderAudioResult{}, err
	}
	res := RenderAudioResult{}
	audioMediaID := q.AudioMediaID
	scriptHash := q.AudioScriptHash

	if len(q.AudioScript) > 0 {
		ssml, err := listening.BuildSSML(q.AudioScript)
		if err != nil {
			return RenderAudioResult{}, FieldErrors{"audio_script": err.Error()}
		}
		hash := listening.ComputeScriptHash(q.AudioScript)
		ref, cached, err := s.renderOrReuseTTS(ctx, s.repo, userID, hash, ssml)
		if err != nil {
			return RenderAudioResult{}, err
		}
		audioMediaID = &ref.ID
		scriptHash = hash
		res.AudioURL = s.storage.PublicURL(ref.Bucket, ref.ObjectPath)
		if cached {
			res.CachedCount++
		} else {
			res.RenderedCount++
		}
	}

	opts := make([]StoredOption, len(q.Options))
	copy(opts, q.Options)
	for i := range opts {
		if strings.TrimSpace(opts[i].ScriptText) == "" {
			continue
		}
		voice := opts[i].Voice
		if voice == "" {
			voice = listening.DefaultVoiceName
		}
		ssml, err := listening.BuildSSML([]listening.ScriptTurn{{Voice: voice, Text: opts[i].ScriptText}})
		if err != nil {
			return RenderAudioResult{}, FieldErrors{fmt.Sprintf("options.%d.script_text", i): err.Error()}
		}
		optHash := listening.ComputeOptionScriptHash(voice, opts[i].ScriptText)
		ref, cached, err := s.renderOrReuseTTS(ctx, s.repo, userID, optHash, ssml)
		if err != nil {
			return RenderAudioResult{}, err
		}
		opts[i].AudioMediaID = &ref.ID
		opts[i].ScriptHash = optHash
		if cached {
			res.CachedCount++
		} else {
			res.RenderedCount++
		}
	}

	if res.RenderedCount == 0 && res.CachedCount == 0 {
		return RenderAudioResult{}, FieldErrors{"audio_script": "Tidak ada naskah audio untuk di-render."}
	}
	if err := s.repo.UpdateQuestionAudio(ctx, id, audioMediaID, scriptHash, opts); err != nil {
		return RenderAudioResult{}, err
	}
	return res, nil
}

// --- Admin Packages ---

func (s *service) ListAdminPackages(ctx context.Context, f PackageFilter) ([]AdminPackageSummary, utils.PaginationMeta, error) {
	return s.repo.ListAdminPackages(ctx, f)
}

func (s *service) buildAdminPackageDetail(ctx context.Context, repo Repository, pkg StoredPackage) (AdminPackageDetail, error) {
	sessions, err := repo.GetPackageSessions(ctx, pkg.ID)
	if err != nil {
		return AdminPackageDetail{}, err
	}
	pqs, err := repo.GetPackageQuestions(ctx, pkg.ID)
	if err != nil {
		return AdminPackageDetail{}, err
	}
	bySession := make(map[uuid.UUID][]AdminPackageSessionQuestion, len(sessions))
	for _, pq := range pqs {
		bySession[pq.PackageSessionID] = append(bySession[pq.PackageSessionID], AdminPackageSessionQuestion{
			QuestionID:   pq.QuestionID,
			OrderIndex:   pq.OrderIndex,
			PointsWeight: pq.PointsWeight,
			Section:      pq.Question.Section,
			MondaiType:   pq.Question.MondaiType,
			PromptText:   pq.Question.PromptText,
			HasAudio:     pq.Question.AudioMediaID != nil || len(pq.Question.AudioScript) > 0,
		})
	}
	totalDur := 0
	adminSessions := make([]AdminPackageSession, len(sessions))
	for i, ps := range sessions {
		totalDur += ps.DurationMinutes
		qs := bySession[ps.ID]
		if qs == nil {
			qs = []AdminPackageSessionQuestion{}
		}
		adminSessions[i] = AdminPackageSession{
			ID:              ps.ID,
			SessionCode:     ps.SessionCode,
			Title:           ps.Title,
			OrderIndex:      ps.OrderIndex,
			DurationMinutes: ps.DurationMinutes,
			Questions:       qs,
		}
	}
	return AdminPackageDetail{
		AdminPackageSummary: AdminPackageSummary{
			ID:                   pkg.ID,
			Code:                 pkg.Code,
			Title:                pkg.Title,
			Description:          pkg.Description,
			Level:                pkg.LevelCode,
			OrderIndex:           pkg.OrderIndex,
			IsFreeTeaser:         pkg.IsFreeTeaser,
			IsPublished:          pkg.IsPublished,
			TotalQuestions:       len(pqs),
			TotalDurationMinutes: totalDur,
			Version:              pkg.Version,
			CreatedAt:            pkg.CreatedAt,
			UpdatedAt:            pkg.UpdatedAt,
		},
		Sessions: adminSessions,
		levelID:  pkg.LevelID,
	}, nil
}

func (s *service) GetAdminPackage(ctx context.Context, id uuid.UUID) (AdminPackageDetail, error) {
	pkg, err := s.repo.GetPackage(ctx, id)
	if err != nil {
		return AdminPackageDetail{}, err
	}
	return s.buildAdminPackageDetail(ctx, s.repo, pkg)
}

func (s *service) CreatePackage(ctx context.Context, in CreatePackageInput) (AdminPackageDetail, error) {
	errs := FieldErrors{}
	lvl := NormalizeLevelCode(in.Level)
	bp, ok := BlueprintForLevel(lvl)
	if !ok {
		errs["level"] = "Level JLPT harus N5, N4, N3, N2, atau N1."
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		errs["code"] = "Kode paket wajib diisi (mis. n5-mock-1)."
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		errs["title"] = "Judul paket wajib diisi."
	}
	if in.OrderIndex < 0 {
		errs["order_index"] = "order_index tidak boleh negatif."
	}
	if len(errs) > 0 {
		return AdminPackageDetail{}, errs
	}

	levelID, err := s.repo.GetLevelIDByCode(ctx, lvl)
	if err != nil {
		return AdminPackageDetail{}, FieldErrors{"level": "Level JLPT tidak ditemukan di database."}
	}

	isFree := in.IsFreeTeaser || in.OrderIndex == 0
	sessions := make([]StoredPackageSession, len(bp.TimedSessions))
	for i, ts := range bp.TimedSessions {
		sessions[i] = StoredPackageSession{
			ID:              uuid.New(),
			SessionCode:     ts.SessionCode,
			Title:           ts.Title,
			OrderIndex:      ts.OrderIndex,
			DurationMinutes: ts.DurationMinutes,
		}
	}

	var detail AdminPackageDetail
	err = s.execTx(ctx, func(repo Repository) error {
		created, err := repo.CreatePackage(ctx, StoredPackage{
			LevelID:      levelID,
			LevelCode:    lvl,
			Code:         code,
			Title:        title,
			Description:  strings.TrimSpace(in.Description),
			OrderIndex:   in.OrderIndex,
			IsFreeTeaser: isFree,
			IsPublished:  false,
		}, sessions)
		if err != nil {
			return err
		}
		detail, err = s.buildAdminPackageDetail(ctx, repo, created)
		return err
	})
	return detail, err
}

func (s *service) UpdatePackage(ctx context.Context, id uuid.UUID, in UpdatePackageInput) (AdminPackageDetail, error) {
	errs := FieldErrors{}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		errs["title"] = "Judul paket wajib diisi."
	}
	if in.OrderIndex < 0 {
		errs["order_index"] = "order_index tidak boleh negatif."
	}
	if len(errs) > 0 {
		return AdminPackageDetail{}, errs
	}

	var detail AdminPackageDetail
	err := s.execTx(ctx, func(repo Repository) error {
		pkg, err := repo.GetPackage(ctx, id)
		if err != nil {
			return err
		}
		sessions, err := repo.GetPackageSessions(ctx, id)
		if err != nil {
			return err
		}
		sessionByCode := make(map[TimedSessionCode]StoredPackageSession, len(sessions))
		for _, ps := range sessions {
			sessionByCode[ps.SessionCode] = ps
		}

		// Collect all question IDs to validate exclusivity, usage=mock, level match, and session match
		qIDs := make([]uuid.UUID, 0)
		seenQ := make(map[uuid.UUID]struct{})
		for _, su := range in.Sessions {
			if _, ok := sessionByCode[su.SessionCode]; !ok {
				return FieldErrors{"sessions": fmt.Sprintf("Sesi %s tidak valid untuk level %s.", su.SessionCode, pkg.LevelCode)}
			}
			for _, qi := range su.Questions {
				if qi.QuestionID == uuid.Nil {
					return FieldErrors{"sessions": "question_id tidak valid."}
				}
				if _, dup := seenQ[qi.QuestionID]; dup {
					return FieldErrors{"sessions": "Satu soal tidak boleh muncul dua kali dalam paket."}
				}
				seenQ[qi.QuestionID] = struct{}{}
				qIDs = append(qIDs, qi.QuestionID)
			}
		}

		qMap, err := repo.GetQuestionsByIDs(ctx, qIDs)
		if err != nil {
			return err
		}

		assignments := make([]StoredPackageQuestion, 0, len(qIDs))
		for _, su := range in.Sessions {
			ps := sessionByCode[su.SessionCode]
			for idx, qi := range su.Questions {
				q, ok := qMap[qi.QuestionID]
				if !ok {
					return FieldErrors{"sessions": fmt.Sprintf("Soal %s tidak ditemukan.", qi.QuestionID)}
				}
				if q.Usage != UsageMock {
					return FieldErrors{"sessions": "Soal placement tidak boleh dimasukkan ke dalam paket simulasi mock."}
				}
				if q.LevelCode != pkg.LevelCode {
					return FieldErrors{"sessions": fmt.Sprintf("Level soal (%s) tidak sesuai dengan level paket (%s).", q.LevelCode, pkg.LevelCode)}
				}
				if !SectionMatchesTimedSession(pkg.LevelCode, q.Section, ps.SessionCode) {
					return FieldErrors{"sessions": fmt.Sprintf("Section soal (%s) tidak cocok dengan sesi %s untuk level %s.", q.Section, ps.SessionCode, pkg.LevelCode)}
				}
				if q.AssignedPackageID != nil && *q.AssignedPackageID != pkg.ID {
					return ErrConflict
				}
				weight := qi.PointsWeight
				if weight <= 0 {
					weight = q.PointsWeight
				}
				if weight <= 0 {
					weight = 1.0
				}
				orderIdx := qi.OrderIndex
				if orderIdx < 0 {
					orderIdx = idx
				}
				assignments = append(assignments, StoredPackageQuestion{
					PackageID:        pkg.ID,
					PackageSessionID: ps.ID,
					QuestionID:       qi.QuestionID,
					OrderIndex:       idx,
					PointsWeight:     weight,
				})
				_ = orderIdx
			}
		}

		updated, err := repo.UpdatePackage(ctx, StoredPackage{
			ID:           pkg.ID,
			LevelID:      pkg.LevelID,
			LevelCode:    pkg.LevelCode,
			Code:         pkg.Code,
			Title:        title,
			Description:  strings.TrimSpace(in.Description),
			OrderIndex:   in.OrderIndex,
			IsFreeTeaser: in.IsFreeTeaser || in.OrderIndex == 0,
			IsPublished:  pkg.IsPublished,
		}, in.Version)
		if err != nil {
			return err
		}
		if in.Sessions != nil {
			if err := repo.ReplacePackageQuestions(ctx, pkg.ID, assignments); err != nil {
				return err
			}
		}
		detail, err = s.buildAdminPackageDetail(ctx, repo, updated)
		return err
	})
	return detail, err
}

func (s *service) PublishPackage(ctx context.Context, id uuid.UUID, isPublished bool) (AdminPackageDetail, error) {
	var detail AdminPackageDetail
	err := s.execTx(ctx, func(repo Repository) error {
		pkg, err := repo.GetPackage(ctx, id)
		if err != nil {
			return err
		}
		if isPublished {
			sessions, err := repo.GetPackageSessions(ctx, id)
			if err != nil {
				return err
			}
			pqs, err := repo.GetPackageQuestions(ctx, id)
			if err != nil {
				return err
			}
			countBySession := make(map[uuid.UUID]int, len(sessions))
			sgIDs := make([]uuid.UUID, 0)
			for _, pq := range pqs {
				countBySession[pq.PackageSessionID]++
				if pq.Question.Section == SectionChoukai && pq.Question.StimulusGroupID != nil {
					sgIDs = append(sgIDs, *pq.Question.StimulusGroupID)
				}
			}
			for _, ps := range sessions {
				if countBySession[ps.ID] == 0 {
					return FieldErrors{"sessions": fmt.Sprintf("Sesi %s harus memiliki minimal 1 soal sebelum dipublikasikan.", ps.Title)}
				}
			}
			sgMap, err := repo.GetStimulusGroupsByIDs(ctx, sgIDs)
			if err != nil {
				return err
			}
			for _, pq := range pqs {
				if pq.Question.Section != SectionChoukai {
					continue
				}
				hasAudioOrScript := pq.Question.AudioMediaID != nil || len(pq.Question.AudioScript) > 0
				if !hasAudioOrScript && pq.Question.StimulusGroupID != nil {
					if sg, ok := sgMap[*pq.Question.StimulusGroupID]; ok {
						hasAudioOrScript = sg.AudioMediaID != nil || len(sg.AudioScript) > 0
					}
				}
				if !hasAudioOrScript {
					return FieldErrors{"sessions": "Semua soal Choukai harus memiliki audio MP3 atau naskah TTS sebelum paket dipublikasikan."}
				}
			}
		}
		updated, err := repo.SetPackagePublished(ctx, pkg.ID, isPublished)
		if err != nil {
			return err
		}
		detail, err = s.buildAdminPackageDetail(ctx, repo, updated)
		return err
	})
	return detail, err
}

func (s *service) DeletePackage(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeletePackage(ctx, id)
}

// --- Student Catalog & Access Gating ---

func (s *service) canAccessPackage(ctx context.Context, userID uuid.UUID, isFreeTeaser bool, orderIndex int, levelID uuid.UUID) (bool, error) {
	if isFreeTeaser || orderIndex == 0 {
		return true, nil
	}
	return s.levelAccess.CanAccessLevel(ctx, userID, levelID)
}

func (s *service) ListStudentPackages(ctx context.Context, userID uuid.UUID, f PackageFilter) ([]StudentPackageSummary, utils.PaginationMeta, error) {
	items, meta, err := s.repo.ListPublishedPackages(ctx, userID, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	accessCache := make(map[uuid.UUID]bool)
	for i := range items {
		if items[i].IsFree {
			items[i].HasAccess = true
			continue
		}
		allowed, seen := accessCache[items[i].levelID]
		if !seen {
			allowed, err = s.levelAccess.CanAccessLevel(ctx, userID, items[i].levelID)
			if err != nil {
				return nil, utils.PaginationMeta{}, err
			}
			accessCache[items[i].levelID] = allowed
		}
		items[i].HasAccess = allowed
	}
	return items, meta, nil
}

func (s *service) GetStudentPackageDetail(ctx context.Context, userID, packageID uuid.UUID) (StudentPackageDetail, error) {
	pkg, err := s.repo.GetPackage(ctx, packageID)
	if err != nil {
		return StudentPackageDetail{}, err
	}
	if !pkg.IsPublished {
		return StudentPackageDetail{}, ErrNotFound
	}
	hasAccess, err := s.canAccessPackage(ctx, userID, pkg.IsFreeTeaser, pkg.OrderIndex, pkg.LevelID)
	if err != nil {
		return StudentPackageDetail{}, err
	}
	sessions, err := s.repo.GetPackageSessions(ctx, packageID)
	if err != nil {
		return StudentPackageDetail{}, err
	}
	pqs, err := s.repo.GetPackageQuestions(ctx, packageID)
	if err != nil {
		return StudentPackageDetail{}, err
	}
	countBySession := make(map[uuid.UUID]int, len(sessions))
	for _, pq := range pqs {
		countBySession[pq.PackageSessionID]++
	}
	totalDur := 0
	sInfos := make([]StudentPackageSessionInfo, len(sessions))
	for i, ps := range sessions {
		totalDur += ps.DurationMinutes
		sInfos[i] = StudentPackageSessionInfo{
			ID:              ps.ID,
			SessionCode:     ps.SessionCode,
			Title:           ps.Title,
			OrderIndex:      ps.OrderIndex,
			DurationMinutes: ps.DurationMinutes,
			QuestionCount:   countBySession[ps.ID],
		}
	}

	attempts, err := s.repo.ListUserPackageAttempts(ctx, userID, packageID)
	if err != nil {
		return StudentPackageDetail{}, err
	}
	var bestScore *int
	var bestPassed *bool
	var inProgID *uuid.UUID
	var inProgResume *time.Time
	completedCount := 0
	now := s.now()
	for _, a := range attempts {
		if a.Status == AttemptStatusSubmitted || a.Status == AttemptStatusExpired {
			completedCount++
			if bestScore == nil || a.EstimatedTotalScore > *bestScore {
				sc := a.EstimatedTotalScore
				bestScore = &sc
			}
			if bestPassed == nil || (!*bestPassed && a.EstimatedPassed) {
				p := a.EstimatedPassed
				bestPassed = &p
			}
		} else if a.Status == AttemptStatusInProgress && now.Before(a.ResumeUntil) && inProgID == nil {
			id := a.AttemptID
			ru := a.ResumeUntil
			inProgID = &id
			inProgResume = &ru
		}
	}

	bp, _ := BlueprintForLevel(pkg.LevelCode)
	return StudentPackageDetail{
		StudentPackageSummary: StudentPackageSummary{
			ID:                    pkg.ID,
			Code:                  pkg.Code,
			Title:                 pkg.Title,
			Description:           pkg.Description,
			Level:                 pkg.LevelCode,
			OrderIndex:            pkg.OrderIndex,
			IsFree:                pkg.IsFreeTeaser || pkg.OrderIndex == 0,
			HasAccess:             hasAccess,
			TotalQuestions:        len(pqs),
			TotalDurationMinutes:  totalDur,
			Sessions:              sInfos,
			AttemptsCount:         completedCount,
			BestEstimatedScore:    bestScore,
			BestEstimatedPassed:   bestPassed,
			InProgressAttemptID:   inProgID,
			InProgressResumeUntil: inProgResume,
		},
		Blueprint: bp,
		Attempts:  attempts,
	}, nil
}

// --- Strict Exam Runner ---

func (s *service) buildAttemptState(att StoredAttempt, sessions []StoredSessionAttempt, now time.Time) AttemptState {
	outSessions := make([]SessionAttemptState, len(sessions))
	for i, sa := range sessions {
		outSessions[i] = SessionAttemptState{
			SessionAttemptID: sa.ID,
			PackageSessionID: sa.PackageSessionID,
			SessionCode:      sa.SessionCode,
			Title:            sa.Title,
			OrderIndex:       sa.OrderIndex,
			DurationMinutes:  sa.DurationMinutes,
			QuestionCount:    sa.QuestionCount,
			AnsweredCount:    sa.AnsweredCount,
			Status:           sa.Status,
			StartedAt:        sa.StartedAt,
			ExpiresAt:        sa.ExpiresAt,
			SubmittedAt:      sa.SubmittedAt,
		}
	}
	return AttemptState{
		AttemptID:      att.ID,
		PackageID:      att.PackageID,
		PackageTitle:   att.PackageTitle,
		Level:          att.LevelCode,
		AttemptNumber:  att.AttemptNumber,
		IsFirstAttempt: att.IsFirstAttempt,
		Status:         att.Status,
		ServerNow:      now,
		StartedAt:      att.StartedAt,
		ResumeUntil:    att.ResumeUntil,
		SubmittedAt:    att.SubmittedAt,
		Sessions:       outSessions,
	}
}

func (s *service) finalizeAttemptLocked(
	ctx context.Context,
	repo Repository,
	att *StoredAttempt,
	finalStatus AttemptStatus,
	submittedAt time.Time,
) (AttemptResultSummary, activity.RecordResult, error) {
	pqs, err := repo.GetPackageQuestions(ctx, att.PackageID)
	if err != nil {
		return AttemptResultSummary{}, activity.RecordResult{}, err
	}
	answers, err := repo.GetAttemptAnswers(ctx, att.ID)
	if err != nil {
		return AttemptResultSummary{}, activity.RecordResult{}, err
	}

	scoreItems := make([]ScoreableItem, 0, len(pqs))
	for _, pq := range pqs {
		item := ScoreableItem{
			Section:        pq.Question.Section,
			PointsPossible: pq.PointsWeight,
		}
		if ans, ok := answers[pq.QuestionID]; ok && ans.IsCorrect {
			item.IsCorrect = true
			item.PointsEarned = pq.PointsWeight
		}
		scoreItems = append(scoreItems, item)
	}

	res := ComputeEstimatedScore(att.LevelCode, scoreItems, att.AttemptNumber, att.IsFirstAttempt, submittedAt)
	if err := repo.FinalizeAttempt(
		ctx,
		att.ID,
		finalStatus,
		submittedAt,
		res.TotalQuestions,
		res.CorrectCount,
		res.EstimatedTotalScore,
		res.EstimatedPassed,
		res.SectionScores,
	); err != nil {
		return AttemptResultSummary{}, activity.RecordResult{}, err
	}
	att.Status = finalStatus
	att.SubmittedAt = &submittedAt
	att.TotalQuestions = res.TotalQuestions
	att.CorrectCount = res.CorrectCount
	att.EstimatedTotalScore = res.EstimatedTotalScore
	att.EstimatedPassed = res.EstimatedPassed
	att.SectionScores = res.SectionScores

	// Record graded mock answers into Mistake Bank & Weakness Analysis telemetry
	if s.mistakes != nil {
		for _, pq := range pqs {
			ans, answered := answers[pq.QuestionID]
			isCorrect := answered && ans.IsCorrect
			_ = s.mistakes.RecordJLPTQuestionAnswer(ctx, att.UserID, pq.Question, ContextMock, isCorrect)
		}
	}

	var xpRes activity.RecordResult
	if s.activity != nil {
		pkgID := att.PackageID
		xpRes, _ = s.activity.Record(ctx, activity.RecordInput{
			UserID:          att.UserID,
			Kind:            activity.KindJLPTMockAttempt,
			RefID:           &pkgID,
			XP:              XPJLPTMockAttempt,
			IdempotencyKey:  fmt.Sprintf("jlpt_mock_attempt:%s", pkgID.String()),
			DedupByLocalDay: true,
			OccurredAt:      submittedAt,
		})
	}
	return res, xpRes, nil
}

// reconcileAttempt enforces server-side expiration of timed sessions and the 24h resume window.
func (s *service) reconcileAttempt(
	ctx context.Context,
	repo Repository,
	att *StoredAttempt,
	sessions []StoredSessionAttempt,
	now time.Time,
) ([]StoredSessionAttempt, *AttemptResultSummary, activity.RecordResult, error) {
	if att.Status != AttemptStatusInProgress {
		return sessions, nil, activity.RecordResult{}, nil
	}

	// 1. Check 24-hour attempt resume window
	if now.After(att.ResumeUntil) {
		for i := range sessions {
			if sessions[i].Status == SessionStatusNotStarted || sessions[i].Status == SessionStatusInProgress {
				t := att.ResumeUntil
				if err := repo.CloseSessionAttempt(ctx, sessions[i].ID, SessionStatusExpired, t); err != nil {
					return sessions, nil, activity.RecordResult{}, err
				}
				sessions[i].Status = SessionStatusExpired
				sessions[i].SubmittedAt = &t
			}
		}
		res, xpRes, err := s.finalizeAttemptLocked(ctx, repo, att, AttemptStatusExpired, att.ResumeUntil)
		if err != nil {
			return sessions, nil, activity.RecordResult{}, err
		}
		return sessions, &res, xpRes, nil
	}

	// 2. Check active timed session expiry
	changed := false
	for i := range sessions {
		if sessions[i].Status == SessionStatusInProgress && sessions[i].ExpiresAt != nil && now.After(*sessions[i].ExpiresAt) {
			t := *sessions[i].ExpiresAt
			if err := repo.CloseSessionAttempt(ctx, sessions[i].ID, SessionStatusExpired, t); err != nil {
				return sessions, nil, activity.RecordResult{}, err
			}
			sessions[i].Status = SessionStatusExpired
			sessions[i].SubmittedAt = &t
			changed = true
		}
	}

	if changed {
		allClosed := true
		for _, sa := range sessions {
			if sa.Status != SessionStatusSubmitted && sa.Status != SessionStatusExpired {
				allClosed = false
				break
			}
		}
		if allClosed {
			res, xpRes, err := s.finalizeAttemptLocked(ctx, repo, att, AttemptStatusSubmitted, now)
			if err != nil {
				return sessions, nil, activity.RecordResult{}, err
			}
			return sessions, &res, xpRes, nil
		}
	}
	return sessions, nil, activity.RecordResult{}, nil
}

func (s *service) StartOrResumeAttempt(ctx context.Context, userID, packageID uuid.UUID) (AttemptState, bool, error) {
	now := s.now()
	var state AttemptState
	var createdNew bool

	err := s.execTx(ctx, func(repo Repository) error {
		pkg, err := repo.GetPackage(ctx, packageID)
		if err != nil {
			return err
		}
		if !pkg.IsPublished {
			return ErrNotFound
		}
		allowed, err := s.canAccessPackage(ctx, userID, pkg.IsFreeTeaser, pkg.OrderIndex, pkg.LevelID)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrLevelAccessRequired
		}

		// Check if there is an existing in_progress attempt
		if existing, ok, err := repo.GetInProgressAttempt(ctx, userID, packageID); err != nil {
			return err
		} else if ok {
			sessions, err := repo.GetAttemptSessions(ctx, existing.ID)
			if err != nil {
				return err
			}
			sessions, _, _, err = s.reconcileAttempt(ctx, repo, &existing, sessions, now)
			if err != nil {
				return err
			}
			if existing.Status == AttemptStatusInProgress {
				state = s.buildAttemptState(existing, sessions, now)
				createdNew = false
				return nil
			}
		}

		// Start a brand-new attempt
		pkgSessions, err := repo.GetPackageSessions(ctx, packageID)
		if err != nil {
			return err
		}
		pqs, err := repo.GetPackageQuestions(ctx, packageID)
		if err != nil {
			return err
		}
		countBySession := make(map[uuid.UUID]int, len(pkgSessions))
		for _, pq := range pqs {
			countBySession[pq.PackageSessionID]++
		}
		nextNum, err := repo.GetNextAttemptNumber(ctx, userID, packageID)
		if err != nil {
			return err
		}

		att := StoredAttempt{
			ID:             uuid.New(),
			UserID:         userID,
			PackageID:      pkg.ID,
			PackageTitle:   pkg.Title,
			LevelID:        pkg.LevelID,
			LevelCode:      pkg.LevelCode,
			AttemptNumber:  nextNum,
			IsFirstAttempt: nextNum == 1,
			Status:         AttemptStatusInProgress,
			StartedAt:      now,
			ResumeUntil:    now.Add(AttemptResumeWindow),
			TotalQuestions: len(pqs),
		}
		sessionAttempts := make([]StoredSessionAttempt, len(pkgSessions))
		for i, ps := range pkgSessions {
			sessionAttempts[i] = StoredSessionAttempt{
				ID:               uuid.New(),
				AttemptID:        att.ID,
				PackageSessionID: ps.ID,
				SessionCode:      ps.SessionCode,
				Title:            ps.Title,
				OrderIndex:       ps.OrderIndex,
				DurationMinutes:  ps.DurationMinutes,
				Status:           SessionStatusNotStarted,
				QuestionCount:    countBySession[ps.ID],
			}
		}
		if _, err := repo.CreateAttempt(ctx, att, sessionAttempts); err != nil {
			return err
		}
		state = s.buildAttemptState(att, sessionAttempts, now)
		createdNew = true
		return nil
	})
	return state, createdNew, err
}

func (s *service) buildActiveSessionData(
	ctx context.Context,
	repo Repository,
	att StoredAttempt,
	sa StoredSessionAttempt,
	now time.Time,
) (ActiveSessionData, error) {
	pqs, err := repo.GetSessionQuestions(ctx, sa.PackageSessionID)
	if err != nil {
		return ActiveSessionData{}, err
	}
	answers, err := repo.GetAttemptAnswers(ctx, att.ID)
	if err != nil {
		return ActiveSessionData{}, err
	}

	sgIDs := make([]uuid.UUID, 0)
	sgSeen := make(map[uuid.UUID]struct{})
	mediaIDs := make([]uuid.UUID, 0)
	for _, pq := range pqs {
		if pq.Question.StimulusGroupID != nil {
			if _, ok := sgSeen[*pq.Question.StimulusGroupID]; !ok {
				sgSeen[*pq.Question.StimulusGroupID] = struct{}{}
				sgIDs = append(sgIDs, *pq.Question.StimulusGroupID)
			}
		}
		if pq.Question.AudioMediaID != nil {
			mediaIDs = append(mediaIDs, *pq.Question.AudioMediaID)
		}
		if pq.Question.ImageMediaID != nil {
			mediaIDs = append(mediaIDs, *pq.Question.ImageMediaID)
		}
		for _, o := range pq.Question.Options {
			if o.ImageMediaID != nil {
				mediaIDs = append(mediaIDs, *o.ImageMediaID)
			}
			if o.AudioMediaID != nil {
				mediaIDs = append(mediaIDs, *o.AudioMediaID)
			}
		}
	}
	sgMap, err := repo.GetStimulusGroupsByIDs(ctx, sgIDs)
	if err != nil {
		return ActiveSessionData{}, err
	}
	for _, sg := range sgMap {
		if sg.ImageMediaID != nil {
			mediaIDs = append(mediaIDs, *sg.ImageMediaID)
		}
		if sg.AudioMediaID != nil {
			mediaIDs = append(mediaIDs, *sg.AudioMediaID)
		}
	}
	refs, err := repo.GetMediaByIDs(ctx, mediaIDs)
	if err != nil {
		return ActiveSessionData{}, err
	}

	stimuli := make([]StudentStimulusGroup, 0, len(sgIDs))
	for _, id := range sgIDs {
		if sg, ok := sgMap[id]; ok {
			stimuli = append(stimuli, StudentStimulusGroup{
				ID:          sg.ID,
				Title:       sg.Title,
				ContentHTML: sg.ContentHTML,
				ImageURL:    s.mediaURL(refs, sg.ImageMediaID),
				AudioURL:    s.mediaURL(refs, sg.AudioMediaID),
			})
		}
	}

	questions := make([]StudentExamQuestion, len(pqs))
	for i, pq := range pqs {
		opts := make([]StudentOption, len(pq.Question.Options))
		for j, o := range pq.Question.Options {
			opts[j] = StudentOption{
				Index:    o.Index,
				Label:    o.Label,
				ImageURL: s.mediaURL(refs, o.ImageMediaID),
				AudioURL: s.mediaURL(refs, o.AudioMediaID),
			}
		}
		var sel *int16
		if ans, ok := answers[pq.QuestionID]; ok {
			v := ans.SelectedIndex
			sel = &v
		}
		questions[i] = StudentExamQuestion{
			QuestionID:      pq.QuestionID,
			OrderIndex:      pq.OrderIndex,
			Section:         pq.Question.Section,
			MondaiType:      pq.Question.MondaiType,
			StimulusGroupID: pq.Question.StimulusGroupID,
			PromptText:      pq.Question.PromptText,
			PromptHTML:      pq.Question.PromptHTML,
			NarabekaeSlots:  pq.Question.NarabekaeSlots,
			AudioURL:        s.mediaURL(refs, pq.Question.AudioMediaID),
			AudioPauseSec:   pq.Question.AudioPauseSec,
			ImageURL:        s.mediaURL(refs, pq.Question.ImageMediaID),
			Options:         opts,
			SelectedIndex:   sel,
		}
	}

	var startedAt, expiresAt time.Time
	if sa.StartedAt != nil {
		startedAt = *sa.StartedAt
	}
	if sa.ExpiresAt != nil {
		expiresAt = *sa.ExpiresAt
	}

	return ActiveSessionData{
		AttemptID:        att.ID,
		SessionAttemptID: sa.ID,
		SessionCode:      sa.SessionCode,
		Title:            sa.Title,
		OrderIndex:       sa.OrderIndex,
		DurationMinutes:  sa.DurationMinutes,
		Status:           sa.Status,
		ServerNow:        now,
		StartedAt:        startedAt,
		ExpiresAt:        expiresAt,
		ResumeUntil:      att.ResumeUntil,
		IsChoukai:        sa.SessionCode == TimedSessionChoukai,
		StimulusGroups:   stimuli,
		Questions:        questions,
	}, nil
}

func (s *service) StartSession(ctx context.Context, userID, attemptID, sessionAttemptID uuid.UUID) (ActiveSessionData, error) {
	now := s.now()
	var data ActiveSessionData

	err := s.execTx(ctx, func(repo Repository) error {
		att, err := repo.GetAttempt(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		sessions, err := repo.GetAttemptSessions(ctx, att.ID)
		if err != nil {
			return err
		}
		sessions, _, _, err = s.reconcileAttempt(ctx, repo, &att, sessions, now)
		if err != nil {
			return err
		}
		if att.Status == AttemptStatusExpired {
			return ErrAttemptExpired
		}
		if att.Status == AttemptStatusSubmitted {
			return ErrSessionLocked
		}

		targetIdx := -1
		for i, sa := range sessions {
			if sa.ID == sessionAttemptID {
				targetIdx = i
				break
			}
		}
		if targetIdx < 0 {
			return ErrNotFound
		}

		// Strict sequential enforcement: earlier sessions must be submitted or expired
		for i := 0; i < targetIdx; i++ {
			if sessions[i].Status != SessionStatusSubmitted && sessions[i].Status != SessionStatusExpired {
				return ErrPreviousSessionIncomplete
			}
		}

		target := sessions[targetIdx]
		if target.Status == SessionStatusSubmitted || target.Status == SessionStatusExpired {
			return ErrSessionLocked
		}

		if target.Status == SessionStatusNotStarted {
			expiresAt := now.Add(time.Duration(target.DurationMinutes) * time.Minute)
			if expiresAt.After(att.ResumeUntil) {
				expiresAt = att.ResumeUntil
			}
			if err := repo.StartSessionAttempt(ctx, target.ID, now, expiresAt); err != nil {
				return err
			}
			target.Status = SessionStatusInProgress
			target.StartedAt = &now
			target.ExpiresAt = &expiresAt
		}

		data, err = s.buildActiveSessionData(ctx, repo, att, target, now)
		return err
	})
	return data, err
}

func (s *service) SaveSessionAnswers(ctx context.Context, userID, attemptID, sessionAttemptID uuid.UUID, req SaveAnswersRequest) (SaveAnswersResponseData, error) {
	now := s.now()
	var resp SaveAnswersResponseData

	err := s.execTx(ctx, func(repo Repository) error {
		att, err := repo.GetAttempt(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		sessions, err := repo.GetAttemptSessions(ctx, att.ID)
		if err != nil {
			return err
		}
		sessions, _, _, err = s.reconcileAttempt(ctx, repo, &att, sessions, now)
		if err != nil {
			return err
		}
		if att.Status == AttemptStatusExpired {
			return ErrAttemptExpired
		}
		if att.Status == AttemptStatusSubmitted {
			return ErrSessionLocked
		}

		var target *StoredSessionAttempt
		for i := range sessions {
			if sessions[i].ID == sessionAttemptID {
				target = &sessions[i]
				break
			}
		}
		if target == nil {
			return ErrNotFound
		}
		if target.Status == SessionStatusExpired {
			return ErrSessionExpired
		}
		if target.Status != SessionStatusInProgress {
			return ErrSessionLocked
		}

		pqs, err := repo.GetSessionQuestions(ctx, target.PackageSessionID)
		if err != nil {
			return err
		}
		pqMap := make(map[uuid.UUID]StoredPackageQuestion, len(pqs))
		for _, pq := range pqs {
			pqMap[pq.QuestionID] = pq
		}

		savedCount := 0
		for _, a := range req.Answers {
			pq, ok := pqMap[a.QuestionID]
			if !ok {
				return FieldErrors{"answers": fmt.Sprintf("Soal %s tidak termasuk dalam sesi ini.", a.QuestionID)}
			}
			maxOpts := ExpectedOptionCount(pq.Question.MondaiType)
			if int(a.SelectedIndex) < 0 || int(a.SelectedIndex) >= maxOpts {
				return FieldErrors{"answers": "selected_index di luar jangkauan opsi soal."}
			}
			isCorrect := a.SelectedIndex == pq.Question.CorrectIndex
			earned := 0.0
			if isCorrect {
				earned = pq.PointsWeight
			}
			if err := repo.UpsertAnswer(ctx, StoredAnswer{
				AttemptID:        att.ID,
				SessionAttemptID: target.ID,
				QuestionID:       a.QuestionID,
				SelectedIndex:    a.SelectedIndex,
				IsCorrect:        isCorrect,
				PointsEarned:     earned,
				PointsPossible:   pq.PointsWeight,
				AnsweredAt:       now,
			}); err != nil {
				return err
			}
			savedCount++
		}

		refreshedSessions, err := repo.GetAttemptSessions(ctx, att.ID)
		if err != nil {
			return err
		}
		answeredCount := target.AnsweredCount
		for _, rs := range refreshedSessions {
			if rs.ID == target.ID {
				answeredCount = rs.AnsweredCount
				break
			}
		}

		var exp time.Time
		if target.ExpiresAt != nil {
			exp = *target.ExpiresAt
		}
		resp = SaveAnswersResponseData{
			SavedCount:    savedCount,
			AnsweredCount: answeredCount,
			ServerNow:     now,
			ExpiresAt:     exp,
		}
		return nil
	})
	return resp, err
}

func (s *service) SubmitSession(ctx context.Context, userID, attemptID, sessionAttemptID uuid.UUID, req SaveAnswersRequest) (SessionSubmitResult, error) {
	now := s.now()
	var out SessionSubmitResult

	err := s.execTx(ctx, func(repo Repository) error {
		att, err := repo.GetAttempt(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		sessions, err := repo.GetAttemptSessions(ctx, att.ID)
		if err != nil {
			return err
		}

		// Remember target status BEFORE reconcile so auto-submit right at expiry succeeds smoothly
		var preStatus SessionAttemptStatus
		targetIdx := -1
		for i, sa := range sessions {
			if sa.ID == sessionAttemptID {
				targetIdx = i
				preStatus = sa.Status
				break
			}
		}
		if targetIdx < 0 {
			return ErrNotFound
		}

		sessions, reconciledRes, reconciledXP, err := s.reconcileAttempt(ctx, repo, &att, sessions, now)
		if err != nil {
			return err
		}

		// If target session just expired during reconcile, return the clean state without accepting late answers
		if preStatus == SessionStatusInProgress && sessions[targetIdx].Status == SessionStatusExpired {
			out = SessionSubmitResult{
				Attempt:          s.buildAttemptState(att, sessions, now),
				AttemptCompleted: att.Status == AttemptStatusSubmitted || att.Status == AttemptStatusExpired,
				Result:           reconciledRes,
				XPAwarded:        reconciledXP.XPAwarded,
				TodayXP:          reconciledXP.TodayXP,
				DailyXPGoal:      reconciledXP.DailyXPGoal,
				CurrentStreak:    reconciledXP.CurrentStreak,
			}
			return nil
		}

		if att.Status != AttemptStatusInProgress {
			return ErrSessionLocked
		}
		target := &sessions[targetIdx]
		if target.Status != SessionStatusInProgress {
			return ErrSessionLocked
		}

		// Save any final answers submitted within time
		if len(req.Answers) > 0 {
			pqs, err := repo.GetSessionQuestions(ctx, target.PackageSessionID)
			if err != nil {
				return err
			}
			pqMap := make(map[uuid.UUID]StoredPackageQuestion, len(pqs))
			for _, pq := range pqs {
				pqMap[pq.QuestionID] = pq
			}
			for _, a := range req.Answers {
				pq, ok := pqMap[a.QuestionID]
				if !ok {
					return FieldErrors{"answers": fmt.Sprintf("Soal %s tidak termasuk dalam sesi ini.", a.QuestionID)}
				}
				maxOpts := ExpectedOptionCount(pq.Question.MondaiType)
				if int(a.SelectedIndex) < 0 || int(a.SelectedIndex) >= maxOpts {
					return FieldErrors{"answers": "selected_index di luar jangkauan opsi soal."}
				}
				isCorrect := a.SelectedIndex == pq.Question.CorrectIndex
				earned := 0.0
				if isCorrect {
					earned = pq.PointsWeight
				}
				if err := repo.UpsertAnswer(ctx, StoredAnswer{
					AttemptID:        att.ID,
					SessionAttemptID: target.ID,
					QuestionID:       a.QuestionID,
					SelectedIndex:    a.SelectedIndex,
					IsCorrect:        isCorrect,
					PointsEarned:     earned,
					PointsPossible:   pq.PointsWeight,
					AnsweredAt:       now,
				}); err != nil {
					return err
				}
			}
		}

		// Close session as submitted
		if err := repo.CloseSessionAttempt(ctx, target.ID, SessionStatusSubmitted, now); err != nil {
			return err
		}
		sessions, err = repo.GetAttemptSessions(ctx, att.ID)
		if err != nil {
			return err
		}

		allClosed := true
		for _, sa := range sessions {
			if sa.Status != SessionStatusSubmitted && sa.Status != SessionStatusExpired {
				allClosed = false
				break
			}
		}

		out = SessionSubmitResult{
			Attempt:          s.buildAttemptState(att, sessions, now),
			AttemptCompleted: allClosed,
		}
		if allClosed {
			res, xpRes, err := s.finalizeAttemptLocked(ctx, repo, &att, AttemptStatusSubmitted, now)
			if err != nil {
				return err
			}
			out.Attempt = s.buildAttemptState(att, sessions, now)
			out.Result = &res
			out.XPAwarded = xpRes.XPAwarded
			out.TodayXP = xpRes.TodayXP
			out.DailyXPGoal = xpRes.DailyXPGoal
			out.CurrentStreak = xpRes.CurrentStreak
		}
		return nil
	})
	return out, err
}

func (s *service) GetAttemptDetail(ctx context.Context, userID, attemptID uuid.UUID) (AttemptDetailData, error) {
	now := s.now()
	var detail AttemptDetailData

	err := s.execTx(ctx, func(repo Repository) error {
		att, err := repo.GetAttempt(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		sessions, err := repo.GetAttemptSessions(ctx, att.ID)
		if err != nil {
			return err
		}
		sessions, _, _, err = s.reconcileAttempt(ctx, repo, &att, sessions, now)
		if err != nil {
			return err
		}

		detail = AttemptDetailData{
			Attempt: s.buildAttemptState(att, sessions, now),
		}

		if att.Status == AttemptStatusInProgress {
			// Only expose active session (never answers/explanations)
			for _, sa := range sessions {
				if sa.Status == SessionStatusInProgress {
					active, err := s.buildActiveSessionData(ctx, repo, att, sa, now)
					if err != nil {
						return err
					}
					detail.ActiveSession = &active
					break
				}
			}
			return nil
		}

		// Completed or expired: expose full result & post-submit review
		bp, _ := BlueprintForLevel(att.LevelCode)
		allSectionsPassed := len(att.SectionScores) > 0
		for _, sc := range att.SectionScores {
			if !sc.PassedMin {
				allSectionsPassed = false
				break
			}
		}
		passedTotal := att.EstimatedTotalScore >= bp.TotalPassMark
		subAt := att.StartedAt
		if att.SubmittedAt != nil {
			subAt = *att.SubmittedAt
		}
		detail.Result = &AttemptResultSummary{
			IsEstimate:          true,
			EstimatedTotalScore: att.EstimatedTotalScore,
			MaxTotalScore:       bp.MaxTotalScore,
			TotalPassMark:       bp.TotalPassMark,
			EstimatedPassed:     att.EstimatedPassed,
			PassedTotal:         passedTotal,
			AllSectionsPassed:   allSectionsPassed,
			SectionScores:       att.SectionScores,
			TotalQuestions:      att.TotalQuestions,
			CorrectCount:        att.CorrectCount,
			IsFirstAttempt:      att.IsFirstAttempt,
			AttemptNumber:       att.AttemptNumber,
			SubmittedAt:         subAt,
		}

		pqs, err := repo.GetPackageQuestions(ctx, att.PackageID)
		if err != nil {
			return err
		}
		answers, err := repo.GetAttemptAnswers(ctx, att.ID)
		if err != nil {
			return err
		}

		sgIDs := make([]uuid.UUID, 0)
		sgSeen := make(map[uuid.UUID]struct{})
		mediaIDs := make([]uuid.UUID, 0)
		pqsBySession := make(map[uuid.UUID][]StoredPackageQuestion, len(sessions))
		for _, pq := range pqs {
			pqsBySession[pq.PackageSessionID] = append(pqsBySession[pq.PackageSessionID], pq)
			if pq.Question.StimulusGroupID != nil {
				if _, ok := sgSeen[*pq.Question.StimulusGroupID]; !ok {
					sgSeen[*pq.Question.StimulusGroupID] = struct{}{}
					sgIDs = append(sgIDs, *pq.Question.StimulusGroupID)
				}
			}
			if pq.Question.AudioMediaID != nil {
				mediaIDs = append(mediaIDs, *pq.Question.AudioMediaID)
			}
			if pq.Question.ImageMediaID != nil {
				mediaIDs = append(mediaIDs, *pq.Question.ImageMediaID)
			}
			for _, o := range pq.Question.Options {
				if o.ImageMediaID != nil {
					mediaIDs = append(mediaIDs, *o.ImageMediaID)
				}
				if o.AudioMediaID != nil {
					mediaIDs = append(mediaIDs, *o.AudioMediaID)
				}
			}
		}
		sgMap, err := repo.GetStimulusGroupsByIDs(ctx, sgIDs)
		if err != nil {
			return err
		}
		for _, sg := range sgMap {
			if sg.ImageMediaID != nil {
				mediaIDs = append(mediaIDs, *sg.ImageMediaID)
			}
			if sg.AudioMediaID != nil {
				mediaIDs = append(mediaIDs, *sg.AudioMediaID)
			}
		}
		refs, err := repo.GetMediaByIDs(ctx, mediaIDs)
		if err != nil {
			return err
		}

		reviewSessions := make([]ReviewSession, len(sessions))
		for i, sa := range sessions {
			sessPQs := pqsBySession[sa.PackageSessionID]
			sessStimuli := make([]StudentStimulusGroup, 0)
			sessSGSeen := make(map[uuid.UUID]struct{})
			revQs := make([]ReviewQuestion, len(sessPQs))
			for j, pq := range sessPQs {
				if pq.Question.StimulusGroupID != nil {
					if _, ok := sessSGSeen[*pq.Question.StimulusGroupID]; !ok {
						sessSGSeen[*pq.Question.StimulusGroupID] = struct{}{}
						if sg, ok := sgMap[*pq.Question.StimulusGroupID]; ok {
							sessStimuli = append(sessStimuli, StudentStimulusGroup{
								ID:          sg.ID,
								Title:       sg.Title,
								ContentHTML: sg.ContentHTML,
								ImageURL:    s.mediaURL(refs, sg.ImageMediaID),
								AudioURL:    s.mediaURL(refs, sg.AudioMediaID),
							})
						}
					}
				}
				opts := make([]StudentOption, len(pq.Question.Options))
				for k, o := range pq.Question.Options {
					opts[k] = StudentOption{
						Index:    o.Index,
						Label:    o.Label,
						ImageURL: s.mediaURL(refs, o.ImageMediaID),
						AudioURL: s.mediaURL(refs, o.AudioMediaID),
					}
				}
				var sel *int16
				isCorrect := false
				if ans, ok := answers[pq.QuestionID]; ok {
					v := ans.SelectedIndex
					sel = &v
					isCorrect = ans.IsCorrect
				}
				revQs[j] = ReviewQuestion{
					StudentExamQuestion: StudentExamQuestion{
						QuestionID:      pq.QuestionID,
						OrderIndex:      pq.OrderIndex,
						Section:         pq.Question.Section,
						MondaiType:      pq.Question.MondaiType,
						StimulusGroupID: pq.Question.StimulusGroupID,
						PromptText:      pq.Question.PromptText,
						PromptHTML:      pq.Question.PromptHTML,
						NarabekaeSlots:  pq.Question.NarabekaeSlots,
						AudioURL:        s.mediaURL(refs, pq.Question.AudioMediaID),
						AudioPauseSec:   pq.Question.AudioPauseSec,
						ImageURL:        s.mediaURL(refs, pq.Question.ImageMediaID),
						Options:         opts,
						SelectedIndex:   sel,
					},
					IsCorrect:       isCorrect,
					CorrectIndex:    pq.Question.CorrectIndex,
					ExplanationHTML: pq.Question.ExplanationHTML,
					AudioScript:     pq.Question.AudioScript,
					GrammarPointID:  pq.Question.GrammarPointID,
					KanjiID:         pq.Question.KanjiID,
					KotobaID:        pq.Question.KotobaID,
				}
			}
			reviewSessions[i] = ReviewSession{
				SessionAttemptID: sa.ID,
				SessionCode:      sa.SessionCode,
				Title:            sa.Title,
				OrderIndex:       sa.OrderIndex,
				Status:           sa.Status,
				StimulusGroups:   sessStimuli,
				Questions:        revQs,
			}
		}
		detail.ReviewSessions = reviewSessions
		return nil
	})
	return detail, err
}
