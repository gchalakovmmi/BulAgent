package repos

import (
	"database/sql"
	"errors"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/model"
)

func (s *Store) CreateContainer(c *model.Container) error {
	if c.ID == "" {
		c.ID = NewID()
	}
	c.CreatedAt = time.Now()
	_, err := s.DB.Exec(
		`INSERT INTO containers (id, user_id, name, backend, backend_ref, status, workdir, image, labels, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.UserID, c.Name, c.Backend, c.BackendRef, c.Status, c.Workdir, c.Image, c.Labels,
		c.CreatedAt.UnixMilli())
	return err
}

func (s *Store) GetContainer(userID, id string) (*model.Container, error) {
	c := &model.Container{}
	var created int64
	var lastUsed sql.NullInt64
	err := s.DB.QueryRow(
		`SELECT id, user_id, name, backend, backend_ref, status, workdir, image, labels, created_at, last_used_at
		 FROM containers WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&c.ID, &c.UserID, &c.Name, &c.Backend, &c.BackendRef, &c.Status, &c.Workdir, &c.Image, &c.Labels, &created, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.CreatedAt = timeFromMS(created)
	if lastUsed.Valid {
		t := timeFromMS(lastUsed.Int64)
		c.LastUsedAt = &t
	}
	return c, nil
}

func (s *Store) ListContainers(userID string) ([]model.Container, error) {
	rows, err := s.DB.Query(
		`SELECT id, user_id, name, backend, backend_ref, status, workdir, image, labels, created_at, last_used_at
		 FROM containers WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Container
	for rows.Next() {
		var c model.Container
		var created int64
		var lastUsed sql.NullInt64
		if err := rows.Scan(&c.ID, &c.UserID, &c.Name, &c.Backend, &c.BackendRef, &c.Status,
			&c.Workdir, &c.Image, &c.Labels, &created, &lastUsed); err != nil {
			return nil, err
		}
		c.CreatedAt = timeFromMS(created)
		if lastUsed.Valid {
			t := timeFromMS(lastUsed.Int64)
			c.LastUsedAt = &t
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateContainerStatus(userID, id, status string) error {
	_, err := s.DB.Exec("UPDATE containers SET status = ? WHERE id = ? AND user_id = ?", status, id, userID)
	return err
}

func (s *Store) TouchContainer(userID, id string) error {
	_, err := s.DB.Exec("UPDATE containers SET last_used_at = ? WHERE id = ? AND user_id = ?",
		time.Now().UnixMilli(), id, userID)
	return err
}

func (s *Store) DeleteContainer(userID, id string) error {
	res, err := s.DB.Exec("DELETE FROM containers WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// CountChatsUsingContainer counts non-archived chats referencing the container.
func (s *Store) CountChatsUsingContainer(userID, containerID string) (int, error) {
	var n int
	err := s.DB.QueryRow(
		"SELECT COUNT(*) FROM chats WHERE user_id = ? AND container_id = ?", userID, containerID).Scan(&n)
	return n, err
}

// IdleContainers returns containers idle longer than the given duration.
func (s *Store) IdleContainers(idleBefore time.Time) ([]model.Container, error) {
	rows, err := s.DB.Query(
		`SELECT id, user_id, name, backend, backend_ref, status, workdir, image, labels, created_at, last_used_at
		 FROM containers
		 WHERE status = 'running'
		   AND (last_used_at IS NULL AND created_at < ? OR last_used_at < ?)`,
		idleBefore.UnixMilli(), idleBefore.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Container
	for rows.Next() {
		var c model.Container
		var created int64
		var lastUsed sql.NullInt64
		if err := rows.Scan(&c.ID, &c.UserID, &c.Name, &c.Backend, &c.BackendRef, &c.Status,
			&c.Workdir, &c.Image, &c.Labels, &created, &lastUsed); err != nil {
			return nil, err
		}
		c.CreatedAt = timeFromMS(created)
		if lastUsed.Valid {
			t := timeFromMS(lastUsed.Int64)
			c.LastUsedAt = &t
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
