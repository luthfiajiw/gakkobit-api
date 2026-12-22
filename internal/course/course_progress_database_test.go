package course

import (
	"context"
	"errors"
	"testing"

	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

func TestModuleAndLessonProgressSynchronizationDatabase(t *testing.T) {
	pool := testdb.New(t, 31)
	ctx := context.Background()
	repo := NewRepository(pool)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	userID, courseID, module1ID, lesson1AID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO users(id,email,display_name) VALUES($1,'course-progress@test.test','Student')`, userID)
	exec(`INSERT INTO courses(id,level_id,slug,title,is_published)
		SELECT $1,id,'progress-test','Course',true FROM levels WHERE code='N5'`, courseID)
	exec(`INSERT INTO modules(id,course_id,slug,title,order_index,is_entry,is_published)
		VALUES($1,$2,'module-1','Module 1',0,true,true)`, module1ID, courseID)
	exec(`INSERT INTO lessons(id,module_id,slug,title,order_index,is_entry,is_published,content)
		VALUES($1,$2,'lesson-1a','Lesson 1A',0,true,true,'{}')`, lesson1AID, module1ID)

	// Add a second lesson in module 1.
	lesson1BID := uuid.New()
	exec(`INSERT INTO lessons(id, module_id, slug, title, order_index, is_entry, is_published, content)
		VALUES($1, $2, 'lesson-1b', 'Lesson 1B', 1, false, true, '{}')`, lesson1BID, module1ID)

	// Add module 2 depending on module 1 via module_prerequisites.
	module2ID := uuid.New()
	lesson2AID := uuid.New()
	exec(`INSERT INTO modules(id, course_id, slug, title, order_index, is_entry, is_published)
		VALUES($1, $2, 'module-2', 'Module 2', 1, false, true)`, module2ID, courseID)
	exec(`INSERT INTO module_prerequisites(module_id, required_module_id) VALUES($1, $2)`, module2ID, module1ID)
	exec(`INSERT INTO lessons(id, module_id, slug, title, order_index, is_entry, is_published, content)
		VALUES($1, $2, 'lesson-2a', 'Lesson 2A', 0, true, true, '{}')`, lesson2AID, module2ID)

	// Add module 3 (no prerequisite) with a published active final_exam.
	module3ID := uuid.New()
	lesson3AID := uuid.New()
	exam3ID := uuid.New()
	exec(`INSERT INTO modules(id, course_id, slug, title, order_index, is_entry, is_published)
		VALUES($1, $2, 'module-3', 'Module 3', 2, false, true)`, module3ID, courseID)
	exec(`INSERT INTO lessons(id, module_id, slug, title, order_index, is_entry, is_published, content)
		VALUES($1, $2, 'lesson-3a', 'Lesson 3A', 0, true, true, '{}')`, lesson3AID, module3ID)
	exec(`INSERT INTO question_sets(id, lineage_id, module_id, title, kind, skill, passing_score, is_published, order_index)
		VALUES($1, $1, $2, 'Final Exam 3', 'final_exam', 'reading', 80, true, 0)`, exam3ID, module3ID)

	// 1. ListLessons marks lessons in module 2 as locked when module_prerequisites are not completed.
	moduleLessons, err := repo.ListLessons(ctx, courseID, userID)
	if err != nil {
		t.Fatalf("ListLessons() error = %v", err)
	}
	statusByLesson := make(map[uuid.UUID]model.Status)
	for _, ml := range moduleLessons {
		for _, ls := range ml.Lessons {
			statusByLesson[ls.ID] = ls.Status
		}
	}
	if statusByLesson[lesson1AID] != model.StatusUnlocked || statusByLesson[lesson1BID] != model.StatusUnlocked {
		t.Fatalf("expected module 1 lessons unlocked, got 1A=%s 1B=%s", statusByLesson[lesson1AID], statusByLesson[lesson1BID])
	}
	if statusByLesson[lesson2AID] != model.StatusLocked {
		t.Fatalf("expected module 2 lesson locked due to module prerequisite, got %s", statusByLesson[lesson2AID])
	}

	// 2. UpsertLessonProgress returns ErrModulePrerequisiteNotCompleted when module prerequisites are not completed.
	inProgress := model.StatusInProgress
	if _, err := repo.UpsertLessonProgress(ctx, lesson2AID, userID, model.UpsertLessonProgressRequest{Status: &inProgress}); !errors.Is(err, utils.ErrModulePrerequisiteNotCompleted) {
		t.Fatalf("expected ErrModulePrerequisiteNotCompleted, got %v", err)
	}

	// 3. UpsertModuleProgress returns ErrModuleLessonsNotCompleted when trying to complete module with incomplete lessons.
	completed := model.StatusCompleted
	if _, err := repo.UpsertModuleProgress(ctx, courseID, module1ID, userID, model.UpsertModuleProgressRequest{Status: &completed}); !errors.Is(err, utils.ErrModuleLessonsNotCompleted) {
		t.Fatalf("expected ErrModuleLessonsNotCompleted, got %v", err)
	}

	// 4. UpsertLessonProgress sets module progress to in_progress while lessons remain incomplete.
	prog1A, err := repo.UpsertLessonProgress(ctx, lesson1AID, userID, model.UpsertLessonProgressRequest{Status: &inProgress})
	if err != nil {
		t.Fatalf("UpsertLessonProgress(1A in_progress) error = %v", err)
	}
	if prog1A.ModuleID != module1ID || prog1A.ModuleStatus != model.StatusInProgress {
		t.Fatalf("expected module 1 in_progress, got module=%s status=%s", prog1A.ModuleID, prog1A.ModuleStatus)
	}

	prog1ACompleted, err := repo.UpsertLessonProgress(ctx, lesson1AID, userID, model.UpsertLessonProgressRequest{Status: &completed})
	if err != nil {
		t.Fatalf("UpsertLessonProgress(1A completed) error = %v", err)
	}
	if prog1ACompleted.ModuleStatus != model.StatusInProgress {
		t.Fatalf("expected module 1 still in_progress with 1B incomplete, got %s", prog1ACompleted.ModuleStatus)
	}

	// 5. Completing the last lesson in module 1 (no final exam) auto-completes module 1.
	prog1BCompleted, err := repo.UpsertLessonProgress(ctx, lesson1BID, userID, model.UpsertLessonProgressRequest{Status: &completed})
	if err != nil {
		t.Fatalf("UpsertLessonProgress(1B completed) error = %v", err)
	}
	if prog1BCompleted.ModuleID != module1ID || prog1BCompleted.ModuleStatus != model.StatusCompleted {
		t.Fatalf("expected module 1 auto-completed, got module=%s status=%s", prog1BCompleted.ModuleID, prog1BCompleted.ModuleStatus)
	}

	// 6. ListLessons now unlocks lesson 2A and UpsertLessonProgress succeeds for lesson 2A.
	moduleLessonsAfter, err := repo.ListLessons(ctx, courseID, userID)
	if err != nil {
		t.Fatalf("ListLessons() after module 1 completion error = %v", err)
	}
	for _, ml := range moduleLessonsAfter {
		for _, ls := range ml.Lessons {
			if ls.ID == lesson2AID && ls.Status != model.StatusUnlocked {
				t.Fatalf("expected lesson 2A unlocked after module 1 completion, got %s", ls.Status)
			}
		}
	}
	prog2A, err := repo.UpsertLessonProgress(ctx, lesson2AID, userID, model.UpsertLessonProgressRequest{Status: &inProgress})
	if err != nil {
		t.Fatalf("UpsertLessonProgress(2A in_progress) error = %v", err)
	}
	if prog2A.ModuleID != module2ID || prog2A.ModuleStatus != model.StatusInProgress {
		t.Fatalf("expected module 2 in_progress, got module=%s status=%s", prog2A.ModuleID, prog2A.ModuleStatus)
	}

	// 7. Completing all lessons in module 3 keeps module 3 in_progress because a published active final_exam exists.
	prog3A, err := repo.UpsertLessonProgress(ctx, lesson3AID, userID, model.UpsertLessonProgressRequest{Status: &completed})
	if err != nil {
		t.Fatalf("UpsertLessonProgress(3A completed) error = %v", err)
	}
	if prog3A.ModuleID != module3ID || prog3A.ModuleStatus != model.StatusInProgress {
		t.Fatalf("expected module 3 in_progress when final_exam exists, got module=%s status=%s", prog3A.ModuleID, prog3A.ModuleStatus)
	}

	// 8. Deactivating the level hides course/lessons and blocks progress updates with NotFound.
	exec(`UPDATE levels SET is_active = false`)
	courses, err := repo.List(ctx)
	if err != nil || len(courses) != 0 {
		t.Fatalf("expected 0 courses for inactive level, got %d err=%v", len(courses), err)
	}
	if _, err := repo.GetCourseDetail(ctx, courseID, userID); !errors.Is(err, utils.ErrCourseNotFound) {
		t.Fatalf("expected ErrCourseNotFound for inactive level, got %v", err)
	}
	if _, err := repo.ListLessons(ctx, courseID, userID); !errors.Is(err, utils.ErrCourseNotFound) {
		t.Fatalf("expected ErrCourseNotFound in ListLessons for inactive level, got %v", err)
	}
	if _, err := repo.GetLessonDetail(ctx, lesson3AID); !errors.Is(err, utils.ErrLessonNotFound) {
		t.Fatalf("expected ErrLessonNotFound for inactive level, got %v", err)
	}
	if _, err := repo.UpsertLessonProgress(ctx, lesson3AID, userID, model.UpsertLessonProgressRequest{Status: &inProgress}); !errors.Is(err, utils.ErrLessonNotFound) {
		t.Fatalf("expected ErrLessonNotFound in UpsertLessonProgress for inactive level, got %v", err)
	}
	if _, err := repo.UpsertModuleProgress(ctx, courseID, module3ID, userID, model.UpsertModuleProgressRequest{Status: &inProgress}); !errors.Is(err, utils.ErrModuleNotFound) {
		t.Fatalf("expected ErrModuleNotFound in UpsertModuleProgress for inactive level, got %v", err)
	}
}
