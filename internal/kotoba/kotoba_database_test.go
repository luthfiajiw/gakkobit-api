package kotoba

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func inputFromTopic(t Topic) TopicInput {
	in := TopicInput{Title: t.Title, Level: t.Level, Category: t.Category, Description: t.Description, OrderIndex: t.OrderIndex, IsActive: *t.IsActive, IsVisible: *t.IsVisible, CoverMediaID: *t.CoverMediaID, Version: *t.Version}
	for _, w := range t.Vocabulary {
		id := w.ID
		in.Vocabulary = append(in.Vocabulary, VocabularyInput{ID: &id, WordFields: w.WordFields})
	}
	return in
}
func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}
func countSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestKotobaMigrationDatabase(t *testing.T) {
	pool := testdb.New(t, 13)
	execSQL(t, pool, `INSERT INTO levels(code,name,order_index) VALUES('N5','Existing N5',0),('CUSTOM','Existing level',1)`)
	testdb.Migrate(t, pool, 14, "up")
	if n := countSQL(t, pool, `SELECT count(*) FROM levels WHERE code IN ('N5','N4','N3','N2','N1')`); n != 5 {
		t.Fatalf("missing JLPT seeds: %d", n)
	}
	if n := countSQL(t, pool, `SELECT count(*) FROM levels WHERE code='N5' AND name='Existing N5' AND order_index=0`); n != 1 {
		t.Fatal("seed changed existing shared level")
	}
	testdb.Migrate(t, pool, 14, "down")
	if n := countSQL(t, pool, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('kotoba_topics','kotoba_vocabularies','kotoba_media')`); n != 0 {
		t.Fatal("down migration left tables")
	}
	testdb.Migrate(t, pool, 14, "up")
	if n := countSQL(t, pool, `SELECT count(*) FROM levels`); n != 6 {
		t.Fatal("reapplying seed duplicated levels")
	}
}

func TestKotobaVocabularyTypeMigrationDatabase(t *testing.T) {
	pool := testdb.New(t, 14)
	user, cover, topic := uuid.New(), uuid.New(), uuid.New()
	execSQL(t, pool, `INSERT INTO users(id,email,display_name,role) VALUES($1,'kotoba-type@example.test','Kotoba Admin','Admin')`, user)
	execSQL(t, pool, `INSERT INTO kotoba_media(id,kind,bucket,object_path,mime_type,size_bytes,uploaded_by,status)
		VALUES($1,'cover','covers','type.png','image/png',1,$2,'ready')`, cover, user)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id,level_id,title,category,description,order_index,cover_media_id)
		VALUES($1,(SELECT id FROM levels WHERE code='N5'),'Tipe','Dasar','Tipe kata',1,$2)`, topic, cover)
	insertWord := func(order int, typ string) {
		t.Helper()
		execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id,topic_id,kanji,hiragana,furigana,romaji,translation,example_japanese,example_indonesian,type,order_index)
			VALUES($1,$2,'語','ご','[]','go','kata','語。','Kata.',$3,$4)`, uuid.New(), topic, typ, order)
	}
	for i, legacy := range []string{"Kata Benda", "Kata Kerja", "Kata Sifat", "Lainnya"} {
		insertWord(i+1, legacy)
	}
	testdb.Migrate(t, pool, 15, "up")
	if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_vocabularies WHERE topic_id=$1 AND
		((order_index=1 AND type='noun') OR (order_index=2 AND type='verb') OR (order_index=3 AND type='adjective') OR (order_index=4 AND type='other'))`, topic); n != 4 {
		t.Fatalf("legacy labels converted incorrectly: %d", n)
	}
	if n := countSQL(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='kotoba_vocabularies'
		AND column_name='type' AND udt_name='kotoba_vocabulary_type' AND column_default LIKE '''other''%'`); n != 1 {
		t.Fatal("type column is not the enum with default 'other'")
	}
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id,topic_id,kanji,hiragana,furigana,romaji,translation,example_japanese,example_indonesian,order_index)
		VALUES($1,$2,'語','ご','[]','go','kata','語。','Kata.',5)`, uuid.New(), topic)
	if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_vocabularies WHERE order_index=5 AND type='other'`); n != 1 {
		t.Fatal("missing type did not default to other")
	}
	if _, err := pool.Exec(context.Background(), `UPDATE kotoba_vocabularies SET type='Kata Benda' WHERE order_index=5`); err == nil {
		t.Fatal("legacy label accepted by enum")
	}
	execSQL(t, pool, `UPDATE kotoba_vocabularies SET type='counter' WHERE order_index=5`)
	testdb.Migrate(t, pool, 15, "down")
	if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_vocabularies WHERE
		(order_index=1 AND type='Kata Benda') OR (order_index=2 AND type='Kata Kerja') OR (order_index=3 AND type='Kata Sifat') OR (order_index IN (4,5) AND type='Lainnya')`); n != 5 {
		t.Fatalf("down migration restored labels incorrectly: %d", n)
	}
	testdb.Migrate(t, pool, 15, "up")
}

func TestKotobaDropAudioMigrationDatabase(t *testing.T) {
	pool := testdb.New(t, 23)
	user, cover, audio, topic, word := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	execSQL(t, pool, `INSERT INTO users(id,email,display_name,role) VALUES($1,'drop-audio@example.test','Admin','Admin')`, user)
	execSQL(t, pool, `INSERT INTO kotoba_media(id,kind,bucket,object_path,mime_type,size_bytes,uploaded_by,status)
		VALUES
		($1,'cover','covers','c.png','image/png',10,$3,'ready'),
		($2,'audio','audio','a.mp3','audio/mpeg',10,$3,'ready')`, cover, audio, user)
	execSQL(t, pool, `INSERT INTO kotoba_topics(id,level_id,title,category,description,order_index,cover_media_id)
		VALUES($1,(SELECT id FROM levels WHERE code='N5'),'Audio Drop','Dasar','Desc',1,$2)`, topic, cover)
	execSQL(t, pool, `INSERT INTO kotoba_vocabularies(id,topic_id,kanji,hiragana,furigana,romaji,translation,example_japanese,example_indonesian,type,order_index,audio_media_id)
		VALUES($1,$2,'語','ご','[]','go','kata','語。','Kata.','noun',1,$3)`, word, topic, audio)

	testdb.Migrate(t, pool, 24, "up")
	if n := countSQL(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='kotoba_vocabularies' AND column_name='audio_media_id'`); n != 0 {
		t.Fatal("audio_media_id column was not dropped")
	}
	if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE kind='audio'`); n != 0 {
		t.Fatal("audio rows were not deleted from kotoba_media")
	}
	if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE id=$1 AND kind='cover'`, cover); n != 1 {
		t.Fatal("cover row should be preserved")
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO kotoba_media(id,kind,bucket,object_path,mime_type,size_bytes,uploaded_by,status)
		VALUES($1,'audio','audio','b.mp3','audio/mpeg',10,$2,'ready')`, uuid.New(), user); err == nil {
		t.Fatal("audio kind should be rejected after migration 24 up")
	}

	testdb.Migrate(t, pool, 24, "down")
	if n := countSQL(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='kotoba_vocabularies' AND column_name='audio_media_id'`); n != 1 {
		t.Fatal("audio_media_id column was not restored by down migration")
	}
	execSQL(t, pool, `INSERT INTO kotoba_media(id,kind,bucket,object_path,mime_type,size_bytes,uploaded_by,status)
		VALUES($1,'audio','audio','restored.mp3','audio/mpeg',10,$2,'ready')`, audio, user)

	testdb.Migrate(t, pool, 24, "up")
	if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE kind='audio'`); n != 0 {
		t.Fatal("reapplying migration 24 up did not drop audio rows")
	}
}

func TestKotobaDatabase(t *testing.T) {
	pool := testdb.New(t, 24)
	ctx := context.Background()
	user := uuid.New()
	execSQL(t, pool, `INSERT INTO users(id,email,display_name,role) VALUES($1,'kotoba@example.test','Kotoba Admin','Admin')`, user)
	repo := NewRepository(pool)
	storage := &memoryStorage{enabled: true}
	svc := NewService(db.NewTx(pool), repo, storage, "covers")
	uploadCover := func() Media {
		t.Helper()
		m, err := svc.Upload(ctx, user, "cover", "cover.png", "image/png", bytes.NewReader(pngFixture(t)))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	cover := uploadCover()
	in := validInput()
	in.CoverMediaID = cover.ID
	topic, err := svc.Save(ctx, uuid.Nil, in)
	if err != nil {
		t.Fatal(err)
	}
	if *topic.Version != 1 || topic.VocabularyCount != 1 || topic.CoverURL == "" {
		t.Fatalf("bad created topic: %+v", topic)
	}
	originalWord := topic.Vocabulary[0].ID

	t.Run("duplicate and reorder preserve IDs", func(t *testing.T) {
		in := inputFromTopic(topic)
		duplicate := in.Vocabulary[0]
		duplicate.ID = nil
		duplicate.Kanji = "教室"
		duplicate.Hiragana = "きょうしつ"
		duplicate.Furigana = nil
		in.Vocabulary = append([]VocabularyInput{duplicate}, in.Vocabulary...)
		updated, err := svc.Save(ctx, topic.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		if updated.VocabularyCount != 2 || updated.Vocabulary[1].ID != originalWord || updated.Vocabulary[0].ID == originalWord || updated.Vocabulary[0].OrderIndex != 1 {
			t.Fatal("word identity or order not preserved")
		}
		topic = updated
	})
	t.Run("invalid reference and foreign ID roll back", func(t *testing.T) {
		in := inputFromTopic(topic)
		in.Title = "Must not persist"
		badID := uuid.New()
		in.CoverMediaID = badID
		if _, err := svc.Save(ctx, topic.ID, in); err == nil {
			t.Fatal("unknown media accepted")
		}
		actual, err := svc.Detail(ctx, topic.ID, true)
		if err != nil || actual.Title != topic.Title || *actual.Version != *topic.Version {
			t.Fatal("failed save was not atomic")
		}
		in = inputFromTopic(topic)
		in.Vocabulary[0].ID = &badID
		if _, err := svc.Save(ctx, topic.ID, in); err == nil {
			t.Fatal("foreign vocabulary ID accepted")
		}
		pending := uploadCover()
		execSQL(t, pool, `UPDATE kotoba_media SET status='uploading' WHERE id=$1`, pending.ID)
		in = inputFromTopic(topic)
		in.CoverMediaID = pending.ID
		if _, err := svc.Save(ctx, topic.ID, in); err == nil {
			t.Fatal("pending cover accepted")
		}
	})
	t.Run("concurrent version conflict", func(t *testing.T) {
		start := make(chan struct{})
		results := make(chan error, 2)
		for i := range 2 {
			in := inputFromTopic(topic)
			if i == 0 {
				in.Title = "Concurrent A"
			} else {
				in.Title = "Concurrent B"
			}
			go func(in TopicInput) { <-start; _, err := svc.Save(ctx, topic.ID, in); results <- err }(in)
		}
		close(start)
		success, conflict := 0, 0
		for range 2 {
			err := <-results
			if err == nil {
				success++
			} else if errors.Is(err, ErrConflict) {
				conflict++
			} else {
				t.Fatal(err)
			}
		}
		if success != 1 || conflict != 1 {
			t.Fatalf("success=%d conflict=%d", success, conflict)
		}
		topic, err = svc.Detail(ctx, topic.ID, true)
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("database failure rolls back the entire form", func(t *testing.T) {
		execSQL(t, pool, `CREATE FUNCTION kotoba_test_fail_word() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.romaji='fail-write' THEN RAISE EXCEPTION 'injected write failure'; END IF; RETURN NEW; END $$;
		CREATE TRIGGER kotoba_test_fail_word BEFORE INSERT ON kotoba_vocabularies FOR EACH ROW EXECUTE FUNCTION kotoba_test_fail_word()`)
		t.Cleanup(func() {
			execSQL(t, pool, `DROP TRIGGER kotoba_test_fail_word ON kotoba_vocabularies; DROP FUNCTION kotoba_test_fail_word()`)
		})
		in := inputFromTopic(topic)
		in.Title = "Must roll back"
		newWord := in.Vocabulary[0]
		newWord.ID = nil
		newWord.Romaji = "fail-write"
		in.Vocabulary = append(in.Vocabulary, newWord)
		if _, err := svc.Save(ctx, topic.ID, in); err == nil {
			t.Fatal("injected database failure was ignored")
		}
		actual, err := svc.Detail(ctx, topic.ID, true)
		if err != nil || actual.Title != topic.Title || *actual.Version != *topic.Version || actual.VocabularyCount != topic.VocabularyCount || actual.Vocabulary[0].ID != topic.Vocabulary[0].ID {
			t.Fatal("partial form persisted despite transaction rollback")
		}
	})
	t.Run("student visibility combinations and filters", func(t *testing.T) {
		for _, active := range []bool{false, true} {
			for _, visible := range []bool{false, true} {
				in := inputFromTopic(topic)
				in.IsActive, in.IsVisible = active, visible
				topic, err = svc.Save(ctx, topic.ID, in)
				if err != nil {
					t.Fatal(err)
				}
				list, err := svc.List(ctx, Filter{Level: "N5"}, false)
				if err != nil {
					t.Fatal(err)
				}
				want := 0
				if active && visible {
					want = 1
				}
				if len(list) != want {
					t.Fatalf("active=%v visible=%v: %d", active, visible, len(list))
				}
				detail, err := svc.Detail(ctx, topic.ID, false)
				if !active && !errors.Is(err, ErrNotFound) {
					t.Fatal("inactive topic accessible")
				}
				if active && (err != nil || detail.Version != nil || detail.CoverMediaID != nil) {
					t.Fatal("student projection/access incorrect")
				}
			}
		}
		for _, sort := range []string{"order", "title", "newest", "vocabulary"} {
			if _, err := svc.List(ctx, Filter{Sort: sort}, false); err != nil {
				t.Fatal(err)
			}
		}
		list, err := svc.List(ctx, Filter{Search: "Concurrent", Level: "N5", Status: "active"}, true)
		if err != nil || len(list) != 1 {
			t.Fatalf("admin filters: %v %d", err, len(list))
		}
		list, err = svc.List(ctx, Filter{Search: "does not exist"}, true)
		if err != nil || len(list) != 0 {
			t.Fatal("search filtering failed")
		}
	})
	t.Run("shared media retained after replacement and deletion", func(t *testing.T) {
		secondInput := validInput()
		secondInput.CoverMediaID = cover.ID
		second, err := svc.Save(ctx, uuid.Nil, secondInput)
		if err != nil {
			t.Fatal(err)
		}
		replacement := uploadCover()
		in := inputFromTopic(topic)
		in.CoverMediaID = replacement.ID
		in.Vocabulary = in.Vocabulary[:1]
		topic, err = svc.Save(ctx, topic.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		if topic.VocabularyCount != 1 {
			t.Fatal("removed word persisted")
		}
		if err := svc.Delete(ctx, topic.ID); err != nil {
			t.Fatal(err)
		}
		if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_vocabularies WHERE topic_id=$1`, topic.ID); n != 0 {
			t.Fatal("word cascade failed")
		}
		if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE id=$1 AND cleanup_after IS NULL`, cover.ID); n != 1 {
			t.Fatal("shared media incorrectly scheduled")
		}
		execSQL(t, pool, `UPDATE kotoba_media SET cleanup_after=now()-interval '1 second' WHERE cleanup_after IS NOT NULL`)
		if err := svc.Cleanup(ctx, time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE id=$1`, cover.ID); n != 1 {
			t.Fatal("shared files deleted")
		}
		if err := svc.Delete(ctx, second.ID); err != nil {
			t.Fatal(err)
		}
		if err := svc.Delete(ctx, second.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("repeat delete must return 404")
		}
	})
	t.Run("claim races reject reattachment and survive restart", func(t *testing.T) {
		execSQL(t, pool, `UPDATE kotoba_media SET cleanup_after=now()-interval '1 second'`)
		claim, err := repo.ClaimCleanup(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if claim.Status != "deleting" {
			t.Fatal("claim not persisted")
		}
		if _, err := repo.ClaimCleanup(ctx, time.Now()); err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		in := validInput()
		in.CoverMediaID = claim.ID
		if _, err := svc.Save(ctx, uuid.Nil, in); err == nil {
			t.Fatal("claimed media reattached")
		}
		if err := repo.RetryCleanup(ctx, claim.ID, time.Now().Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := NewService(db.NewTx(pool), NewRepository(pool), storage, "covers").Cleanup(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE id=$1`, claim.ID); n != 0 {
			t.Fatal("restart did not resume claim")
		}
	})
	t.Run("simultaneous cleanup claims are exclusive", func(t *testing.T) {
		m := uploadCover()
		execSQL(t, pool, `UPDATE kotoba_media SET cleanup_after=now()-interval '1 second' WHERE id=$1`, m.ID)
		// Remove leftover leases so only the new object is eligible.
		execSQL(t, pool, `UPDATE kotoba_media SET retry_after=now()+interval '1 hour' WHERE id<>$1`, m.ID)
		start := make(chan struct{})
		ids := make(chan uuid.UUID, 2)
		errs := make(chan error, 2)
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				claim, err := repo.ClaimCleanup(ctx, time.Now())
				ids <- claim.ID
				errs <- err
			}()
		}
		close(start)
		wg.Wait()
		claimed := 0
		for range 2 {
			if id := <-ids; id == m.ID {
				claimed++
			}
			if err := <-errs; err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
		}
		if claimed != 1 {
			t.Fatalf("media claimed %d times", claimed)
		}
	})
	t.Run("remote deletion failure persists retry state", func(t *testing.T) {
		m := uploadCover()
		execSQL(t, pool, `UPDATE kotoba_media SET cleanup_after=now()-interval '1 second' WHERE id=$1`, m.ID)
		execSQL(t, pool, `UPDATE kotoba_media SET retry_after=now()+interval '1 hour' WHERE id<>$1`, m.ID)
		storage.deleteErr = errors.New("temporary storage outage")
		if err := svc.Cleanup(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE id=$1 AND status='deleting' AND attempts=1 AND retry_after>now()`, m.ID); n != 1 {
			t.Fatal("retry state was not durable")
		}
		storage.deleteErr = nil
		if err := NewService(db.NewTx(pool), NewRepository(pool), storage, "covers").Cleanup(ctx, time.Now().Add(10*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if n := countSQL(t, pool, `SELECT count(*) FROM kotoba_media WHERE id=$1`, m.ID); n != 0 {
			t.Fatal("retry did not remove recovered object")
		}
	})
	t.Run("paginated total and out-of-range fallback", func(t *testing.T) {
		c := uploadCover()
		for i := range 2 {
			in := validInput()
			in.Title = "Paginated Topic " + string(rune('A'+i))
			in.OrderIndex = 100 + i
			in.CoverMediaID = c.ID
			if _, err := svc.Save(ctx, uuid.Nil, in); err != nil {
				t.Fatal(err)
			}
		}

		p1 := Filter{Sort: "order", Pagination: utils.PaginationParams{Paginated: true, Page: 1, Limit: 1}}
		pOut := Filter{Sort: "title", Pagination: utils.PaginationParams{Paginated: true, Page: 99, Limit: 10}}

		topics1, meta1, err := svc.ListPaginated(ctx, p1, true)
		if err != nil || len(topics1) != 1 || meta1.Total != 2 {
			t.Fatalf("kotoba p1 len=%d total=%d err=%v", len(topics1), meta1.Total, err)
		}
		topicsOut, metaOut, err := svc.ListPaginated(ctx, pOut, true)
		if err != nil || len(topicsOut) != 0 || metaOut.Total != 2 {
			t.Fatalf("kotoba out-of-range len=%d total=%d want=2 err=%v", len(topicsOut), metaOut.Total, err)
		}
		// Ensure student Sort="vocabulary" (positional ORDER BY 15) works with count(*) OVER().
		topicsStu, metaStu, err := svc.ListPaginated(ctx, Filter{Sort: "vocabulary", Pagination: utils.PaginationParams{Paginated: true, Page: 1, Limit: 1}}, false)
		if err != nil || len(topicsStu) != 1 || metaStu.Total != 2 {
			t.Fatalf("kotoba student vocabulary sort len=%d total=%d err=%v", len(topicsStu), metaStu.Total, err)
		}
	})
}
