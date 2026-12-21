package config

import (
	"log"
	"os"

	"github.com/joho/godotenv"
)

type Config struct {
	JWTSecret   []byte
	DatabaseURL string
}

func LoadConfig() *Config {
	// .env is optional: production environments can inject variables directly.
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
		JWTSecret:   []byte(jwtSecret),
		DatabaseURL: databaseURL,
	}
}
