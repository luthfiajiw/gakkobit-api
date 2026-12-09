package listening

import (
	"context"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestListeningMigration29AndDatabaseEndToEnd(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()

	adminID := uuid.New()
	studentID := uuid.New()
	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role) VALUES
		($1, 'admin-choukai@example.test', 'Admin', 'Admin'),
		($2, 'student-choukai@example.test', 'Student', 'User')`, adminID, studentID)

	tx := db.NewTx(pool)
	actSvc := activity.NewService(tx, activity.NewRepository(pool))
	tts := &mockTTS{enabled: true}
	st := &mockStorage{enabled: true}
	now := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)

	svc := &service{
		tx:          tx,
		repo:        NewRepository(pool),
		activity:    actSvc,
		levelAccess: AllowAllLevelAccess{},
		tts:         tts,
		storage:     st,
		audioBucket: "choukai-audio",
		imageBucket: "choukai-images",
		clock:       func() time.Time { return now },
	}

	// 1. Create and publish set -> renders 1 item audio + 2 sokuji option audios
	created, err := svc.CreateSet(ctx, adminID, SetInput{
		Title:       "Latihan Sokuji N5",
		Description: "Respons cepat N5",
		Level:       "N5",
		ItemType:    ItemTypeSokuji,
		OrderIndex:  1,
		IsPublished: true,
		Items: []ItemInput{
			{
				PromptText: "Pilih jawaban yang tepat.",
				Script:     []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "ありがとう。"}},
				Options: []OptionInput{
					{Label: "1", ScriptText: "どういたしまして。", Voice: "ja-JP-KeitaNeural"},
					{Label: "2", ScriptText: "さようなら。", Voice: "ja-JP-KeitaNeural"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Respons terima kasih adalah どういたしまして。</p>",
			},
		},
	})
	if err != nil || !created.IsPublished || len(created.Items) != 1 || created.Items[0].AudioMediaID == nil || len(tts.calls) != 3 {
		t.Fatalf("CreateSet failed: created=%+v calls=%d err=%v", created, len(tts.calls), err)
	}

	// 2. Student starts practice attempt, answers item, submits -> 100%, +2 XP listening_attempt
	start, err := svc.StartAttempt(ctx, studentID, created.ID, StartAttemptRequest{Mode: AttemptModePractice})
	if err != nil || len(start.Items) != 1 {
		t.Fatalf("StartAttempt failed: %+v err=%v", start, err)
	}
	if _, err := svc.AnswerPracticeItem(ctx, studentID, start.AttemptID, AnswerItemRequest{
		ItemID:        created.Items[0].ID,
		SelectedIndex: 0,
	}); err != nil {
		t.Fatalf("AnswerPracticeItem failed: %v", err)
	}
	sub, err := svc.SubmitAttempt(ctx, studentID, start.AttemptID, SubmitAttemptRequest{})
	if err != nil || sub.ScorePercent != 100 || sub.XPAwarded != 2 || sub.CurrentStreak != 1 {
		t.Fatalf("SubmitAttempt failed: %+v err=%v", sub, err)
	}

	// 3. ListStudentSets reflects best_score=100, attempts_count=1, completed_today=true + out-of-range page works
	list, meta, err := svc.ListStudentSets(ctx, studentID, SetFilter{Level: "N5", Type: "sokuji"})
	if err != nil || len(list) != 1 || list[0].BestScore == nil || *list[0].BestScore != 100 || list[0].AttemptsCount != 1 || !list[0].CompletedToday || meta.Total != 1 {
		t.Fatalf("ListStudentSets mismatch: list=%+v meta=%+v err=%v", list, meta, err)
	}
	emptyPage, emptyMeta, err := svc.ListStudentSets(ctx, studentID, SetFilter{
		Level:      "N5",
		Pagination: utils.PaginationParams{Page: 5, Limit: 10, Paginated: true},
	})
	if err != nil || len(emptyPage) != 0 || emptyMeta.Total != 1 {
		t.Fatalf("out-of-range pagination failed: len=%d meta=%+v err=%v", len(emptyPage), emptyMeta, err)
	}

	// 4. UpdateSet editing prompt while retaining item ID must preserve historical listening_answers
	retainedID := created.Items[0].ID
	updated, err := svc.UpdateSet(ctx, adminID, created.ID, SetInput{
		Title:       "Latihan Sokuji N5 (Revisi)",
		Description: "Respons cepat N5",
		Level:       "N5",
		ItemType:    ItemTypeSokuji,
		OrderIndex:  1,
		IsPublished: true,
		Version:     created.Version,
		Items: []ItemInput{
			{
				ID:         &retainedID,
				PromptText: "Pilih jawaban yang paling tepat.",
				Script:     []ScriptTurn{{Speaker: "Pembicara A", Voice: "ja-JP-NanamiNeural", Text: "ありがとう。"}},
				Options: []OptionInput{
					{Label: "1", ScriptText: "どういたしまして。", Voice: "ja-JP-KeitaNeural"},
					{Label: "2", ScriptText: "さようなら。", Voice: "ja-JP-KeitaNeural"},
				},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Respons terima kasih adalah どういたしまして。</p>",
			},
		},
	})
	if err != nil || updated.Version != created.Version+1 {
		t.Fatalf("UpdateSet failed: updated=%+v err=%v", updated, err)
	}
	var answerCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM listening_answers WHERE attempt_id = $1 AND item_id = $2`, start.AttemptID, retainedID).Scan(&answerCount); err != nil {
		t.Fatal(err)
	}
	if answerCount != 1 {
		t.Fatalf("UpdateSet wiped listening_answers: count=%d, want 1", answerCount)
	}
	detailAfterEdit, err := svc.GetAttemptDetail(ctx, studentID, start.AttemptID)
	if err != nil || len(detailAfterEdit.ReviewItems) != 1 || detailAfterEdit.ReviewItems[0].SelectedIndex == nil || *detailAfterEdit.ReviewItems[0].SelectedIndex != 0 {
		t.Fatalf("GetAttempt after UpdateSet lost student answer: %+v err=%v", detailAfterEdit, err)
	}

	// 5. UpdateSet rejects unknown/foreign item IDs with FieldErrors
	foreignID := uuid.New()
	if _, err := svc.UpdateSet(ctx, adminID, created.ID, SetInput{
		Title:       "Latihan Sokuji N5",
		Level:       "N5",
		ItemType:    ItemTypeSokuji,
		OrderIndex:  1,
		IsPublished: false,
		Version:     updated.Version,
		Items: []ItemInput{
			{
				ID:           &foreignID,
				PromptText:   "Foreign ID test",
				Script:       []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "はい。"}},
				Options:      []OptionInput{{Label: "A"}, {Label: "B"}},
				CorrectIndex: 0,
			},
		},
	}); err == nil {
		t.Fatal("expected FieldErrors for unknown item ID")
	}

	// 6. Migration 29 down/up roundtrip
	testdb.Migrate(t, pool, 29, "down")
	testdb.Migrate(t, pool, 29, "up")
}
