package achievement

import (
	"context"
	"slices"

	"github.com/google/uuid"
)

type Service struct{ repo Repository }

func NewService(repo Repository) *Service { return &Service{repo: repo} }

func (s *Service) list(ctx context.Context, user uuid.UUID) ([]Achievement, error) {
	var historical bool
	if err := s.repo.q.QueryRow(ctx, "SELECT coalesce((SELECT historical FROM achievement_refresh_queue WHERE user_id=$1),false)", user).Scan(&historical); err != nil {
		return nil, err
	}
	return s.evaluate(ctx, user, historical)
}

func (s *Service) evaluate(ctx context.Context, user uuid.UUID, historical bool) ([]Achievement, error) {
	values, err := s.repo.metrics(ctx, user)
	if err != nil {
		return nil, err
	}
	definitions, err := s.repo.definitions(ctx)
	if err != nil {
		return nil, err
	}
	codes, tiers := []string{}, []int32{}
	for _, d := range definitions {
		for i, target := range d.targets {
			if values[d.code] >= target {
				codes = append(codes, d.code)
				tiers = append(tiers, int32(i+1))
			}
		}
	}
	if len(codes) > 0 {
		if err := s.repo.award(ctx, user, codes, tiers, historical); err != nil {
			return nil, err
		}
	}
	awards, err := s.repo.awards(ctx, user)
	if err != nil {
		return nil, err
	}
	showcase, err := s.repo.showcase(ctx, user)
	if err != nil {
		return nil, err
	}

	result := make([]Achievement, 0, len(catalog))
	for _, d := range definitions {
		earned := awards[d.code]
		if earned == nil {
			earned = []Award{}
		}
		result = append(result, Achievement{
			Code: d.code, Name: d.name, Category: d.category, Icon: d.icon, Description: d.description,
			Targets: d.targets, Value: values[d.code], Awards: earned, Featured: slices.Contains(showcase, d.code),
			Available: d.code != "reading_expert" && d.code != "speaking_star",
		})
	}
	return result, nil
}
