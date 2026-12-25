package services

import (
	"context"
	"errors"
	"log"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"tomato/models"
	"tomato/repositories"
)

const dispatchQueueKey = "dispatch:queue"

type DispatchConfig struct {
	Workers         int
	OfferTTLSeconds int
	InitialRadiusKm float64
	MaxRadiusKm     float64
	BatchDetourMax  float64
	DefaultSpeedKmh float64
}

type DispatchService struct {
	redis    *redis.Client
	repo     *repositories.DispatchRepository
	location *LocationService
	hub      *TrackingHub
	cfg      DispatchConfig
}

type scoredCandidate struct {
	riderID    int64
	distRestKm float64
	distCustKm float64
	score      float64
	isBatched  bool
}

func NewDispatchService(rdb *redis.Client, repo *repositories.DispatchRepository, loc *LocationService, hub *TrackingHub, cfg DispatchConfig) *DispatchService {
	if cfg.Workers <= 0 {
		cfg.Workers = 4
	}
	if cfg.OfferTTLSeconds <= 0 {
		cfg.OfferTTLSeconds = 30
	}
	if cfg.InitialRadiusKm <= 0 {
		cfg.InitialRadiusKm = 5
	}
	if cfg.MaxRadiusKm <= cfg.InitialRadiusKm {
		cfg.MaxRadiusKm = 20
	}
	if cfg.BatchDetourMax <= 0 {
		cfg.BatchDetourMax = 3
	}
	if cfg.DefaultSpeedKmh <= 0 {
		cfg.DefaultSpeedKmh = 25
	}
	return &DispatchService{
		redis:    rdb,
		repo:     repo,
		location: loc,
		hub:      hub,
		cfg:      cfg,
	}
}

func (s *DispatchService) Start(ctx context.Context) {
	for i := 0; i < s.cfg.Workers; i++ {
		go s.runWorker(ctx, i+1)
	}
	go s.runTimeoutSweeper(ctx)
	go s.runOutboxPoller(ctx)
}

func (s *DispatchService) Enqueue(ctx context.Context, orderID int64) error {
	return s.redis.LPush(ctx, dispatchQueueKey, strconv.FormatInt(orderID, 10)).Err()
}

func (s *DispatchService) runWorker(ctx context.Context, workerID int) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		res, err := s.redis.BRPop(ctx, 2*time.Second, dispatchQueueKey).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) || errors.Is(err, context.Canceled) {
				continue
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}
		if len(res) < 2 {
			continue
		}
		orderID, err := strconv.ParseInt(res[1], 10, 64)
		if err != nil {
			continue
		}
		jobCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := s.ProcessOrder(jobCtx, orderID); err != nil {
			log.Printf("dispatch worker %d error for order %d: %v", workerID, orderID, err)
		}
		cancel()
	}
}

func (s *DispatchService) runTimeoutSweeper(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			expiredOrders, err := s.repo.ExpireTimedOutOffers(dbCtx)
			cancel()
			if err != nil {
				log.Printf("timeout sweeper error: %v", err)
				continue
			}
			for _, oid := range expiredOrders {
				_ = s.Enqueue(ctx, oid)
			}
		}
	}
}

func (s *DispatchService) runOutboxPoller(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ids, err := s.repo.ClaimDueDispatchJobs(dbCtx, 50)
			cancel()
			if err != nil {
				log.Printf("outbox poller error: %v", err)
				continue
			}
			for _, oid := range ids {
				_ = s.Enqueue(ctx, oid)
			}
		}
	}
}

func (s *DispatchService) ProcessOrder(ctx context.Context, orderID int64) error {
	orderCtx, err := s.repo.GetDispatchOrderContext(ctx, orderID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil
		}
		return err
	}
	if orderCtx.Status != models.OrderReady || orderCtx.AssignedRiderID != nil {
		return nil
	}

	hasPending, err := s.repo.HasActivePendingOffer(ctx, orderID)
	if err != nil {
		return err
	}
	if hasPending {
		return nil
	}

	job, err := s.repo.GetDispatchJob(ctx, orderID)
	radius := s.cfg.InitialRadiusKm
	if err == nil && job != nil && job.CurrentRadiusKm > radius {
		radius = job.CurrentRadiusKm
	}

	surge, err := s.repo.ComputeSurgeMultiplier(ctx)
	if err != nil {
		surge = 1.0
	}
	effectiveRadius := math.Min(radius*math.Max(1.0, surge*0.9), s.cfg.MaxRadiusKm)

	alreadyTried, err := s.repo.OfferedRiderIDs(ctx, orderID)
	if err != nil {
		return err
	}

	nearby, err := s.location.FindNearbyOnlineRiders(ctx, orderCtx.RestaurantLat, orderCtx.RestaurantLng, effectiveRadius, 100)
	if err != nil {
		return s.repo.RecordDispatchWait(ctx, orderID, math.Min(radius*1.5, s.cfg.MaxRadiusKm), surge, err.Error(), 2)
	}

	candidateIDs := make([]int64, 0, len(nearby))
	coordByID := make(map[int64]NearbyRider, len(nearby))
	for _, r := range nearby {
		if alreadyTried[r.RiderID] {
			continue
		}
		candidateIDs = append(candidateIDs, r.RiderID)
		coordByID[r.RiderID] = r
	}

	if len(candidateIDs) == 0 {
		nextRadius := math.Min(radius*1.5, s.cfg.MaxRadiusKm)
		if radius >= s.cfg.MaxRadiusKm && len(alreadyTried) > 0 {
			_ = s.repo.ClearExpiredOffersForRetry(ctx, orderID)
		}
		return s.repo.RecordDispatchWait(ctx, orderID, nextRadius, surge, "no available rider in radius", 2)
	}

	profiles, err := s.repo.EligibleRiderProfiles(ctx, candidateIDs)
	if err != nil {
		return err
	}
	pendingCounts, err := s.repo.PendingOfferCounts(ctx, candidateIDs)
	if err != nil {
		pendingCounts = map[int64]int{}
	}

	scored := make([]scoredCandidate, 0, len(profiles))
	for riderID, profile := range profiles {
		pending := pendingCounts[riderID]
		if profile.ActiveOrders+pending >= profile.Capacity {
			continue
		}
		coord := coordByID[riderID]
		distRest := models.HaversineKm(coord.Lat, coord.Lng, orderCtx.RestaurantLat, orderCtx.RestaurantLng)
		distCust := models.HaversineKm(coord.Lat, coord.Lng, orderCtx.DeliveryLat, orderCtx.DeliveryLng)
		score := (0.70 * distRest) + (0.30 * distCust) + (float64(pending) * 0.8)
		isBatched := false

		if profile.ActiveOrders > 0 {
			if profile.ActiveOrders >= profile.Capacity {
				continue
			}
			stops, sErr := s.repo.ActiveOrdersForRider(ctx, riderID)
			if sErr != nil || len(stops) == 0 {
				continue
			}
			detour := computeBatchDetourKm(coord.Lat, coord.Lng, orderCtx.RestaurantLat, orderCtx.RestaurantLng, orderCtx.DeliveryLat, orderCtx.DeliveryLng, stops[0])
			if detour > s.cfg.BatchDetourMax {
				continue
			}
			isBatched = true
			if detour <= 1.5 {
				score = (0.60 * distRest) + (0.25 * distCust) + (0.15 * detour)
			} else {
				score = (0.70 * distRest) + (0.30 * distCust) + (0.35 * detour)
			}
		}

		if surge > 1.0 {
			score = score / math.Min(surge, 1.5)
		}

		scored = append(scored, scoredCandidate{
			riderID:    riderID,
			distRestKm: distRest,
			distCustKm: distCust,
			score:      score,
			isBatched:  isBatched,
		})
	}

	if len(scored) == 0 {
		nextRadius := math.Min(radius*1.5, s.cfg.MaxRadiusKm)
		return s.repo.RecordDispatchWait(ctx, orderID, nextRadius, surge, "no eligible rider after capacity and route checks", 2)
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			return scored[i].distRestKm < scored[j].distRestKm
		}
		return scored[i].score < scored[j].score
	})

	for _, cand := range scored {
		_, err := s.repo.CreateBalancedOffer(
			ctx,
			orderID,
			cand.riderID,
			cand.distRestKm,
			cand.distCustKm,
			cand.score,
			cand.isBatched,
			s.cfg.OfferTTLSeconds,
			surge,
			effectiveRadius,
		)
		if err == nil {
			return nil
		}
		if errors.Is(err, repositories.ErrOrderAlreadyAssigned) || errors.Is(err, repositories.ErrConflict) {
			return nil
		}
		if errors.Is(err, repositories.ErrRiderAtCapacity) {
			continue
		}
		return err
	}

	return s.repo.RecordDispatchWait(ctx, orderID, math.Min(radius*1.5, s.cfg.MaxRadiusKm), surge, "all candidates busy", 2)
}

func computeBatchDetourKm(riderLat, riderLng, r2Lat, r2Lng, c2Lat, c2Lng float64, existing repositories.ActiveRiderOrderStop) float64 {
	base := models.HaversineKm(riderLat, riderLng, existing.DeliveryLat, existing.DeliveryLng)
	option1 := models.HaversineKm(riderLat, riderLng, r2Lat, r2Lng) +
		models.HaversineKm(r2Lat, r2Lng, existing.DeliveryLat, existing.DeliveryLng) +
		models.HaversineKm(existing.DeliveryLat, existing.DeliveryLng, c2Lat, c2Lng)
	option2 := models.HaversineKm(riderLat, riderLng, existing.DeliveryLat, existing.DeliveryLng) +
		models.HaversineKm(existing.DeliveryLat, existing.DeliveryLng, r2Lat, r2Lng) +
		models.HaversineKm(r2Lat, r2Lng, c2Lat, c2Lng)
	option3 := models.HaversineKm(riderLat, riderLng, r2Lat, r2Lng) +
		models.HaversineKm(r2Lat, r2Lng, c2Lat, c2Lng) +
		models.HaversineKm(c2Lat, c2Lng, existing.DeliveryLat, existing.DeliveryLng)
	best := math.Min(option1, math.Min(option2, option3))
	detour := best - base
	if detour < 0 {
		return 0
	}
	return detour
}

func (s *DispatchService) PublishOrderEvent(ctx context.Context, order *repositories.Order, eventType string) {
	var rLat, rLng *float64
	speed := s.cfg.DefaultSpeedKmh
	if order.AssignedRiderID != nil {
		var sp float64
		rLat, rLng, _, sp, _ = s.location.GetLatestLocation(ctx, *order.AssignedRiderID)
		if sp > 0 {
			speed = sp
		}
	}
	eta := models.EstimateETASeconds(order.Status, rLat, rLng, order.RestaurantLat, order.RestaurantLng, order.DeliveryLat, order.DeliveryLng, speed)
	s.hub.Publish(ctx, models.TrackingEvent{
		Type:            eventType,
		OrderID:         order.ID,
		Status:          order.Status,
		PaymentStatus:   string(order.PaymentStatus),
		AssignedRiderID: order.AssignedRiderID,
		RiderLat:        rLat,
		RiderLng:        rLng,
		ETASeconds:      eta,
		DelayReason:     order.DelayReason,
		Timestamp:       time.Now().UTC(),
	})
}
