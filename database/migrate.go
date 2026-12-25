package database

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
)

func RunMigrations(ctx context.Context, db *pgxpool.Pool, files embed.FS) {
	entries, err := fs.ReadDir(files, "migrations")
	if err != nil {
		log.Fatal("Failed to read migrations:", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, err := files.ReadFile("migrations/" + name)
		if err != nil {
			log.Fatalf("Failed to read migration %s: %v", name, err)
		}
		if _, err := db.Exec(ctx, string(raw)); err != nil {
			log.Fatalf("Failed to apply migration %s: %v", name, err)
		}
		log.Printf("Applied migration: %s", name)
	}
}
