package config

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Port                         string
	JWTSecret                    []byte
	DatabaseURL                  string
	RedisURL                     string
	PaymentWebhookSecret         string
	PaymentWebhookToleranceSec   int64
	RazorpayKeyID                string
	RazorpayKeySecret            string
	RazorpayWebhookSecret        string
	GeminiAPIKey                 string
	GeminiModel                  string
	EnableEvalHooks              bool
	DispatchWorkers              int
	DispatchOfferTTLSeconds      int
	DispatchInitialRadiusKm      float64
	DispatchMaxRadiusKm          float64
	RiderOfflineThresholdSeconds int
	DefaultSpeedKmh              float64
	RateLimitPerMinute           int
	AuthRateLimitPerMinute       int
	SupportRateLimitPerMinute    int
	BatchDetourMaxKm             float64
}

func LoadConfig() *Config {
	_ = godotenv.Load()

	jwtSecret := os.Getenv("JWT_SECRET")
	databaseURL := os.Getenv("DATABASE_URL")

	if len(jwtSecret) < 32 {
		log.Fatal("JWT_SECRET must contain at least 32 characters")
	}
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is not configured")
	}

	return &Config{
		Port:                         getEnv("PORT", "8080"),
		JWTSecret:                    []byte(jwtSecret),
		DatabaseURL:                  databaseURL,
		RedisURL:                     getEnv("REDIS_URL", "redis://127.0.0.1:6379/0"),
		PaymentWebhookSecret:         getEnv("PAYMENT_WEBHOOK_SECRET", "whsec_aiopen_r2_test"),
		PaymentWebhookToleranceSec:   getEnvInt64("PAYMENT_WEBHOOK_TOLERANCE_SECONDS", 300),
		RazorpayKeyID:                os.Getenv("RAZORPAY_KEY_ID"),
		RazorpayKeySecret:            os.Getenv("RAZORPAY_KEY_SECRET"),
		RazorpayWebhookSecret:        getEnv("RAZORPAY_WEBHOOK_SECRET", getEnv("PAYMENT_WEBHOOK_SECRET", "whsec_aiopen_r2_test")),
		GeminiAPIKey:                 os.Getenv("GEMINI_API_KEY"),
		GeminiModel:                  getEnv("GEMINI_MODEL", "gemini-2.5-flash"),
		EnableEvalHooks:              getEnvBool("ENABLE_EVAL_HOOKS", false),
		DispatchWorkers:              getEnvInt("DISPATCH_WORKERS", 4),
		DispatchOfferTTLSeconds:      getEnvInt("DISPATCH_OFFER_TTL_SECONDS", 30),
		DispatchInitialRadiusKm:      getEnvFloat("DISPATCH_INITIAL_RADIUS_KM", 5.0),
		DispatchMaxRadiusKm:          getEnvFloat("DISPATCH_MAX_RADIUS_KM", 20.0),
		RiderOfflineThresholdSeconds: getEnvInt("RIDER_OFFLINE_THRESHOLD_SECONDS", 60),
		DefaultSpeedKmh:              getEnvFloat("DEFAULT_SPEED_KMH", 25.0),
		RateLimitPerMinute:           getEnvInt("RATE_LIMIT_PER_MINUTE", 600),
		AuthRateLimitPerMinute:       getEnvInt("AUTH_RATE_LIMIT_PER_MINUTE", 60),
		SupportRateLimitPerMinute:    getEnvInt("SUPPORT_RATE_LIMIT_PER_MINUTE", 30),
		BatchDetourMaxKm:             getEnvFloat("BATCH_DETOUR_MAX_KM", 3.0),
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "true" || v == "1" || v == "yes"
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func getEnvInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func getEnvFloat(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
