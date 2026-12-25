package tests

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"tomato/models"
	"tomato/repositories"
	"tomato/services"
)

func setupTestDeps(t *testing.T) (*pgxpool.Pool, *redis.Client) {
	t.Helper()
	_ = godotenv.Load("../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379/0"
	}
	db, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	if err := db.Ping(context.Background()); err != nil {
		db.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		db.Close()
		t.Fatalf("parse redis url: %v", err)
	}
	rdb := redis.NewClient(opts)
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		_ = rdb.Close()
		db.Close()
		t.Skipf("redis unavailable: %v", err)
	}
	t.Cleanup(func() {
		_ = rdb.Close()
		db.Close()
	})
	return db, rdb
}

func TestDispatchRaceSingleOrderMultipleRiders(t *testing.T) {
	db, _ := setupTestDeps(t)
	ctx := context.Background()

	evalRepo := &repositories.EvalRepository{DB: db}
	marketRepo := &repositories.MarketplaceRepository{DB: db}
	dispatchRepo := &repositories.DispatchRepository{DB: db}
	paymentRepo := &repositories.PaymentRepository{DB: db}

	batch, err := evalRepo.CreateEvalActors(ctx, 10, 1, 1, 12.9716, 77.5946, "Bengaluru", 2)
	if err != nil {
		t.Fatalf("create eval actors: %v", err)
	}
	rest := batch.Restaurants[0]
	cust := batch.Customers[0]

	order, _, err := marketRepo.Checkout(ctx, cust.UserID, fmt.Sprintf("race-key-%d", time.Now().UnixNano()), repositories.CheckoutInput{
		Items:       []repositories.CheckoutItem{{ProductID: rest.DefaultProductID, Quantity: 1}},
		DeliveryLat: &cust.Lat,
		DeliveryLng: &cust.Lng,
	})
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}

	if _, _, err := marketRepo.ChangeOrderStatus(ctx, order.ID, rest.OwnerUserID, "restaurant", models.OrderAccepted, "", 5); err == nil {
		t.Fatal("expected accepting unpaid order to fail")
	}

	amount := order.Total
	if _, _, err := paymentRepo.ProcessPaymentEvent(ctx, repositories.PaymentEventInput{
		Provider:     "webhook",
		EventID:      fmt.Sprintf("evt-race-%d", time.Now().UnixNano()),
		EventType:    "payment.succeeded",
		OrderID:      &order.ID,
		Amount:       &amount,
		RawPayload:   []byte(`{"type":"payment.succeeded"}`),
		TargetStatus: models.PaymentPaid,
	}); err != nil {
		t.Fatalf("payment event: %v", err)
	}

	if _, _, err := marketRepo.ChangeOrderStatus(ctx, order.ID, rest.OwnerUserID, "restaurant", models.OrderAccepted, "", 5); err != nil {
		t.Fatalf("accept order: %v", err)
	}
	if _, _, err := marketRepo.ChangeOrderStatus(ctx, order.ID, rest.OwnerUserID, "restaurant", models.OrderReady, "", 5); err != nil {
		t.Fatalf("ready order: %v", err)
	}

	var offerID int64
	err = db.QueryRow(ctx, `
		INSERT INTO dispatch_offers (order_id, rider_id, status, expires_at)
		VALUES ($1, $2, 'PENDING', NOW() + INTERVAL '30 seconds')
		RETURNING id
	`, order.ID, batch.Riders[0].UserID).Scan(&offerID)
	if err != nil {
		t.Fatalf("insert offer: %v", err)
	}

	var successCount atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := dispatchRepo.AcceptOffer(ctx, batch.Riders[0].UserID, offerID); err == nil {
				successCount.Add(1)
			}
		}()
	}
	wg.Wait()

	if successCount.Load() != 1 {
		t.Fatalf("expected exactly 1 winning accept, got %d", successCount.Load())
	}
}

func TestDispatchCapacityLimitAndTimeout(t *testing.T) {
	db, _ := setupTestDeps(t)
	ctx := context.Background()

	evalRepo := &repositories.EvalRepository{DB: db}
	marketRepo := &repositories.MarketplaceRepository{DB: db}
	dispatchRepo := &repositories.DispatchRepository{DB: db}
	paymentRepo := &repositories.PaymentRepository{DB: db}

	batch, err := evalRepo.CreateEvalActors(ctx, 1, 1, 5, 12.9716, 77.5946, "Mumbai", 2)
	if err != nil {
		t.Fatalf("create eval actors: %v", err)
	}
	rider := batch.Riders[0]
	rest := batch.Restaurants[0]

	offerIDs := make([]int64, 0, 5)
	for i := 0; i < 5; i++ {
		cust := batch.Customers[i]
		order, _, err := marketRepo.Checkout(ctx, cust.UserID, fmt.Sprintf("cap-key-%d-%d", time.Now().UnixNano(), i), repositories.CheckoutInput{
			Items:       []repositories.CheckoutItem{{ProductID: rest.DefaultProductID, Quantity: 1}},
			DeliveryLat: &cust.Lat,
			DeliveryLng: &cust.Lng,
		})
		if err != nil {
			t.Fatalf("checkout %d: %v", i, err)
		}
		amount := order.Total
		if _, _, err := paymentRepo.ProcessPaymentEvent(ctx, repositories.PaymentEventInput{
			Provider:     "webhook",
			EventID:      fmt.Sprintf("evt-cap-%d-%d", time.Now().UnixNano(), i),
			EventType:    "payment.succeeded",
			OrderID:      &order.ID,
			Amount:       &amount,
			RawPayload:   []byte(`{"type":"payment.succeeded"}`),
			TargetStatus: models.PaymentPaid,
		}); err != nil {
			t.Fatalf("payment %d: %v", i, err)
		}
		if _, _, err := marketRepo.ChangeOrderStatus(ctx, order.ID, rest.OwnerUserID, "restaurant", models.OrderAccepted, "", 5); err != nil {
			t.Fatalf("accept %d: %v", i, err)
		}
		if _, _, err := marketRepo.ChangeOrderStatus(ctx, order.ID, rest.OwnerUserID, "restaurant", models.OrderReady, "", 5); err != nil {
			t.Fatalf("ready %d: %v", i, err)
		}
		offer, err := dispatchRepo.CreateOffer(ctx, order.ID, rider.UserID, 1.0, 2.0, 1.3, i > 0, 30, 1.0, 5.0)
		if err != nil {
			t.Fatalf("create offer %d: %v", i, err)
		}
		offerIDs = append(offerIDs, offer.OfferID)
	}

	var accepted atomic.Int32
	var wg sync.WaitGroup
	for _, oid := range offerIDs {
		wg.Add(1)
		go func(offerID int64) {
			defer wg.Done()
			if _, err := dispatchRepo.AcceptOffer(ctx, rider.UserID, offerID); err == nil {
				accepted.Add(1)
			}
		}(oid)
	}
	wg.Wait()

	if accepted.Load() != 2 {
		t.Fatalf("expected rider capacity 2 to allow exactly 2 accepts, got %d", accepted.Load())
	}

	cust := batch.Customers[0]
	expiredOrder, _, err := marketRepo.Checkout(ctx, cust.UserID, fmt.Sprintf("exp-key-%d", time.Now().UnixNano()), repositories.CheckoutInput{
		Items:       []repositories.CheckoutItem{{ProductID: rest.DefaultProductID, Quantity: 1}},
		DeliveryLat: &cust.Lat,
		DeliveryLng: &cust.Lng,
	})
	if err != nil {
		t.Fatalf("checkout expired: %v", err)
	}
	amount := expiredOrder.Total
	_, _, _ = paymentRepo.ProcessPaymentEvent(ctx, repositories.PaymentEventInput{
		Provider:     "webhook",
		EventID:      fmt.Sprintf("evt-exp-%d", time.Now().UnixNano()),
		EventType:    "payment.succeeded",
		OrderID:      &expiredOrder.ID,
		Amount:       &amount,
		RawPayload:   []byte(`{"type":"payment.succeeded"}`),
		TargetStatus: models.PaymentPaid,
	})
	_, _, _ = marketRepo.ChangeOrderStatus(ctx, expiredOrder.ID, rest.OwnerUserID, "restaurant", models.OrderAccepted, "", 5)
	_, _, _ = marketRepo.ChangeOrderStatus(ctx, expiredOrder.ID, rest.OwnerUserID, "restaurant", models.OrderReady, "", 5)
	var expiredOfferID int64
	if err := db.QueryRow(ctx, `
		INSERT INTO dispatch_offers (order_id, rider_id, status, expires_at)
		VALUES ($1, $2, 'PENDING', NOW() - INTERVAL '5 seconds')
		RETURNING id
	`, expiredOrder.ID, rider.UserID).Scan(&expiredOfferID); err != nil {
		t.Fatalf("insert expired offer: %v", err)
	}
	if _, err := dispatchRepo.AcceptOffer(ctx, rider.UserID, expiredOfferID); err == nil {
		t.Fatal("expected late accept after timeout to fail")
	}

	cityList, err := marketRepo.ListRestaurants(ctx, "Mumbai")
	if err != nil || len(cityList) == 0 {
		t.Fatalf("expected Mumbai restaurants, got len=%d err=%v", len(cityList), err)
	}
	for _, r := range cityList {
		if r.City != "Mumbai" {
			t.Fatalf("expected city Mumbai, got %s", r.City)
		}
	}
}

func TestPaymentWebhookIdempotency(t *testing.T) {
	db, rdb := setupTestDeps(t)
	ctx := context.Background()

	evalRepo := &repositories.EvalRepository{DB: db}
	marketRepo := &repositories.MarketplaceRepository{DB: db}
	paymentRepo := &repositories.PaymentRepository{DB: db}
	paySvc := services.NewPaymentService(paymentRepo, "whsec_aiopen_r2_test", 300, "", "", "whsec_aiopen_r2_test")
	_ = rdb

	batch, err := evalRepo.CreateEvalActors(ctx, 0, 1, 1, 12.9716, 77.5946, "Delhi", 2)
	if err != nil {
		t.Fatalf("create eval actors: %v", err)
	}
	rest := batch.Restaurants[0]
	cust := batch.Customers[0]
	order, _, err := marketRepo.Checkout(ctx, cust.UserID, fmt.Sprintf("pay-key-%d", time.Now().UnixNano()), repositories.CheckoutInput{
		Items: []repositories.CheckoutItem{{ProductID: rest.DefaultProductID, Quantity: 1}},
	})
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	eventID := fmt.Sprintf("evt-idem-%d", time.Now().UnixNano())
	raw := []byte(fmt.Sprintf(`{"id":"%s","type":"payment.succeeded","data":{"order_id":%d,"amount":%s}}`, eventID, order.ID, order.Total))
	ts := time.Now().Unix()
	sig := fmt.Sprintf("t=%d,v1=%s", ts, services.ComputeStandardSignature("whsec_aiopen_r2_test", ts, raw))

	dup1, _, err := paySvc.HandleStandardWebhook(ctx, sig, raw)
	if err != nil || dup1 {
		t.Fatalf("first webhook failed: dup=%v err=%v", dup1, err)
	}
	dup2, _, err := paySvc.HandleStandardWebhook(ctx, sig, raw)
	if err != nil || !dup2 {
		t.Fatalf("expected duplicate webhook on replay: dup=%v err=%v", dup2, err)
	}
}
