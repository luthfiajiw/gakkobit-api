package course

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/internal/grammar"
	"nihon-no-hikari-api/internal/learningaccess"
	"nihon-no-hikari-api/internal/question"
	"nihon-no-hikari-api/internal/srs"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

type pathTestAuth struct {
	middleware.Middleware
	user uuid.UUID
}

func (a pathTestAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error { c.Locals(utils.UserIDKey, a.user); return c.Next() }
}
func (a pathTestAuth) RequireRole(role string) fiber.Handler {
	return func(c fiber.Ctx) error {
		if role != "Admin" {
			return c.SendStatus(403)
		}
		return c.Next()
	}
}

func TestActivityMappingDatabase(t *testing.T) {
	t.Setenv("LEARNING_PATH_ENABLED", "true")
	t.Setenv("COURSE_ACTIVITY_EDITOR_ENABLED", "true")
	t.Setenv("LEARNING_ACCESS_ENFORCED", "true")
	pool := testdb.New(t, 45)
	ctx := context.Background()
	var lesson, source uuid.UUID
	if err := pool.QueryRow(ctx, `WITH c AS (INSERT INTO courses(level_id,slug,title,is_published)
		SELECT id,'lp-test','Test',true FROM levels WHERE code='N5' RETURNING id),
		m AS (INSERT INTO modules(course_id,slug,title,order_index,is_entry,is_published)
		SELECT id,'lp-test','Test',1,true,true FROM c RETURNING id)
		INSERT INTO lessons(module_id,slug,title,order_index,is_entry,is_published,content)
		SELECT id,'lp-test','Test',1,true,true,'{}' FROM m RETURNING id`).Scan(&lesson); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `WITH topic AS (INSERT INTO grammar_topics(level_id,title,is_published)
		SELECT level_id,'test',true FROM courses WHERE slug='lp-test' RETURNING id,level_id)
		INSERT INTO grammar_points(topic_id,level_id,pattern,meaning_short,is_published)
		SELECT id,level_id,'です','test',true FROM topic RETURNING id`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	r := activityRepository{pool, db.NewTx(pool)}
	parent := activityParent{id: lesson}
	// Migrate after saving a legacy mapping to verify in-place preservation.
	var oldID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO lesson_activities(lesson_id,activity_type,title,selection_mode,order_index,estimated_minutes,is_published)
		VALUES($1,'grammar','Bunpou','custom',1,3,true) RETURNING id`, lesson).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	var oldItem uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO lesson_activity_items(activity_id,source_type,source_id,order_index)
		VALUES($1,'grammar',$2,1) RETURNING id`, oldID, source).Scan(&oldItem); err != nil {
		t.Fatal(err)
	}
	var legacyUser uuid.UUID
	if err := pool.QueryRow(ctx, `WITH u AS (
		INSERT INTO users(id,email,display_name) VALUES(gen_random_uuid(),'legacy@test.test','Legacy learner') RETURNING id
	) INSERT INTO user_lesson_activity_item_progress(user_id,activity_item_id) SELECT id,$1 FROM u RETURNING user_id`, oldItem).Scan(&legacyUser); err != nil {
		t.Fatal(err)
	}
	testdb.Migrate(t, pool, 46, "up")
	testdb.Migrate(t, pool, 47, "up")
	var preserved bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM user_lesson_activity_item_progress WHERE user_id=$1 AND activity_item_id=$2)`, legacyUser, oldItem).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("pre-46 progress not preserved: %v", err)
	}
	if _, err := r.search(ctx, parent, "grammar", "", "", 1, false); err != nil {
		t.Fatal(err)
	}
	zero, two, three, negative := 0, 2, 3, -1
	list := []model.LessonActivity{{ID: oldID, Kind: "grammar", Title: "Bunpou", Minutes: &zero, Mode: "custom", Published: true, Items: []model.PracticeItem{{SourceType: "grammar", SourceID: source}}}}
	if err := r.save(ctx, parent, list); err != nil {
		t.Fatal(err)
	}
	data, err := r.mapping(ctx, parent)
	if err != nil || json.Unmarshal(data, &list) != nil || len(list) != 1 || list[0].ID != oldID ||
		list[0].Minutes == nil || *list[0].Minutes != 0 || !strings.Contains(string(data), oldItem.String()) {
		t.Fatalf("read %s: %v", data, err)
	}
	for _, invalid := range []*int{nil, &negative} {
		list[0].Minutes = invalid
		if err := r.save(ctx, parent, list); err == nil {
			t.Fatal("missing or negative duration accepted")
		}
	}
	list[0].Minutes = &zero
	if err := r.save(ctx, parent, list); err != nil {
		t.Fatal(err)
	}
	list[0].Items[0].SourceID = uuid.New()
	if err := r.save(ctx, parent, list); err == nil {
		t.Fatal("invalid source accepted")
	}
	user := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,email,display_name,role) VALUES($1,'path@test.test','Test','Admin')`, user); err != nil {
		t.Fatal(err)
	}
	svc := NewService(db.NewTx(pool), NewRepository(pool), nil)
	app := fiber.New()
	auth := pathTestAuth{user: user}
	RegisterActivities(app, pool, db.NewTx(pool), auth)
	srs.RegisterActivityEnrollment(app, db.NewTx(pool), auth)
	RegisterPath(app, svc, pool, db.NewTx(pool), auth)
	learningaccess.Register(app, auth, pool)
	app.Get("/api/v1/grammar/test", func(c fiber.Ctx) error {
		items, total, err := grammar.NewRepository(pool).ListStudentPointsPaginated(c.Context(), grammar.PointFilter{Search: "です"})
		if err != nil {
			return err
		}
		if !learningaccess.From(c.Context()).Allows("grammar", source) {
			if total != 0 || len(items) != 0 {
				return c.SendStatus(500)
			}
			return learningaccess.Locked(c)
		}
		if total != 1 || len(items) != 1 {
			return c.SendStatus(500)
		}
		return c.SendString("allowed")
	})
	check := func(method, url string, status int, contains string) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/"+url, nil)
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status || !strings.Contains(string(raw), contains) {
			t.Fatalf("%s: %d %s", url, resp.StatusCode, raw)
		}
	}
	base := "learning-activities/" + list[0].ID.String()
	check("GET", "admin/lessons/"+lesson.String()+"/activities", 200, "Bunpou")
	check("GET", "admin/learning-content/coverage", 200, "unmapped")
	check("GET", "grammar/test", 403, "prasyarat")
	check("POST", base+"/srs", 403, "SRS")
	check("POST", base+"/start", 404, "tersedia")
	first, err := r.path(ctx, svc, user, uuid.Nil)
	if err != nil || first.RecommendedActivityID != nil || first.Summary.Total != 1 || first.Units[0].Activities[0].Status != "locked" {
		t.Fatalf("initial path %+v: %v", first, err)
	}
	if _, err := r.detail(ctx, user, list[0].ID); err == nil {
		t.Fatal("premature access")
	}
	p, err := learningaccess.Load(ctx, pool, user)
	if err != nil || p.Allows("grammar", source) {
		t.Fatalf("locked: %v", err)
	}
	var module uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT module_id FROM lessons WHERE id=$1`, lesson).Scan(&module); err != nil {
		t.Fatal(err)
	}
	exam, prompt, correct, wrong := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `WITH exam AS (
		INSERT INTO question_sets(id,lineage_id,module_id,title,kind,skill,passing_score,is_published,order_index)
		VALUES($1,$1,$2,'Ujian','final_exam','reading',80,true,1) RETURNING id
	), q AS (
		INSERT INTO questions(id,question_set_id,question_type,skill,prompt_text,stimulus_text,points,order_index)
		SELECT $3,id,'multiple_choice','reading','Pilih jawaban','あ',1,0 FROM exam RETURNING id
	)
	INSERT INTO question_options(id,question_id,label,is_correct,order_index)
	SELECT answer.id,q.id,answer.label,answer.is_correct,answer.position FROM q CROSS JOIN
	(VALUES($4::uuid,'a',true,0),($5::uuid,'b',false,1)) answer(id,label,is_correct,position)`, exam, module, prompt, correct, wrong); err != nil {
		t.Fatal(err)
	}
	completed := model.StatusCompleted
	finish := model.UpsertLessonProgressRequest{Status: &completed}
	if response, err := svc.UpsertLessonProgress(ctx, lesson, user, finish); err != nil || response.Data.ModuleStatus != model.StatusInProgress {
		t.Fatalf("lesson completed before exam: %+v %v", response, err)
	}
	p, err = learningaccess.Load(ctx, pool, user)
	if err != nil || !p.Allows("grammar", source) {
		t.Fatalf("grant: %v", err)
	}
	if _, err := r.detail(ctx, user, list[0].ID); err != nil {
		t.Fatal(err)
	}
	check("GET", "grammar/test", 200, "allowed")
	check("GET", "learning-path/library", 200, `"grammar":{"studied":0,"available":1}`)
	check("POST", base+"/study/"+source.String(), 404, "tersedia")
	check("POST", base+"/skip", 200, "です")
	check("GET", "learning-path", 200, `"skipped":true`)
	check("POST", base+"/start", 200, "です")
	check("POST", base+"/srs", 200, `"added":1`)
	check("POST", base+"/srs", 200, `"added":0`)
	if _, err := pool.Exec(ctx, `INSERT INTO learning_activity_logs(user_id,origin,record_id,kind,source_id,title,occurred_at)
		VALUES($1,'practice',gen_random_uuid(),'grammar_practiced',$2,'test',now())`, user, source); err != nil {
		t.Fatal(err)
	}
	last, err := r.path(ctx, svc, user, first.CourseID)
	if err != nil || len(last.Units) == 0 || last.Units[0].Activities[0].Status != "completed" {
		t.Fatalf("completion %+v: %v", last, err)
	}
	// Only the selected word and phrase are available, even within the same topic.
	topic, word, lockedWord := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `WITH cover AS (
		INSERT INTO kotoba_media(id,kind,bucket,object_path,mime_type,size_bytes,uploaded_by,status)
		VALUES(gen_random_uuid(),'cover','covers','path.png','image/png',100,$1,'ready') RETURNING id
	), topic AS (
		INSERT INTO kotoba_topics(id,level_id,title,category,description,order_index,is_active,is_visible,cover_media_id)
		SELECT $2,(SELECT id FROM levels WHERE code='N5'),'Dasar SRS','Dasar','Topik',1,true,true,id FROM cover RETURNING id
	)
	INSERT INTO kotoba_vocabularies(id,topic_id,kanji,hiragana,furigana,romaji,translation,example_japanese,example_indonesian,type,order_index)
	SELECT $3::uuid,id,'水','みず','[]'::jsonb,'mizu','air','水です。','Air.','noun'::kotoba_vocabulary_type,1 FROM topic
	UNION ALL SELECT $4::uuid,id,'火','ひ','[]'::jsonb,'hi','api','火です。','Api.','noun',2 FROM topic`, user, topic, word, lockedWord); err != nil {
		t.Fatal(err)
	}
	list[0].Items[0].SourceID = source
	list = append(list, model.LessonActivity{Kind: "kotoba", Title: "Kosakata", Mode: "custom", Published: true, Minutes: &two, Items: []model.PracticeItem{{SourceType: "vocabulary", SourceID: word}}},
		model.LessonActivity{Kind: "speaking", Title: "Suara", Mode: "custom", Published: true, Minutes: &two, Items: []model.PracticeItem{{SourceType: "kotoba", SourceID: word, Key: "word:" + word.String()}}})
	if err := r.save(ctx, parent, list); err != nil {
		t.Fatal(err)
	}
	p, err = learningaccess.Load(ctx, pool, user)
	if err != nil || p.Count(topic) != 1 || !p.Allows("vocabulary", word) || p.Allows("vocabulary", lockedWord) || !p.Phrase("kotoba", "word:"+word.String()) || p.Phrase("kotoba", "example:"+word.String()) {
		t.Fatalf("partial access: %v", err)
	}
	other, err := learningaccess.Load(ctx, pool, uuid.New())
	if err != nil || other.Allows("vocabulary", word) {
		t.Fatalf("another user's grants: %v", err)
	}
	var practiceID, itemID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT activity_id,activity_item_id FROM published_learning_items WHERE activity_type='kotoba' AND lesson_id=$1`, lesson).Scan(&practiceID, &itemID); err != nil {
		t.Fatal(err)
	}
	practice := "learning-activities/" + practiceID.String()
	check("POST", practice+"/study/"+lockedWord.String(), 404, "tersedia")
	for range 2 {
		check("POST", practice+"/study/"+itemID.String(), 200, `"completed":true`)
	}
	check("POST", practice+"/srs", 200, `"added":1`)
	app.Get("/api/v1/srs/test", func(c fiber.Ctx) error {
		repo := srs.NewRepository(pool)
		ctx := c.Context()
		if err := repo.EnrollTopic(ctx, user, topic); err != nil {
			return err
		}
		now := time.Now()
		summary, err := repo.GetSummary(ctx, user, now, now.Add(time.Hour), 10)
		if err != nil {
			return err
		}
		cards, err := repo.GetSessionCards(ctx, user, now.Add(time.Hour), 10, 10)
		if err != nil {
			return err
		}
		return c.JSON(fiber.Map{"total": summary.TotalCards, "session": len(cards)})
	})
	check("GET", "srs/test", 200, `"session":2`)
	var cards int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM srs_cards WHERE user_id=$1`, user).Scan(&cards); err != nil || cards != 2 {
		t.Fatalf("partial topic enrollment %d %v", cards, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO learning_activity_logs(user_id,origin,record_id,kind,title,metadata,occurred_at)
		VALUES($1,'speaking_result',gen_random_uuid(),'speaking_assessed','水',jsonb_build_object('source_type','kotoba','item_key',$2::text),now())`, user, "word:"+word.String()); err != nil {
		t.Fatal(err)
	}
	last, err = r.path(ctx, svc, user, uuid.Nil)
	if err != nil || len(last.Units) == 0 || len(last.Units[0].Activities) != 3 || last.Units[0].Activities[2].Status != "completed" {
		t.Fatalf("shadowing completion %+v: %v", last, err)
	}
	var xpEvents int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM activity_events WHERE user_id=$1`, user).Scan(&xpEvents); err != nil || xpEvents != 0 {
		t.Fatalf("unexpected XP: %d %v", xpEvents, err)
	}
	if err := r.save(ctx, parent, []model.LessonActivity{}); err != nil {
		t.Fatal(err)
	}
	check("GET", "grammar/test", 403, "prasyarat")
	check("GET", practice, 404, "tersedia")
	for _, expected := range []int{3, 0} {
		var n int
		if err := pool.QueryRow(ctx, `SELECT preserve_learning_access(now())`).Scan(&n); err != nil || n != expected {
			t.Fatalf("legacy access %d: %v", n, err)
		}
	}
	check("GET", "grammar/test", 200, "allowed")
	check("GET", "learning-path/library", 200, `"kotoba":{"studied":1,"available":1}`)
	check("GET", "srs/test", 200, `"total":2`)
	if _, err := pool.Exec(ctx, `UPDATE kotoba_topics SET is_visible=false WHERE id=$1`, topic); err != nil {
		t.Fatal(err)
	}
	p, err = learningaccess.Load(ctx, pool, user)
	if err != nil || p.Allows("vocabulary", word) || p.Phrase("kotoba", "word:"+word.String()) {
		t.Fatalf("hidden legacy item: %v", err)
	}
	check("GET", "admin/modules/"+module.String()+"/activities/search?kind=grammar", 200, "です")
	moduleParent := activityParent{id: module, module: true}
	moduleList := []model.LessonActivity{{Kind: "grammar", Title: "Rangkuman", Minutes: &three, Mode: "custom", Published: true, Items: []model.PracticeItem{{SourceID: source, SourceType: "grammar"}}}}
	for _, fixture := range []struct{ kind, query string }{
		{"kanji", `INSERT INTO kanji(character,level_id,order_index,meanings_id,onyomi,kunyomi,stroke_count,radical_id,is_published)
			SELECT '水',id,1,ARRAY['air'],ARRAY['スイ'],ARRAY['みず'],4,85,true FROM levels WHERE code='N5' RETURNING id`},
		{"reading", `INSERT INTO readings(title,level_id,body_raw,is_published)
			SELECT 'Bacaan',id,'おはよう',true FROM levels WHERE code='N5' RETURNING id`},
		{"listening", `INSERT INTO listening_sets(title,level_id,item_type,is_published)
			SELECT 'Simak',id,'kadai',true FROM levels WHERE code='N5' RETURNING id`},
	} {
		var item uuid.UUID
		if err := pool.QueryRow(ctx, fixture.query).Scan(&item); err != nil {
			t.Fatal(err)
		}
		moduleList = append(moduleList, model.LessonActivity{Kind: fixture.kind, Title: fixture.kind, Minutes: &three, Mode: "custom", Published: true, Items: []model.PracticeItem{{SourceID: item, SourceType: fixture.kind}}})
	}
	if err := r.save(ctx, moduleParent, moduleList); err != nil {
		t.Fatal(err)
	}
	events := []string{"kanji_practiced", "reading_completed", "listening_submitted"}
	record := func(event string, item uuid.UUID) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO learning_activity_logs(user_id,origin,record_id,kind,source_id,title,occurred_at) VALUES($1,'fixture',gen_random_uuid(),$2,$3,$2,now())`, user, event, item); err != nil {
			t.Fatal(err)
		}
	}
	// Off-path practice must not complete activities still awaiting the exam.
	for i, event := range events {
		record(event, moduleList[i+1].Items[0].SourceID)
	}
	check("GET", "admin/modules/"+module.String()+"/activities", 200, "Rangkuman")
	var moduleActivity uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM lesson_activities WHERE module_id=$1 AND activity_type='grammar'`, module).Scan(&moduleActivity); err != nil {
		t.Fatal(err)
	}
	moduleBase := "learning-activities/" + moduleActivity.String()
	check("GET", moduleBase, 404, "tersedia")
	check("POST", moduleBase+"/srs", 403, "SRS")
	p, err = learningaccess.Load(ctx, pool, user)
	if err != nil || p.Allows("kanji", moduleList[1].Items[0].SourceID) {
		t.Fatalf("pre-exam kanji grant: %v", err)
	}
	questions := question.NewRepository(pool)
	for _, answer := range []uuid.UUID{wrong, correct} {
		attempt, err := questions.StartAttempt(ctx, exam, user)
		if err != nil {
			t.Fatal(err)
		}
		result, err := questions.SubmitAttempt(ctx, exam, attempt.ID, user, question.SubmitAttemptRequest{
			Answers: []question.SubmitAnswerRequest{{QuestionID: prompt, SelectedOptionID: &answer}},
		})
		if err != nil || result.IsPassed != (answer == correct) {
			t.Fatalf("exam: %+v %v", result, err)
		}
		if answer == wrong {
			check("GET", moduleBase, 404, "tersedia")
		}
	}
	check("GET", moduleBase, 200, "Rangkuman")
	check("POST", moduleBase+"/srs", 200, `"added":0`)
	check("GET", "learning-path", 200, `"type":"module_completed"`)
	last, err = r.path(ctx, svc, user, uuid.Nil)
	if err != nil || last.Summary.Completed != 0 || last.Summary.Unlocked != 4 {
		t.Fatalf("unexpected completion before exam: %+v %v", last, err)
	}
	p, err = learningaccess.Load(ctx, pool, user)
	if err != nil {
		t.Fatal(err)
	}
	for i, event := range events {
		item := moduleList[i+1].Items[0]
		if !p.Allows(item.SourceType, item.SourceID) {
			t.Fatalf("post-exam %s grant missing", item.SourceType)
		}
		record(event, item.SourceID)
	}
	last, err = r.path(ctx, svc, user, uuid.Nil)
	if err != nil || last.Summary.Completed != 3 || last.Summary.Unlocked != 4 {
		t.Fatalf("module practice progress: %+v %v", last, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE question_sets SET is_published=false WHERE id=$1`, exam); err != nil {
		t.Fatal(err)
	}
	if response, err := svc.UpsertLessonProgress(ctx, lesson, legacyUser, finish); err != nil || response.Data.ModuleStatus != model.StatusCompleted {
		t.Fatalf("module without exam: %+v %v", response, err)
	}
	if _, err := r.detail(ctx, legacyUser, moduleActivity); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM lesson_activities WHERE module_id=$1`, module); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE lesson_activities SET estimated_minutes=3 WHERE id=$1`, oldID); err != nil {
		t.Fatal(err)
	}
	testdb.Migrate(t, pool, 47, "down")
	testdb.Migrate(t, pool, 46, "down")
	testdb.Migrate(t, pool, 45, "down")
	testdb.Migrate(t, pool, 44, "down")
}
