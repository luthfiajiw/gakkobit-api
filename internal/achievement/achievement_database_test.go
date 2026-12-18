package achievement

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/testdb"
)

func TestAchievementAwardAndShowcaseDatabase(t *testing.T) {
	pool := testdb.New(t, 40)
	ctx := context.Background()
	user := uuid.New()
	if _, err := pool.Exec(ctx, "INSERT INTO users(id,email,display_name) VALUES($1,'badge@example.test','Learner')", user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
        INSERT INTO activity_events(user_id,kind,xp,local_day,idempotency_key) VALUES($1,'lesson_complete',5000,current_date,'test')
    `, user); err != nil {
		t.Fatal(err)
	}
	svc := NewService(NewRepository(pool))
	for range 2 {
		items, err := svc.list(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Code == "xp_collector" && (item.Value != 5000 || len(item.Awards) != 2 || item.Awards[1].Tier != 2) {
				t.Fatalf("unexpected award: %+v", item)
			}
		}
	}
	saved, err := svc.repo.saveShowcase(ctx, user, []string{"xp_collector"})
	if err != nil || !saved {
		t.Fatalf("owned badge failed: %v %v", saved, err)
	}
	saved, err = svc.repo.saveShowcase(ctx, user, []string{"shogun"})
	if err != nil || saved {
		t.Fatalf("unearned badge showcased: %v %v", saved, err)
	}
	if err := svc.repo.updateTargets(ctx, user, "xp_collector", []int64{100, 200, 300, 400}, "Test"); err != nil {
		t.Fatal(err)
	}
	items, err := svc.list(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Code == "xp_collector" && (!item.Featured || len(item.Awards) != 4) {
			t.Fatalf("override failed: %+v", item)
		}
	}
}
