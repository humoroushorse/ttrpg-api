package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/humoroushorse/go_dnd/pkg/database"
	_ "github.com/lib/pq"
)

func main() {
	var (
		dbURL = flag.String("db", os.Getenv("DATABASE_URL"), "Database URL")
		// The defaults are the only migrations go_dnd applies to the shared database. ./migrations, the
		// mirror of py_dnd's Alembic schema, is for scratch databases only, through the golang-migrate CLI
		// (migrations/README.md); this command doesn't default to it, so running it bare can't apply it.
		migrationsPath = flag.String("path", "./migrations_vtt", "Path to migrations directory")
		schema         = flag.String("schema", "dnd_vtt", "Schema that holds the version table, created if missing")
		action         = flag.String("action", "up", "Migration action: up, down (the last one), version")
	)
	flag.Parse()

	if *dbURL == "" {
		log.Fatal("Database URL is required (use -db flag or DATABASE_URL env var)")
	}

	db, err := sql.Open("postgres", *dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer db.Close() //nolint:errcheck // the process exits next

	ctx := context.Background()
	target := database.Target{Path: *migrationsPath, Schema: *schema}

	switch *action {
	case "up":
		fmt.Println("Running migrations up...")
		if err := database.MigrateUp(ctx, db, target); err != nil {
			log.Fatalf("Failed to run migrations: %v", err)
		}
		fmt.Println("Migrations completed successfully")

	case "down":
		fmt.Println("Rolling back last migration...")
		if err := database.MigrateDown(ctx, db, target); err != nil {
			log.Fatalf("Failed to rollback migration: %v", err)
		}
		fmt.Println("Rollback completed successfully")

	case "version":
		version, dirty, err := database.MigrateVersion(ctx, db, target)
		if err != nil {
			log.Fatalf("Failed to get migration version: %v", err)
		}
		fmt.Printf("Current version: %d (dirty: %v)\n", version, dirty)

	default:
		log.Fatalf("Unknown action: %s (use: up, down, version)", *action)
	}
}
