package repositories

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type EvalRepository struct {
	DB *pgxpool.Pool
}

type EvalRiderRecord struct {
	UserID   int64
	Capacity int
	Lat      float64
	Lng      float64
}

type EvalRestaurantRecord struct {
	ProfileID        int64
	OwnerUserID      int64
	DefaultProductID int64
	Lat              float64
	Lng              float64
}

type EvalCustomerRecord struct {
	UserID int64
	Lat    float64
	Lng    float64
}

type EvalBatch struct {
	Riders      []EvalRiderRecord
	Restaurants []EvalRestaurantRecord
	Customers   []EvalCustomerRecord
}

func (r *EvalRepository) CreateEvalActors(ctx context.Context, riders, restaurants, customers int, lat, lng float64, city string, riderCapacity int) (*EvalBatch, error) {
	if riderCapacity <= 0 {
		riderCapacity = 2
	}
	if city == "" {
		city = "EvalCity"
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("eval-password-123"), bcrypt.MinCost)
	if err != nil {
		return nil, err
	}
	runSuffix := randomHex(6)
	nowTag := time.Now().UnixNano()

	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	batch := &EvalBatch{
		Riders:      make([]EvalRiderRecord, 0, riders),
		Restaurants: make([]EvalRestaurantRecord, 0, restaurants),
		Customers:   make([]EvalCustomerRecord, 0, customers),
	}

	for i := 0; i < riders; i++ {
		angle := float64(i) * 2.39996
		distDeg := 0.002 + float64(i%10)*0.001
		rLat := lat + distDeg*math.Sin(angle)
		rLng := lng + distDeg*math.Cos(angle)
		username := fmt.Sprintf("eval_rider_%s_%d", runSuffix, i)
		email := fmt.Sprintf("rider.%s.%d.%d@eval.tomato.local", runSuffix, nowTag, i)
		var uid int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO users (username, email, password_hash, role, city, lat, lng)
			VALUES ($1, $2, $3, 'rider', $4, $5, $6)
			RETURNING id
		`, username, email, string(passwordHash), city, rLat, rLng).Scan(&uid); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO rider_profiles (user_id, capacity, active_orders, is_online, is_available, city, last_lat, last_lng, last_seen_at, updated_at)
			VALUES ($1, $2, 0, true, true, $3, $4, $5, NOW(), NOW())
		`, uid, riderCapacity, city, rLat, rLng); err != nil {
			return nil, err
		}
		batch.Riders = append(batch.Riders, EvalRiderRecord{UserID: uid, Capacity: riderCapacity, Lat: rLat, Lng: rLng})
	}

	for i := 0; i < restaurants; i++ {
		angle := float64(i) * 1.9
		distDeg := 0.001 * float64(i%5)
		rLat := lat + distDeg*math.Sin(angle)
		rLng := lng + distDeg*math.Cos(angle)
		username := fmt.Sprintf("eval_rest_%s_%d", runSuffix, i)
		email := fmt.Sprintf("rest.%s.%d.%d@eval.tomato.local", runSuffix, nowTag, i)
		var ownerID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO users (username, email, password_hash, role, city, lat, lng)
			VALUES ($1, $2, $3, 'restaurant', $4, $5, $6)
			RETURNING id
		`, username, email, string(passwordHash), city, rLat, rLng).Scan(&ownerID); err != nil {
			return nil, err
		}
		var profileID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO restaurant_profiles (owner_user_id, name, description, address, city, lat, lng, is_open)
			VALUES ($1, $2, 'Eval restaurant', 'Eval Street', $3, $4, $5, true)
			RETURNING id
		`, ownerID, fmt.Sprintf("Eval Kitchen %d", i+1), city, rLat, rLng).Scan(&profileID); err != nil {
			return nil, err
		}
		var productID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO products (restaurant_id, name, description, category, price, is_available)
			VALUES ($1, 'Eval Combo Meal', 'Default eval item', 'Mains', 250.00, true)
			RETURNING id
		`, profileID).Scan(&productID); err != nil {
			return nil, err
		}
		batch.Restaurants = append(batch.Restaurants, EvalRestaurantRecord{
			ProfileID:        profileID,
			OwnerUserID:      ownerID,
			DefaultProductID: productID,
			Lat:              rLat,
			Lng:              rLng,
		})
	}

	for i := 0; i < customers; i++ {
		angle := float64(i) * 1.1
		distDeg := 0.003 + float64(i%8)*0.001
		cLat := lat + distDeg*math.Sin(angle)
		cLng := lng + distDeg*math.Cos(angle)
		username := fmt.Sprintf("eval_cust_%s_%d", runSuffix, i)
		email := fmt.Sprintf("cust.%s.%d.%d@eval.tomato.local", runSuffix, nowTag, i)
		var uid int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO users (username, email, password_hash, role, city, lat, lng)
			VALUES ($1, $2, $3, 'customer', $4, $5, $6)
			RETURNING id
		`, username, email, string(passwordHash), city, cLat, cLng).Scan(&uid); err != nil {
			return nil, err
		}
		batch.Customers = append(batch.Customers, EvalCustomerRecord{UserID: uid, Lat: cLat, Lng: cLng})
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return batch, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
