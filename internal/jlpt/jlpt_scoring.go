package jlpt

import (
	"math"
	"time"
)

type ScoreableItem struct {
	Section        Section
	PointsPossible float64
	PointsEarned   float64
	IsCorrect      bool
}

// ComputeEstimatedScore calculates official-scale linear estimates per scored section
// and evaluates both the overall passing mark and per-section minimum passing marks.
func ComputeEstimatedScore(
	level string,
	items []ScoreableItem,
	attemptNumber int,
	isFirstAttempt bool,
	submittedAt time.Time,
) AttemptResultSummary {
	bp, ok := BlueprintForLevel(level)
	if !ok {
		return AttemptResultSummary{
			IsEstimate:     true,
			MaxTotalScore:  180,
			IsFirstAttempt: isFirstAttempt,
			AttemptNumber:  attemptNumber,
			SubmittedAt:    submittedAt,
			SectionScores:  []ScoredSectionResult{},
		}
	}

	type acc struct {
		earned   float64
		possible float64
		correct  int
		total    int
	}
	bySection := make(map[ScoredSectionCode]*acc, len(bp.ScoredSections))
	for _, sc := range bp.ScoredSections {
		bySection[sc.SectionCode] = &acc{}
	}

	sectionToScored := make(map[Section]ScoredSectionCode, 4)
	for _, sc := range bp.ScoredSections {
		for _, s := range sc.Sections {
			sectionToScored[s] = sc.SectionCode
		}
	}

	totalQuestions := 0
	totalCorrect := 0
	for _, item := range items {
		totalQuestions++
		if item.IsCorrect {
			totalCorrect++
		}
		code, exists := sectionToScored[item.Section]
		if !exists {
			continue
		}
		a := bySection[code]
		a.total++
		a.possible += item.PointsPossible
		if item.IsCorrect {
			a.correct++
			a.earned += item.PointsEarned
		}
	}

	results := make([]ScoredSectionResult, 0, len(bp.ScoredSections))
	totalScaled := 0
	allSectionsPassed := true

	for _, sc := range bp.ScoredSections {
		a := bySection[sc.SectionCode]
		scaled := 0
		if a.possible > 0 {
			ratio := a.earned / a.possible
			if ratio < 0 {
				ratio = 0
			}
			if ratio > 1 {
				ratio = 1
			}
			scaled = int(math.Round(ratio * float64(sc.MaxScore)))
			if scaled > sc.MaxScore {
				scaled = sc.MaxScore
			}
		}
		passedMin := scaled >= sc.MinPassScore
		if !passedMin {
			allSectionsPassed = false
		}
		totalScaled += scaled
		results = append(results, ScoredSectionResult{
			SectionCode:    sc.SectionCode,
			Title:          sc.Title,
			RawEarned:      math.Round(a.earned*100) / 100,
			RawPossible:    math.Round(a.possible*100) / 100,
			ScaledScore:    scaled,
			MaxScore:       sc.MaxScore,
			MinPassScore:   sc.MinPassScore,
			PassedMin:      passedMin,
			CorrectCount:   a.correct,
			TotalQuestions: a.total,
		})
	}

	passedTotal := totalScaled >= bp.TotalPassMark
	return AttemptResultSummary{
		IsEstimate:          true,
		EstimatedTotalScore: totalScaled,
		MaxTotalScore:       bp.MaxTotalScore,
		TotalPassMark:       bp.TotalPassMark,
		EstimatedPassed:     passedTotal && allSectionsPassed,
		PassedTotal:         passedTotal,
		AllSectionsPassed:   allSectionsPassed,
		SectionScores:       results,
		TotalQuestions:      totalQuestions,
		CorrectCount:        totalCorrect,
		IsFirstAttempt:      isFirstAttempt,
		AttemptNumber:       attemptNumber,
		SubmittedAt:         submittedAt,
	}
}
