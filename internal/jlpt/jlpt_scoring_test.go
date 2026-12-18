package jlpt

import (
	"testing"
	"time"
)

func TestOfficialBlueprintsMatchJLPTJP(t *testing.T) {
	cases := []struct {
		level          string
		totalMin       int
		passMark       int
		timedCount     int
		scoredCount    int
		firstSession   TimedSessionCode
		firstScoredMax int
		firstScoredMin int
	}{
		{"N5", 90, 80, 3, 2, TimedSessionMojiGoi, 120, 38},
		{"N4", 115, 90, 3, 2, TimedSessionMojiGoi, 120, 38},
		{"N3", 140, 95, 3, 3, TimedSessionMojiGoi, 60, 19},
		{"N2", 155, 90, 2, 3, TimedSessionGengoDokkai, 60, 19},
		{"N1", 165, 100, 2, 3, TimedSessionGengoDokkai, 60, 19},
	}

	for _, tc := range cases {
		bp, ok := BlueprintForLevel(tc.level)
		if !ok {
			t.Fatalf("missing blueprint for %s", tc.level)
		}
		if bp.TotalDurationMinutes != tc.totalMin {
			t.Errorf("%s total duration: got %d want %d", tc.level, bp.TotalDurationMinutes, tc.totalMin)
		}
		if bp.TotalPassMark != tc.passMark {
			t.Errorf("%s total pass mark: got %d want %d", tc.level, bp.TotalPassMark, tc.passMark)
		}
		if len(bp.TimedSessions) != tc.timedCount {
			t.Errorf("%s timed sessions: got %d want %d", tc.level, len(bp.TimedSessions), tc.timedCount)
		}
		if len(bp.ScoredSections) != tc.scoredCount {
			t.Errorf("%s scored sections: got %d want %d", tc.level, len(bp.ScoredSections), tc.scoredCount)
		}
		if bp.TimedSessions[0].SessionCode != tc.firstSession {
			t.Errorf("%s first timed session: got %s want %s", tc.level, bp.TimedSessions[0].SessionCode, tc.firstSession)
		}
		if bp.ScoredSections[0].MaxScore != tc.firstScoredMax || bp.ScoredSections[0].MinPassScore != tc.firstScoredMin {
			t.Errorf("%s first scored section: got %d/%d want %d/%d",
				tc.level, bp.ScoredSections[0].MaxScore, bp.ScoredSections[0].MinPassScore, tc.firstScoredMax, tc.firstScoredMin)
		}
	}
}

func TestComputeEstimatedScore_N5CombinedGengoDokkaiAndChoukai(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	// High total (120/180 >= 80) but Choukai 0/60 (< 19) -> MUST FAIL due to section minimum!
	items := []ScoreableItem{
		{Section: SectionMojiGoi, PointsPossible: 2, PointsEarned: 2, IsCorrect: true},
		{Section: SectionBunpou, PointsPossible: 2, PointsEarned: 2, IsCorrect: true},
		{Section: SectionDokkai, PointsPossible: 2, PointsEarned: 2, IsCorrect: true},
		{Section: SectionChoukai, PointsPossible: 2, PointsEarned: 0, IsCorrect: false},
	}
	res := ComputeEstimatedScore("N5", items, 1, true, now)
	if !res.IsEstimate {
		t.Fatalf("expected IsEstimate=true")
	}
	if res.EstimatedTotalScore != 120 {
		t.Fatalf("expected total 120, got %d", res.EstimatedTotalScore)
	}
	if !res.PassedTotal {
		t.Fatalf("expected PassedTotal=true")
	}
	if res.AllSectionsPassed {
		t.Fatalf("expected AllSectionsPassed=false because Choukai is 0 < 19")
	}
	if res.EstimatedPassed {
		t.Fatalf("expected EstimatedPassed=false when sectional minimum fails")
	}
	if !res.IsFirstAttempt || res.AttemptNumber != 1 {
		t.Fatalf("unexpected attempt metadata: %+v", res)
	}
}

func TestComputeEstimatedScore_N3ThreeScoredSectionsAndPass(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	// N3: 3 scored sections (gengo 60, dokkai 60, choukai 60), total pass 95, min 19 each
	// Weighted: gengo 3/4 (45), dokkai 2/3 (40), choukai 1/2 (30) -> total 115 >= 95, all >= 19 -> PASS
	items := []ScoreableItem{
		{Section: SectionMojiGoi, PointsPossible: 2, PointsEarned: 2, IsCorrect: true},
		{Section: SectionBunpou, PointsPossible: 2, PointsEarned: 1, IsCorrect: true},
		{Section: SectionDokkai, PointsPossible: 3, PointsEarned: 2, IsCorrect: true},
		{Section: SectionChoukai, PointsPossible: 2, PointsEarned: 1, IsCorrect: true},
	}
	res := ComputeEstimatedScore("N3", items, 2, false, now)
	if len(res.SectionScores) != 3 {
		t.Fatalf("expected 3 scored sections for N3, got %d", len(res.SectionScores))
	}
	if res.EstimatedTotalScore != 115 {
		t.Fatalf("expected total 115 (45+40+30), got %d (%+v)", res.EstimatedTotalScore, res.SectionScores)
	}
	if !res.EstimatedPassed || !res.PassedTotal || !res.AllSectionsPassed {
		t.Fatalf("expected N3 pass, got %+v", res)
	}
	if res.IsFirstAttempt || res.AttemptNumber != 2 {
		t.Fatalf("expected repeat attempt #2, got %+v", res)
	}
}

func TestComputeEstimatedScore_FailsTotalEvenIfAllSectionsPassMin(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	// N1: pass mark 100, min 19 each. Score 30+30+30 = 90 (< 100) even though all sections >= 19 -> FAIL
	items := []ScoreableItem{
		{Section: SectionMojiGoi, PointsPossible: 2, PointsEarned: 1, IsCorrect: true},
		{Section: SectionDokkai, PointsPossible: 2, PointsEarned: 1, IsCorrect: true},
		{Section: SectionChoukai, PointsPossible: 2, PointsEarned: 1, IsCorrect: true},
	}
	res := ComputeEstimatedScore("N1", items, 1, true, now)
	if res.EstimatedTotalScore != 90 {
		t.Fatalf("expected 90, got %d", res.EstimatedTotalScore)
	}
	if !res.AllSectionsPassed {
		t.Fatalf("expected all sections >= 19 to pass min")
	}
	if res.PassedTotal || res.EstimatedPassed {
		t.Fatalf("expected fail on total pass mark (90 < 100)")
	}
}

func TestMondaiValidationAndOptionCounts(t *testing.T) {
	if !IsMondaiValidForLevelAndSection(MondaiGokeisei, "N2", SectionMojiGoi) {
		t.Error("gokeisei should be valid for N2 moji_goi")
	}
	if IsMondaiValidForLevelAndSection(MondaiGokeisei, "N5", SectionMojiGoi) {
		t.Error("gokeisei should NOT be valid for N5")
	}
	if ExpectedOptionCount(MondaiSokujiOutou) != 3 {
		t.Error("sokuji_outou must require 3 options")
	}
	if ExpectedOptionCount(MondaiKadaiRikai) != 4 {
		t.Error("kadai_rikai must require 4 options")
	}
}
