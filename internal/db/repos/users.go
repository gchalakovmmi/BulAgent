package repos

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/gchalakovmmi/BulAgent/internal/model"
)

var ErrNoUsers = errors.New("no users")

func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.DB.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
	return n, err
}

func (s *Store) CreateUser(username, passwordHash, role string) (*model.User, error) {
	u := &model.User{
		ID:           NewID(),
		Username:     username,
		PasswordHash: passwordHash,
		Role:         role,
		CreatedAt:    timeNow(),
	}
	_, err := s.DB.Exec(
		"INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?,?,?,?,?)",
		u.ID, u.Username, u.PasswordHash, u.Role, u.CreatedAt.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return u, nil
}

func (s *Store) UserByUsername(username string) (*model.User, error) {
	u := &model.User{}
	var createdAt int64
	err := s.DB.QueryRow(
		"SELECT id, username, password_hash, role, created_at FROM users WHERE username = ?",
		username).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = timeFromMS(createdAt)
	return u, nil
}

func (s *Store) UserByID(id string) (*model.User, error) {
	u := &model.User{}
	var createdAt int64
	err := s.DB.QueryRow(
		"SELECT id, username, password_hash, role, created_at FROM users WHERE id = ?",
		id).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = timeFromMS(createdAt)
	return u, nil
}
