package database

import (
    "context"
    "log"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

func Connect(databaseURL string) *pgxpool.Pool {
    db, err := pgxpool.New(context.Background(), databaseURL)
    if err != nil {
        log.Fatal("Unable to create database pool:", err)
    }

    ctx, cancel := context.WithTimeout(
        context.Background(),
        5*time.Second,
    )
    defer cancel()

    if err := db.Ping(ctx); err != nil {
        db.Close()
        log.Fatal("Database connection failed:", err)
    }

    log.Println("Connected to PostgreSQL!")

    return db
}
