package services

import (
	"context"

	"tomato/repositories"
)

type SearchQuery struct {
	City     string
	Query    string
	Category string
	Lat      *float64
	Lng      *float64
	Limit    int
	Offset   int
}

type RestaurantSearchAlgorithm interface {
	Search(ctx context.Context, q SearchQuery, candidates []repositories.Restaurant) ([]repositories.Restaurant, error)
}

type RestaurantSearchService struct {
	repo      *repositories.MarketplaceRepository
	algorithm RestaurantSearchAlgorithm
}

func NewRestaurantSearchService(repo *repositories.MarketplaceRepository) *RestaurantSearchService {
	return &RestaurantSearchService{
		repo:      repo,
		algorithm: &passthroughSearchAlgorithm{},
	}
}

func (s *RestaurantSearchService) SetAlgorithm(algo RestaurantSearchAlgorithm) {
	if algo != nil {
		s.algorithm = algo
	}
}

func (s *RestaurantSearchService) Search(ctx context.Context, q SearchQuery) ([]repositories.Restaurant, error) {
	restaurants, err := s.repo.ListRestaurants(ctx, q.City)
	if err != nil {
		return nil, err
	}
	if s.algorithm == nil {
		return restaurants, nil
	}
	return s.algorithm.Search(ctx, q, restaurants)
}

type passthroughSearchAlgorithm struct{}

func (p *passthroughSearchAlgorithm) Search(ctx context.Context, q SearchQuery, candidates []repositories.Restaurant) ([]repositories.Restaurant, error) {
	if q.Offset >= len(candidates) && len(candidates) > 0 {
		return []repositories.Restaurant{}, nil
	}
	start := q.Offset
	if start < 0 {
		start = 0
	}
	end := len(candidates)
	if q.Limit > 0 && start+q.Limit < end {
		end = start + q.Limit
	}
	return candidates[start:end], nil
}
