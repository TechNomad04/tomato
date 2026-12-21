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
    if err := godotenv.Load(); err != nil {
        log.Fatal("Error loading .env:", err)
    }

    jwtSecret := os.Getenv("JWT_SECRET")
    databaseURL := os.Getenv("DATABASE_URL")

    if jwtSecret == "" {
        log.Fatal("JWT_SECRET is not configured")
    }

    if databaseURL == "" {
        log.Fatal("DATABASE_URL is not configured")
    }

    return &Config{
        JWTSecret:   []byte(jwtSecret),
        DatabaseURL: databaseURL,
    }
}
