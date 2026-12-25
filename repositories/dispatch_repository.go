package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"tomato/models"
)

var (
	ErrOfferExpired         = errors.New("offer has expired")
	ErrOfferNotPending      = errors.New("offer is no longer pending")
	ErrOrderAlreadyAssigned = errors.New("order is already assigned to another rider")
	ErrRiderAtCapacity      = errors.New("rider has reached maximum order capacity")
)

type DispatchRepository struct {
	DB *pgxpool.Pool
}

type DispatchOrderContext struct {
	OrderID         int64
	Status          models.OrderStatus
	AssignedRiderID *int64
	RestaurantLat   float64
	RestaurantLng   float64
	DeliveryLat     float64
	DeliveryLng     float64
	City            string
}

type ActiveRiderOrderStop struct {
	OrderID       int64
	Status        models.OrderStatus
	RestaurantLat float64
	RestaurantLng float64
	DeliveryLat   float64
	DeliveryLng   float64
}

func (r *DispatchRepository) EnsureRiderProfile(ctx context.Context, riderID int64, capacity int, city string) error {
	if capacity <= 0 {
		capacity = 2
	}
	_, err := r.DB.Exec(ctx, `
		INSERT INTO rider_profiles (user_id, capacity, city)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO NOTHING
	`, riderID, capacity, city)
	return err
}

func (r *DispatchRepository) GetRiderProfile(ctx context.Context, riderID int64) (*models.RiderProfile, error) {
	var p models.RiderProfile
	err := r.DB.QueryRow(ctx, `
		SELECT user_id, capacity, active_orders, is_online, is_available, city, last_lat, last_lng, heading, speed_kmh, last_seen_at
		FROM rider_profiles
		WHERE user_id = $1
	`, riderID).Scan(
		&p.UserID, &p.Capacity, &p.ActiveOrders, &p.IsOnline, &p.IsAvailable,
		&p.City, &p.LastLat, &p.LastLng, &p.Heading, &p.SpeedKmh, &p.LastSeenAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *DispatchRepository) UpdateRiderLocationSnapshot(ctx context.Context, riderID int64, lat, lng, heading, speedKmh float64) error {
	_, err := r.DB.Exec(ctx, `
		INSERT INTO rider_profiles (user_id, last_lat, last_lng, heading, speed_kmh, is_online, last_seen_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, true, NOW(), NOW())
		ON CONFLICT (user_id) DO UPDATE
		SET last_lat = EXCLUDED.last_lat,
			last_lng = EXCLUDED.last_lng,
			heading = EXCLUDED.heading,
			speed_kmh = EXCLUDED.speed_kmh,
			is_online = true,
			last_seen_at = NOW(),
			updated_at = NOW()
	`, riderID, lat, lng, heading, speedKmh)
	return err
}

func (r *DispatchRepository) SetRiderAvailability(ctx context.Context, riderID int64, available bool) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE rider_profiles SET is_available = $1, updated_at = NOW() WHERE user_id = $2
	`, available, riderID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *DispatchRepository) SetRiderCapacity(ctx context.Context, riderID int64, capacity int) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE rider_profiles
		SET capacity = $1, updated_at = NOW()
		WHERE user_id = $2 AND active_orders <= $1
	`, capacity, riderID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (r *DispatchRepository) MarkStaleRidersOffline(ctx context.Context, thresholdSeconds int) ([]int64, error) {
	rows, err := r.DB.Query(ctx, `
		UPDATE rider_profiles
		SET is_online = false, updated_at = NOW()
		WHERE is_online = true AND (last_seen_at IS NULL OR last_seen_at < NOW() - ($1::int * INTERVAL '1 second'))
		RETURNING user_id
	`, thresholdSeconds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *DispatchRepository) ActiveOrdersForRider(ctx context.Context, riderID int64) ([]ActiveRiderOrderStop, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT o.id, o.status, rp.lat, rp.lng, COALESCE(o.delivery_lat, rp.lat), COALESCE(o.delivery_lng, rp.lng)
		FROM orders o
		JOIN restaurant_profiles rp ON rp.id = o.restaurant_id
		WHERE o.assigned_rider_id = $1 AND o.status IN ('READY', 'PICKED_UP')
		ORDER BY o.id
	`, riderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ActiveRiderOrderStop{}
	for rows.Next() {
		var s ActiveRiderOrderStop
		if err = rows.Scan(&s.OrderID, &s.Status, &s.RestaurantLat, &s.RestaurantLng, &s.DeliveryLat, &s.DeliveryLng); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *DispatchRepository) GetDispatchOrderContext(ctx context.Context, orderID int64) (*DispatchOrderContext, error) {
	var d DispatchOrderContext
	err := r.DB.QueryRow(ctx, `
		SELECT o.id, o.status, o.assigned_rider_id, rp.lat, rp.lng,
			COALESCE(o.delivery_lat, rp.lat), COALESCE(o.delivery_lng, rp.lng),
			COALESCE(NULLIF(o.delivery_city, ''), rp.city)
		FROM orders o
		JOIN restaurant_profiles rp ON rp.id = o.restaurant_id
		WHERE o.id = $1
	`, orderID).Scan(
		&d.OrderID, &d.Status, &d.AssignedRiderID,
		&d.RestaurantLat, &d.RestaurantLng,
		&d.DeliveryLat, &d.DeliveryLng,
		&d.City,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *DispatchRepository) GetDispatchJob(ctx context.Context, orderID int64) (*models.DispatchJob, error) {
	var j models.DispatchJob
	err := r.DB.QueryRow(ctx, `
		SELECT order_id, status, attempts, current_radius_km, surge_multiplier::float8, last_error, next_attempt_at
		FROM dispatch_jobs
		WHERE order_id = $1
	`, orderID).Scan(&j.OrderID, &j.Status, &j.Attempts, &j.CurrentRadiusKm, &j.SurgeMultiplier, &j.LastError, &j.NextAttemptAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (r *DispatchRepository) HasActivePendingOffer(ctx context.Context, orderID int64) (bool, error) {
	var exists bool
	err := r.DB.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM dispatch_offers
			WHERE order_id = $1 AND status = 'PENDING' AND expires_at > NOW()
		)
	`, orderID).Scan(&exists)
	return exists, err
}

func (r *DispatchRepository) OfferedRiderIDs(ctx context.Context, orderID int64) (map[int64]bool, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT rider_id FROM dispatch_offers
		WHERE order_id = $1 AND status IN ('PENDING', 'DECLINED', 'EXPIRED')
	`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *DispatchRepository) EligibleRiderProfiles(ctx context.Context, riderIDs []int64) (map[int64]models.RiderProfile, error) {
	out := map[int64]models.RiderProfile{}
	if len(riderIDs) == 0 {
		return out, nil
	}
	rows, err := r.DB.Query(ctx, `
		SELECT user_id, capacity, active_orders, is_online, is_available, city, last_lat, last_lng, heading, speed_kmh, last_seen_at
		FROM rider_profiles
		WHERE user_id = ANY($1::bigint[])
			AND is_online = true
			AND is_available = true
			AND active_orders < capacity
	`, riderIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p models.RiderProfile
		if err = rows.Scan(
			&p.UserID, &p.Capacity, &p.ActiveOrders, &p.IsOnline, &p.IsAvailable,
			&p.City, &p.LastLat, &p.LastLng, &p.Heading, &p.SpeedKmh, &p.LastSeenAt,
		); err != nil {
			return nil, err
		}
		out[p.UserID] = p
	}
	return out, rows.Err()
}

func (r *DispatchRepository) PendingOfferCounts(ctx context.Context, riderIDs []int64) (map[int64]int, error) {
	out := map[int64]int{}
	if len(riderIDs) == 0 {
		return out, nil
	}
	rows, err := r.DB.Query(ctx, `
		SELECT rider_id, COUNT(*)
		FROM dispatch_offers
		WHERE rider_id = ANY($1::bigint[]) AND status = 'PENDING' AND expires_at > NOW()
		GROUP BY rider_id
	`, riderIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var count int
		if err = rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		out[id] = count
	}
	return out, rows.Err()
}

func (r *DispatchRepository) ComputeSurgeMultiplier(ctx context.Context) (float64, error) {
	var pendingReady int
	var availableRiders int
	err := r.DB.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM orders WHERE status = 'READY' AND assigned_rider_id IS NULL),
			(SELECT COUNT(*) FROM rider_profiles WHERE is_online = true AND is_available = true AND active_orders < capacity)
	`).Scan(&pendingReady, &availableRiders)
	if err != nil {
		return 1.0, err
	}
	if availableRiders == 0 {
		if pendingReady > 0 {
			return 2.0, nil
		}
		return 1.0, nil
	}
	ratio := float64(pendingReady) / float64(availableRiders)
	switch {
	case ratio >= 2.0:
		return 1.75, nil
	case ratio >= 1.25:
		return 1.5, nil
	case ratio >= 0.75:
		return 1.25, nil
	default:
		return 1.0, nil
	}
}

func (r *DispatchRepository) CreateOffer(ctx context.Context, orderID, riderID int64, distRestKm, distCustKm, score float64, isBatched bool, ttlSeconds int, surge float64, radiusKm float64) (*models.DispatchOffer, error) {
	return r.createOffer(ctx, orderID, riderID, distRestKm, distCustKm, score, isBatched, ttlSeconds, surge, radiusKm, false)
}

func (r *DispatchRepository) CreateBalancedOffer(ctx context.Context, orderID, riderID int64, distRestKm, distCustKm, score float64, isBatched bool, ttlSeconds int, surge float64, radiusKm float64) (*models.DispatchOffer, error) {
	return r.createOffer(ctx, orderID, riderID, distRestKm, distCustKm, score, isBatched, ttlSeconds, surge, radiusKm, true)
}

func (r *DispatchRepository) createOffer(ctx context.Context, orderID, riderID int64, distRestKm, distCustKm, score float64, isBatched bool, ttlSeconds int, surge float64, radiusKm float64, checkPending bool) (*models.DispatchOffer, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var status models.OrderStatus
	var assigned *int64
	err = tx.QueryRow(ctx, `SELECT status, assigned_rider_id FROM orders WHERE id = $1 FOR UPDATE`, orderID).Scan(&status, &assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != models.OrderReady || assigned != nil {
		return nil, ErrOrderAlreadyAssigned
	}

	var capacity, activeOrders int
	var isOnline, isAvailable bool
	err = tx.QueryRow(ctx, `
		SELECT capacity, active_orders, is_online, is_available
		FROM rider_profiles
		WHERE user_id = $1
		FOR UPDATE
	`, riderID).Scan(&capacity, &activeOrders, &isOnline, &isAvailable)
	if err != nil {
		return nil, err
	}
	if !isOnline || !isAvailable || activeOrders >= capacity {
		return nil, ErrRiderAtCapacity
	}
	if checkPending {
		var pending int
		if err = tx.QueryRow(ctx, `
			SELECT COUNT(*) FROM dispatch_offers
			WHERE rider_id = $1 AND status = 'PENDING' AND expires_at > NOW()
		`, riderID).Scan(&pending); err != nil {
			return nil, err
		}
		if activeOrders+pending >= capacity {
			return nil, ErrRiderAtCapacity
		}
	}

	expiresAt := time.Now().Add(time.Duration(ttlSeconds) * time.Second)
	var offer models.DispatchOffer
	err = tx.QueryRow(ctx, `
		INSERT INTO dispatch_offers (
			order_id, rider_id, status, distance_to_restaurant_km, distance_to_customer_km, score, is_batched, expires_at
		)
		VALUES ($1, $2, 'PENDING', $3, $4, $5, $6, $7)
		RETURNING id, order_id, rider_id, status, distance_to_restaurant_km, distance_to_customer_km, score, is_batched, expires_at, responded_at, created_at
	`, orderID, riderID, distRestKm, distCustKm, score, isBatched, expiresAt).Scan(
		&offer.OfferID, &offer.OrderID, &offer.RiderID, &offer.Status,
		&offer.DistanceToRestaurantKm, &offer.DistanceToCustomerKm,
		&offer.Score, &offer.IsBatched, &offer.ExpiresAt, &offer.RespondedAt, &offer.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrConflict
		}
		return nil, err
	}

	if _, err = tx.Exec(ctx, `
		UPDATE dispatch_jobs
		SET status = 'OFFERED', attempts = attempts + 1, current_radius_km = $2, surge_multiplier = $3, last_error = '', updated_at = NOW()
		WHERE order_id = $1
	`, orderID, radiusKm, surge); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE orders SET surge_multiplier = $2, updated_at = NOW() WHERE id = $1
	`, orderID, surge); err != nil {
		return nil, err
	}

	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &offer, nil
}

func (r *DispatchRepository) RecordDispatchWait(ctx context.Context, orderID int64, nextRadiusKm, surge float64, lastErr string, retryDelaySec int) error {
	_, err := r.DB.Exec(ctx, `
		UPDATE dispatch_jobs
		SET status = 'QUEUED',
			current_radius_km = $2,
			surge_multiplier = $3,
			last_error = $4,
			next_attempt_at = NOW() + ($5::int * INTERVAL '1 second'),
			updated_at = NOW()
		WHERE order_id = $1 AND status IN ('QUEUED', 'OFFERED')
	`, orderID, nextRadiusKm, surge, lastErr, retryDelaySec)
	return err
}

func (r *DispatchRepository) ListRiderOffers(ctx context.Context, riderID int64) ([]models.DispatchOffer, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT id, order_id, rider_id, status, distance_to_restaurant_km, distance_to_customer_km, score, is_batched, expires_at, responded_at, created_at
		FROM dispatch_offers
		WHERE rider_id = $1 AND status = 'PENDING' AND expires_at > NOW()
		ORDER BY created_at DESC
	`, riderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.DispatchOffer{}
	for rows.Next() {
		var o models.DispatchOffer
		if err = rows.Scan(
			&o.OfferID, &o.OrderID, &o.RiderID, &o.Status,
			&o.DistanceToRestaurantKm, &o.DistanceToCustomerKm,
			&o.Score, &o.IsBatched, &o.ExpiresAt, &o.RespondedAt, &o.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (r *DispatchRepository) AcceptOffer(ctx context.Context, riderID, offerID int64) (*Order, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var orderID int64
	err = tx.QueryRow(ctx, `SELECT order_id FROM dispatch_offers WHERE id = $1 AND rider_id = $2`, offerID, riderID).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	var orderStatus models.OrderStatus
	var assignedRider *int64
	err = tx.QueryRow(ctx, `
		SELECT status, assigned_rider_id
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`, orderID).Scan(&orderStatus, &assignedRider)
	if err != nil {
		return nil, err
	}

	var capacity, activeOrders int
	err = tx.QueryRow(ctx, `
		SELECT capacity, active_orders
		FROM rider_profiles
		WHERE user_id = $1
		FOR UPDATE
	`, riderID).Scan(&capacity, &activeOrders)
	if err != nil {
		return nil, err
	}

	var offerStatus string
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT status, expires_at
		FROM dispatch_offers
		WHERE id = $1 AND rider_id = $2
		FOR UPDATE
	`, offerID, riderID).Scan(&offerStatus, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if offerStatus != "PENDING" {
		if offerStatus == "EXPIRED" {
			return nil, ErrOfferExpired
		}
		return nil, ErrOfferNotPending
	}
	if !time.Now().Before(expiresAt) {
		_, _ = tx.Exec(ctx, `UPDATE dispatch_offers SET status = 'EXPIRED', responded_at = NOW() WHERE id = $1 AND status = 'PENDING'`, offerID)
		_, _ = tx.Exec(ctx, `UPDATE dispatch_jobs SET status = 'QUEUED', next_attempt_at = NOW(), updated_at = NOW() WHERE order_id = $1 AND status = 'OFFERED'`, orderID)
		_ = tx.Commit(ctx)
		return nil, ErrOfferExpired
	}
	if assignedRider != nil || orderStatus != models.OrderReady {
		_, _ = tx.Exec(ctx, `UPDATE dispatch_offers SET status = 'SUPERSEDED', responded_at = NOW() WHERE id = $1`, offerID)
		_ = tx.Commit(ctx)
		return nil, ErrOrderAlreadyAssigned
	}
	if activeOrders >= capacity {
		return nil, ErrRiderAtCapacity
	}

	tag, err := tx.Exec(ctx, `
		UPDATE dispatch_offers
		SET status = 'ACCEPTED', responded_at = NOW()
		WHERE id = $1 AND rider_id = $2 AND status = 'PENDING' AND expires_at > NOW()
	`, offerID, riderID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrOfferExpired
	}

	if _, err = tx.Exec(ctx, `
		UPDATE dispatch_offers
		SET status = 'SUPERSEDED', responded_at = NOW()
		WHERE order_id = $1 AND id <> $2 AND status = 'PENDING'
	`, orderID, offerID); err != nil {
		return nil, err
	}

	tag, err = tx.Exec(ctx, `
		UPDATE orders
		SET assigned_rider_id = $1, dispatched_at = NOW(), delay_reason = 'none', updated_at = NOW()
		WHERE id = $2 AND assigned_rider_id IS NULL
	`, riderID, orderID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrOrderAlreadyAssigned
	}

	tag, err = tx.Exec(ctx, `
		UPDATE rider_profiles
		SET active_orders = active_orders + 1, updated_at = NOW()
		WHERE user_id = $1 AND active_orders < capacity
	`, riderID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrRiderAtCapacity
	}

	if _, err = tx.Exec(ctx, `
		UPDATE dispatch_jobs SET status = 'ASSIGNED', updated_at = NOW() WHERE order_id = $1
	`, orderID); err != nil {
		return nil, err
	}

	order, err := scanOrderTx(ctx, tx, orderID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return order, nil
}

func (r *DispatchRepository) DeclineOffer(ctx context.Context, riderID, offerID int64) (int64, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var orderID int64
	err = tx.QueryRow(ctx, `
		UPDATE dispatch_offers
		SET status = 'DECLINED', responded_at = NOW()
		WHERE id = $1 AND rider_id = $2 AND status = 'PENDING'
		RETURNING order_id
	`, offerID, riderID).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE dispatch_jobs
		SET status = 'QUEUED', next_attempt_at = NOW(), updated_at = NOW()
		WHERE order_id = $1 AND status = 'OFFERED'
	`, orderID); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return orderID, nil
}

func (r *DispatchRepository) ExpireTimedOutOffers(ctx context.Context) ([]int64, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		UPDATE dispatch_offers
		SET status = 'EXPIRED', responded_at = NOW()
		WHERE status = 'PENDING' AND expires_at <= NOW()
		RETURNING order_id
	`)
	if err != nil {
		return nil, err
	}
	orderIDs := []int64{}
	seen := map[int64]bool{}
	for rows.Next() {
		var oid int64
		if err = rows.Scan(&oid); err != nil {
			rows.Close()
			return nil, err
		}
		if !seen[oid] {
			seen[oid] = true
			orderIDs = append(orderIDs, oid)
		}
	}
	rows.Close()

	if len(orderIDs) > 0 {
		if _, err = tx.Exec(ctx, `
			UPDATE dispatch_jobs
			SET status = 'QUEUED', next_attempt_at = NOW(), updated_at = NOW()
			WHERE order_id = ANY($1::bigint[]) AND status = 'OFFERED'
		`, orderIDs); err != nil {
			return nil, err
		}
	}

	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return orderIDs, nil
}

func (r *DispatchRepository) ClaimDueDispatchJobs(ctx context.Context, limit int) ([]int64, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT dj.order_id
		FROM dispatch_jobs dj
		JOIN orders o ON o.id = dj.order_id
		WHERE dj.status = 'QUEUED'
			AND dj.next_attempt_at <= NOW()
			AND o.status = 'READY'
			AND o.assigned_rider_id IS NULL
			AND NOT EXISTS (
				SELECT 1 FROM dispatch_offers dof
				WHERE dof.order_id = dj.order_id AND dof.status = 'PENDING' AND dof.expires_at > NOW()
			)
		ORDER BY dj.next_attempt_at ASC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *DispatchRepository) CountOffersByOrder(ctx context.Context, orderID int64) (total, expired, declined int, err error) {
	err = r.DB.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE status = 'EXPIRED'),
			COUNT(*) FILTER (WHERE status = 'DECLINED')
		FROM dispatch_offers
		WHERE order_id = $1
	`, orderID).Scan(&total, &expired, &declined)
	return
}

func (r *DispatchRepository) ClearExpiredOffersForRetry(ctx context.Context, orderID int64) error {
	_, err := r.DB.Exec(ctx, `
		DELETE FROM dispatch_offers WHERE order_id = $1 AND status IN ('EXPIRED', 'DECLINED')
	`, orderID)
	return err
}
