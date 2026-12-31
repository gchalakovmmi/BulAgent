// Package repos contains the user-scoped repositories over SQLite.
// Every query MUST filter by user_id — that is centralized here.
package repos

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"time"
)

// NewID returns a random hex id (no UUID dep).
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Store bundles the repositories.
type Store struct {
	DB *sql.DB
}

func New(db *sql.DB) *Store { return &Store{DB: db} }

func nowMS() int64 { return time.Now().UnixMilli() }
