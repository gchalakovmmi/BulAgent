package repos

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/model"
)

func timeNow() time.Time            { return time.Now() }
func timeFromMS(ms int64) time.Time { return time.UnixMilli(ms) }

func (s *Store) CreateSession(userID string, ttl time.Duration) (*model.Session, error) {
	now := time.Now()
	csrf, _ := randToken()
	sess := &model.Session{
		ID:         NewID(),
		UserID:     userID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(ttl),
		LastSeenAt: now,
		CSRFToken:  csrf,
	}
	_, err := s.DB.Exec(
		`INSERT INTO auth_sessions (id, user_id, created_at, expires_at, last_seen_at, csrf_token)
		 VALUES (?,?,?,?,?,?)`,
		sess.ID, sess.UserID, sess.CreatedAt.UnixMilli(), sess.ExpiresAt.UnixMilli(), sess.LastSeenAt.UnixMilli(), sess.CSRFToken)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

func (s *Store) SessionByID(id string) (*model.Session, error) {
	var sess model.Session
	var created, expires, lastSeen int64
	var revoked sql.NullInt64
	err := s.DB.QueryRow(
		`SELECT id, user_id, created_at, expires_at, last_seen_at, revoked_at, csrf_token
		 FROM auth_sessions WHERE id = ?`, id).
		Scan(&sess.ID, &sess.UserID, &created, &expires, &lastSeen, &revoked, &sess.CSRFToken)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sess.CreatedAt = timeFromMS(created)
	sess.ExpiresAt = timeFromMS(expires)
	sess.LastSeenAt = timeFromMS(lastSeen)
	if revoked.Valid {
		t := timeFromMS(revoked.Int64)
		sess.RevokedAt = &t
	}
	if sess.RevokedAt != nil || time.Now().After(sess.ExpiresAt) {
		return nil, nil // expired or revoked
	}
	return &sess, nil
}

func (s *Store) TouchSession(id string, expiresAt time.Time) error {
	_, err := s.DB.Exec(
		"UPDATE auth_sessions SET last_seen_at = ?, expires_at = ? WHERE id = ?",
		time.Now().UnixMilli(), expiresAt.UnixMilli(), id)
	return err
}

func (s *Store) RevokeSession(id string) error {
	_, err := s.DB.Exec("UPDATE auth_sessions SET revoked_at = ? WHERE id = ?", time.Now().UnixMilli(), id)
	return err
}

func (s *Store) CountActiveSessionsSince(userID string, since time.Time) (int, error) {
	var n int
	err := s.DB.QueryRow(
		"SELECT COUNT(*) FROM auth_sessions WHERE user_id = ? AND created_at >= ? AND revoked_at IS NULL",
		userID, since.UnixMilli()).Scan(&n)
	return n, err
}

// randToken returns a random hex token for CSRF use.
func randToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
