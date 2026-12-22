package jlpt

import (
	"context"
	"testing"

	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
)

func TestPackageSuggestionsStayInDraftUntilSaved(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t, 43)
	svc := NewService(db.NewTx(pool), NewRepository(pool), nil, nil, nil, nil, "", "")
	pkg, err := svc.CreatePackage(ctx, CreatePackageInput{Level: "N5", Code: "ai-test", Title: "Paket AI", OrderIndex: 10})
	if err != nil {
		t.Fatal(err)
	}
	active, inactive := true, false
	in := QuestionInput{
		Level: "N5", Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi, Usage: UsageMock, IsActive: &active,
		PromptText: "駅の読み方は何ですか。", Options: []QuestionOptionInput{{Label: "えき"}, {Label: "みせ"}, {Label: "いえ"}, {Label: "えさ"}},
	}
	available, err := svc.CreateQuestion(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.IsActive = &inactive
	if _, err := svc.CreateQuestion(ctx, in); err != nil {
		t.Fatal(err)
	}
	in.IsActive, in.Usage = &active, UsagePlacement
	if _, err := svc.CreateQuestion(ctx, in); err != nil {
		t.Fatal(err)
	}
	in.Usage, in.Section, in.MondaiType = UsageMock, SectionChoukai, MondaiKadaiRikai
	if _, err := svc.CreateQuestion(ctx, in); err != nil {
		t.Fatal(err)
	}

	request := packageSuggestionInput{PerType: 1}
	for _, session := range pkg.Sessions {
		request.Sessions = append(request.Sessions, PackageSessionUpdateInput{SessionCode: session.SessionCode})
	}
	preview, err := svc.SuggestPackage(ctx, pkg.ID, request)
	if err != nil {
		t.Fatal(err)
	}
	for i, session := range preview.Sessions {
		for _, item := range session.Questions {
			if item.QuestionID != available.ID {
				t.Fatalf("suggested question cannot be used: %s", item.QuestionID)
			}
			request.Sessions[i].Questions = append(request.Sessions[i].Questions, PackageSessionQuestionInput{
				QuestionID: item.QuestionID, OrderIndex: item.OrderIndex, PointsWeight: item.PointsWeight,
			})
		}
	}
	if len(request.Sessions[0].Questions) != 1 || len(preview.Shortages) == 0 {
		t.Fatalf("expected one eligible question and shortages: %+v", preview)
	}
	unchanged, err := svc.GetAdminPackage(ctx, pkg.ID)
	if err != nil || unchanged.TotalQuestions != 0 {
		t.Fatalf("preview changed stored package: %+v, %v", unchanged, err)
	}
	saved, err := svc.UpdatePackage(ctx, pkg.ID, UpdatePackageInput{
		Title: pkg.Title, OrderIndex: pkg.OrderIndex, Version: pkg.Version, Sessions: request.Sessions,
	})
	if err != nil || saved.TotalQuestions != 1 || saved.IsPublished {
		t.Fatalf("could not save suggestions as an unpublished package: %+v, %v", saved, err)
	}
}
