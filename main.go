package main

import (
	"context"
	"embed"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"tomato/config"
	"tomato/controllers"
	"tomato/database"
	"tomato/handlers"
	"tomato/middleware"
	"tomato/repositories"
	"tomato/routes"
	"tomato/services"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func main() {
	cfg := config.LoadConfig()

	db := database.Connect(cfg.DatabaseURL)
	defer db.Close()
	database.RunMigrations(context.Background(), db, migrationFiles)

	rdb := database.ConnectRedis(cfg.RedisURL)
	defer func() {
		_ = rdb.Close()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	userRepo := &repositories.UserRepository{DB: db}
	marketRepo := &repositories.MarketplaceRepository{DB: db}
	dispatchRepo := &repositories.DispatchRepository{DB: db}
	paymentRepo := &repositories.PaymentRepository{DB: db}
	evalRepo := &repositories.EvalRepository{DB: db}

	authController := &controllers.AuthController{
		JWTSecret: cfg.JWTSecret,
		UserRepo:  userRepo,
	}

	trackingHub := services.NewTrackingHub(rdb)
	defer trackingHub.Close()

	locationSvc := services.NewLocationService(
		rdb,
		dispatchRepo,
		trackingHub,
		cfg.RiderOfflineThresholdSeconds,
		cfg.DefaultSpeedKmh,
	)
	locationSvc.Start(ctx)

	dispatchSvc := services.NewDispatchService(rdb, dispatchRepo, locationSvc, trackingHub, services.DispatchConfig{
		Workers:         cfg.DispatchWorkers,
		OfferTTLSeconds: cfg.DispatchOfferTTLSeconds,
		InitialRadiusKm: cfg.DispatchInitialRadiusKm,
		MaxRadiusKm:     cfg.DispatchMaxRadiusKm,
		BatchDetourMax:  cfg.BatchDetourMaxKm,
		DefaultSpeedKmh: cfg.DefaultSpeedKmh,
	})
	dispatchSvc.Start(ctx)

	searchSvc := services.NewRestaurantSearchService(marketRepo)
	paymentSvc := services.NewPaymentService(
		paymentRepo,
		cfg.PaymentWebhookSecret,
		cfg.PaymentWebhookToleranceSec,
		cfg.RazorpayKeyID,
		cfg.RazorpayKeySecret,
		cfg.RazorpayWebhookSecret,
	)
	aiSvc := services.NewAISupportService(marketRepo, dispatchRepo, locationSvc, cfg.GeminiAPIKey, cfg.GeminiModel)

	deps := routes.RouterDeps{
		Auth: &handlers.AuthHandler{
			AuthController: authController,
		},
		Market: &handlers.MarketplaceHandler{
			Repo:            marketRepo,
			UserRepo:        userRepo,
			SearchService:   searchSvc,
			DispatchService: dispatchSvc,
			LocationService: locationSvc,
			InitialRadiusKm: cfg.DispatchInitialRadiusKm,
			DefaultSpeedKmh: cfg.DefaultSpeedKmh,
		},
		Rider: &handlers.RiderHandler{
			DispatchRepo:    dispatchRepo,
			LocationService: locationSvc,
			DispatchService: dispatchSvc,
		},
		Tracking: &handlers.TrackingHandler{
			MarketRepo:      marketRepo,
			LocationService: locationSvc,
			Hub:             trackingHub,
			DefaultSpeedKmh: cfg.DefaultSpeedKmh,
		},
		Payment: &handlers.PaymentHandler{
			PaymentService:  paymentSvc,
			MarketRepo:      marketRepo,
			DispatchService: dispatchSvc,
		},
		Support: &handlers.SupportHandler{
			AIService:    aiSvc,
			MarketRepo:   marketRepo,
			DispatchRepo: dispatchRepo,
		},
		Eval: &handlers.EvalHandler{
			Enabled:         cfg.EnableEvalHooks,
			EvalRepo:        evalRepo,
			AuthController:  authController,
			LocationService: locationSvc,
		},
		JWTSecret:     cfg.JWTSecret,
		GlobalLimiter: middleware.NewRateLimiter(rdb, "global", cfg.RateLimitPerMinute, time.Minute),
		AuthLimiter:   middleware.NewRateLimiter(rdb, "auth", cfg.AuthRateLimitPerMinute, time.Minute),
		SupportLimit:  middleware.NewRateLimiter(rdb, "support", cfg.SupportRateLimitPerMinute, time.Minute),
	}

	r := gin.Default()
	routes.SetupRoutes(r, deps)

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: r,
	}

	go func() {
		log.Printf("Tomato API listening on :%s (eval_hooks=%v)", cfg.Port, cfg.EnableEvalHooks)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}
