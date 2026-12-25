package services

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"tomato/models"
	"tomato/repositories"
)

const (
	ridersGeoKey        = "riders:geo"
	riderAliveKeyPrefix = "rider:alive:"
	riderMetaKeyPrefix  = "rider:meta:"
)

type RiderLocationUpdate struct {
	RiderID  int64
	Lat      float64
	Lng      float64
	Heading  float64
	SpeedKmh float64
}

type NearbyRider struct {
	RiderID int64
	Lat     float64
	Lng     float64
	DistKm  float64
}

type LocationService struct {
	redis            *redis.Client
	dispatchRepo     *repositories.DispatchRepository
	hub              *TrackingHub
	offlineThreshold int
	defaultSpeedKmh  float64
	flushCh          chan RiderLocationUpdate
}

func NewLocationService(rdb *redis.Client, dispatchRepo *repositories.DispatchRepository, hub *TrackingHub, offlineThreshold int, defaultSpeedKmh float64) *LocationService {
	if offlineThreshold <= 0 {
		offlineThreshold = 60
	}
	if defaultSpeedKmh <= 0 {
		defaultSpeedKmh = 25
	}
	return &LocationService{
		redis:            rdb,
		dispatchRepo:     dispatchRepo,
		hub:              hub,
		offlineThreshold: offlineThreshold,
		defaultSpeedKmh:  defaultSpeedKmh,
		flushCh:          make(chan RiderLocationUpdate, 4096),
	}
}

func (s *LocationService) Start(ctx context.Context) {
	go s.runPersistWorker(ctx)
	go s.runOfflineReaper(ctx)
}

func (s *LocationService) RecordLocation(ctx context.Context, upd RiderLocationUpdate) error {
	speed := upd.SpeedKmh
	if speed <= 0 {
		speed = s.defaultSpeedKmh
	}
	upd.SpeedKmh = speed

	member := strconv.FormatInt(upd.RiderID, 10)
	now := time.Now().UTC()
	pipe := s.redis.Pipeline()
	pipe.GeoAdd(ctx, ridersGeoKey, &redis.GeoLocation{
		Name:      member,
		Latitude:  upd.Lat,
		Longitude: upd.Lng,
	})
	pipe.SetEx(ctx, riderAliveKeyPrefix+member, now.Unix(), time.Duration(s.offlineThreshold)*time.Second)
	pipe.HSet(ctx, riderMetaKeyPrefix+member,
		"lat", upd.Lat,
		"lng", upd.Lng,
		"heading", upd.Heading,
		"speed_kmh", speed,
		"updated_at", now.Format(time.RFC3339),
	)
	pipe.Expire(ctx, riderMetaKeyPrefix+member, time.Duration(s.offlineThreshold*2)*time.Second)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}

	select {
	case s.flushCh <- upd:
	default:
		_ = s.dispatchRepo.UpdateRiderLocationSnapshot(ctx, upd.RiderID, upd.Lat, upd.Lng, upd.Heading, speed)
	}

	go s.broadcastActiveOrders(context.Background(), upd, now)
	return nil
}

func (s *LocationService) SeedInitialLocation(ctx context.Context, riderID int64, lat, lng float64) error {
	member := strconv.FormatInt(riderID, 10)
	now := time.Now().UTC()
	pipe := s.redis.Pipeline()
	pipe.GeoAdd(ctx, ridersGeoKey, &redis.GeoLocation{
		Name:      member,
		Latitude:  lat,
		Longitude: lng,
	})
	pipe.SetEx(ctx, riderAliveKeyPrefix+member, now.Unix(), time.Duration(s.offlineThreshold)*time.Second)
	pipe.HSet(ctx, riderMetaKeyPrefix+member,
		"lat", lat,
		"lng", lng,
		"heading", 0,
		"speed_kmh", s.defaultSpeedKmh,
		"updated_at", now.Format(time.RFC3339),
	)
	pipe.Expire(ctx, riderMetaKeyPrefix+member, time.Duration(s.offlineThreshold*2)*time.Second)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *LocationService) GetLatestLocation(ctx context.Context, riderID int64) (lat, lng *float64, heading, speed float64, online bool) {
	member := strconv.FormatInt(riderID, 10)
	alive, err := s.redis.Exists(ctx, riderAliveKeyPrefix+member).Result()
	if err == nil && alive > 0 {
		online = true
		vals, err := s.redis.HMGet(ctx, riderMetaKeyPrefix+member, "lat", "lng", "heading", "speed_kmh").Result()
		if err == nil && len(vals) == 4 && vals[0] != nil && vals[1] != nil {
			if la, err1 := strconv.ParseFloat(fmt.Sprint(vals[0]), 64); err1 == nil {
				lat = &la
			}
			if lo, err2 := strconv.ParseFloat(fmt.Sprint(vals[1]), 64); err2 == nil {
				lng = &lo
			}
			if vals[2] != nil {
				if h, err3 := strconv.ParseFloat(fmt.Sprint(vals[2]), 64); err3 == nil {
					heading = h
				}
			}
			if vals[3] != nil {
				if sp, err4 := strconv.ParseFloat(fmt.Sprint(vals[3]), 64); err4 == nil {
					speed = sp
				}
			}
			if lat != nil && lng != nil {
				return
			}
		}
	}

	profile, err := s.dispatchRepo.GetRiderProfile(ctx, riderID)
	if err == nil && profile != nil {
		lat = profile.LastLat
		lng = profile.LastLng
		heading = profile.Heading
		speed = profile.SpeedKmh
		if profile.LastSeenAt != nil && time.Since(*profile.LastSeenAt) <= time.Duration(s.offlineThreshold)*time.Second {
			online = profile.IsOnline
		}
	}
	return
}

func (s *LocationService) FindNearbyOnlineRiders(ctx context.Context, lat, lng, radiusKm float64, count int) ([]NearbyRider, error) {
	if count <= 0 {
		count = 50
	}
	results, err := s.redis.GeoSearchLocation(ctx, ridersGeoKey, &redis.GeoSearchLocationQuery{
		GeoSearchQuery: redis.GeoSearchQuery{
			Longitude:  lng,
			Latitude:   lat,
			Radius:     radiusKm,
			RadiusUnit: "km",
			Sort:       "ASC",
			Count:      count,
		},
		WithCoord: true,
		WithDist:  true,
	}).Result()
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return []NearbyRider{}, nil
	}

	keys := make([]string, len(results))
	for i, r := range results {
		keys[i] = riderAliveKeyPrefix + r.Name
	}
	aliveVals, err := s.redis.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}

	out := make([]NearbyRider, 0, len(results))
	stale := make([]string, 0)
	for i, r := range results {
		if aliveVals[i] == nil {
			stale = append(stale, r.Name)
			continue
		}
		id, err := strconv.ParseInt(r.Name, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, NearbyRider{
			RiderID: id,
			Lat:     r.Latitude,
			Lng:     r.Longitude,
			DistKm:  r.Dist,
		})
	}
	if len(stale) > 0 {
		_ = s.redis.ZRem(ctx, ridersGeoKey, toAnySlice(stale)...).Err()
	}
	return out, nil
}

func (s *LocationService) RemoveOfflineRider(ctx context.Context, riderID int64) {
	member := strconv.FormatInt(riderID, 10)
	_ = s.redis.ZRem(ctx, ridersGeoKey, member).Err()
	_ = s.redis.Del(ctx, riderAliveKeyPrefix+member).Err()
}

func (s *LocationService) broadcastActiveOrders(ctx context.Context, upd RiderLocationUpdate, now time.Time) {
	stops, err := s.dispatchRepo.ActiveOrdersForRider(ctx, upd.RiderID)
	if err != nil || len(stops) == 0 {
		return
	}
	rLat := upd.Lat
	rLng := upd.Lng
	heading := upd.Heading
	speed := upd.SpeedKmh
	riderID := upd.RiderID

	for _, st := range stops {
		dLat := st.DeliveryLat
		dLng := st.DeliveryLng
		eta := models.EstimateETASeconds(st.Status, &rLat, &rLng, st.RestaurantLat, st.RestaurantLng, &dLat, &dLng, speed)
		s.hub.Publish(ctx, models.TrackingEvent{
			Type:            "rider_location",
			OrderID:         st.OrderID,
			Status:          st.Status,
			AssignedRiderID: &riderID,
			RiderLat:        &rLat,
			RiderLng:        &rLng,
			Heading:         &heading,
			SpeedKmh:        &speed,
			ETASeconds:      eta,
			Timestamp:       now,
		})
	}
}

func (s *LocationService) runPersistWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case upd := <-s.flushCh:
			dbCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := s.dispatchRepo.UpdateRiderLocationSnapshot(dbCtx, upd.RiderID, upd.Lat, upd.Lng, upd.Heading, upd.SpeedKmh); err != nil {
				log.Printf("persist rider location error (rider %d): %v", upd.RiderID, err)
			}
			cancel()
		}
	}
}

func (s *LocationService) runOfflineReaper(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			offlineIDs, err := s.dispatchRepo.MarkStaleRidersOffline(dbCtx, s.offlineThreshold)
			cancel()
			if err != nil {
				log.Printf("offline reaper error: %v", err)
				continue
			}
			if len(offlineIDs) > 0 {
				members := make([]any, len(offlineIDs))
				for i, id := range offlineIDs {
					members[i] = strconv.FormatInt(id, 10)
				}
				_ = s.redis.ZRem(ctx, ridersGeoKey, members...).Err()
			}
		}
	}
}

func toAnySlice(items []string) []any {
	out := make([]any, len(items))
	for i, v := range items {
		out[i] = v
	}
	return out
}
