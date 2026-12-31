// Package db opens SQLite and applies the schema.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	"os"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", path)
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	d.SetMaxOpenConns(1) // SQLite: serialize writes; avoids SQLITE_BUSY under WAL
	if err := d.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if _, err := d.Exec(schemaSQL); err != nil {
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return d, nil
}

// OpenTemp opens a fresh in-memory-style temp DB for tests.
func OpenTemp() (*sql.DB, error) {
	f, err := os.CreateTemp("", "bulagent-test-*.db")
	if err != nil {
		return nil, err
	}
	f.Close()
	d, err := Open(f.Name())
	if err != nil {
		os.Remove(f.Name())
		return nil, err
	}
	return d, nil
}
