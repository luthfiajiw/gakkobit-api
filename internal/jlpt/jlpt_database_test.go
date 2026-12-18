package jlpt

import (
	"context"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestJLPTMigration32AndDatabaseEndToEnd(t *testing.T) {
	pool := testdb.New(t, 32)
	ctx := context.Background()

	studentID := uuid.New()
	execSQL(t, pool, `INSERT INTO users(id, email, display_name, role) VALUES ($1, 'student-jlpt@example.test', 'Student', 'User')`, studentID)

	tx := db.NewTx(pool)
	repo := NewRepository(pool)
	actSvc := activity.NewService(tx, activity.NewRepository(pool))
	now := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)

	svc := &service{
		tx:          tx,
		repo:        repo,
		activity:    actSvc,
		levelAccess: denyAllLevelAccess{},
		tts:         &fakeTTS{enabled: true},
		storage:     &fakeStorage{enabled: true},
		audioBucket: "choukai-audio",
		imageBucket: "choukai-images",
		clock:       func() time.Time { return now },
	}

	// 1. Seed starter N5 #1 and N4 #1
	sum, err := SeedStarterPackages(ctx, svc, repo)
	if err != nil || len(sum.CreatedPackages) != 2 {
		t.Fatalf("SeedStarterPackages failed: %+v err=%v", sum, err)
	}

	// 1b. Filtered student catalog query (?level=N5) must execute cleanly in Postgres
	n5List, n5Meta, err := svc.ListStudentPackages(ctx, studentID, PackageFilter{Level: "N5"})
	if err != nil || len(n5List) != 1 || n5Meta.Total != 1 || n5List[0].Code != "n5-mock-1" {
		t.Fatalf("ListStudentPackages(level=N5) failed: list=%+v meta=%+v err=%v", n5List, n5Meta, err)
	}

	// 2. Verify DB trigger rejects assigning placement question to mock package
	n5Pkg, ok, err := repo.GetPackageByCode(ctx, "n5-mock-1")
	if err != nil || !ok {
		t.Fatalf("n5-mock-1 missing: %v", err)
	}
	sessions, err := repo.GetPackageSessions(ctx, n5Pkg.ID)
	if err != nil || len(sessions) != 3 {
		t.Fatalf("expected 3 sessions: %v", err)
	}
	placementQ, err := svc.CreateQuestion(ctx, QuestionInput{
		Level:      "N5",
		Section:    SectionMojiGoi,
		MondaiType: MondaiKanjiYomi,
		Usage:      UsagePlacement,
		PromptText: "DB trigger test placement Q",
		Options:    []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO public.jlpt_mock_package_questions (package_id, package_session_id, question_id, order_index, points_weight)
		VALUES ($1, $2, $3, 99, 1.0)
	`, n5Pkg.ID, sessions[0].ID, placementQ.ID); err == nil {
		t.Fatalf("expected DB trigger to block placement question in jlpt_mock_package_questions")
	}

	// 3. Complete full student attempt on free N5 #1 and verify XP + score
	att, created, err := svc.StartOrResumeAttempt(ctx, studentID, n5Pkg.ID)
	if err != nil || !created || !att.IsFirstAttempt {
		t.Fatalf("StartOrResumeAttempt failed: %+v err=%v", att, err)
	}
	for i, sa := range att.Sessions {
		active, err := svc.StartSession(ctx, studentID, att.AttemptID, sa.SessionAttemptID)
		if err != nil {
			t.Fatalf("StartSession(%d) failed: %v", i, err)
		}
		ans := make([]AnswerInput, 0, len(active.Questions))
		for _, q := range active.Questions {
			stored, err := repo.GetQuestion(ctx, q.QuestionID)
			if err != nil {
				t.Fatal(err)
			}
			ans = append(ans, AnswerInput{QuestionID: q.QuestionID, SelectedIndex: stored.CorrectIndex})
		}
		res, err := svc.SubmitSession(ctx, studentID, att.AttemptID, sa.SessionAttemptID, SaveAnswersRequest{Answers: ans})
		if err != nil {
			t.Fatalf("SubmitSession(%d) failed: %v", i, err)
		}
		if i == len(att.Sessions)-1 {
			if !res.AttemptCompleted || res.Result == nil || res.Result.EstimatedTotalScore != 180 || res.XPAwarded != XPJLPTMockAttempt {
				t.Fatalf("final submit unexpected: %+v", res)
			}
		}
	}

	// 4. Verify migration 32 down cleanly reverses all objects
	testdb.Migrate(t, pool, 32, "down")
}
