package repos

import (
	"database/sql"
	"errors"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/model"
)

func (s *Store) CreateChat(c *model.Chat) error {
	c.ID = NewID()
	now := time.Now()
	c.CreatedAt = now
	c.UpdatedAt = now
	if c.Title == "" {
		c.Title = "New chat"
	}
	_, err := s.DB.Exec(
		`INSERT INTO chats (id, user_id, title, container_id, model, pi_session_id, archived, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		c.ID, c.UserID, c.Title, c.ContainerID, c.Model, c.PiSessionID, b2i(c.Archived),
		c.CreatedAt.UnixMilli(), c.UpdatedAt.UnixMilli())
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) GetChat(userID, id string) (*model.Chat, error) {
	c := &model.Chat{}
	var created, updated int64
	var containerID, model_, piSessionID sql.NullString
	var archived int
	err := s.DB.QueryRow(
		`SELECT id, user_id, title, container_id, model, pi_session_id, archived, created_at, updated_at
		 FROM chats WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&c.ID, &c.UserID, &c.Title, &containerID, &model_, &piSessionID, &archived, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.ContainerID = nullStr(containerID)
	c.Model = nullStr(model_)
	c.PiSessionID = nullStr(piSessionID)
	c.Archived = archived == 1
	c.CreatedAt = timeFromMS(created)
	c.UpdatedAt = timeFromMS(updated)
	return c, nil
}

func nullStr(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	v := s.String
	return &v
}

func (s *Store) ListChats(userID string, includeArchived bool) ([]model.Chat, error) {
	q := `SELECT id, user_id, title, container_id, model, pi_session_id, archived, created_at, updated_at
	      FROM chats WHERE user_id = ?`
	if !includeArchived {
		q += " AND archived = 0"
	}
	q += " ORDER BY updated_at DESC"
	rows, err := s.DB.Query(q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Chat
	for rows.Next() {
		var c model.Chat
		var created, updated int64
		var containerID, model_, piSessionID sql.NullString
		var archived int
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &containerID, &model_, &piSessionID, &archived, &created, &updated); err != nil {
			return nil, err
		}
		c.ContainerID = nullStr(containerID)
		c.Model = nullStr(model_)
		c.PiSessionID = nullStr(piSessionID)
		c.Archived = archived == 1
		c.CreatedAt = timeFromMS(created)
		c.UpdatedAt = timeFromMS(updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateChat(userID, id, title string, model_, piSessionID *string, containerID *string, archived *bool) error {
	sets := []string{"updated_at = ?"}
	args := []any{time.Now().UnixMilli()}
	if title != "" {
		sets = append(sets, "title = ?")
		args = append(args, title)
	}
	if model_ != nil {
		sets = append(sets, "model = ?")
		args = append(args, *model_)
	}
	if piSessionID != nil {
		sets = append(sets, "pi_session_id = ?")
		args = append(args, *piSessionID)
	}
	if containerID != nil {
		sets = append(sets, "container_id = ?")
		args = append(args, *containerID)
	}
	if archived != nil {
		sets = append(sets, "archived = ?")
		args = append(args, b2i(*archived))
	}
	args = append(args, id, userID)
	_, err := s.DB.Exec("UPDATE chats SET "+joinArgs(sets, ", ")+" WHERE id = ? AND user_id = ?", args...)
	return err
}

func joinArgs(parts []string, sep string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += sep
		}
		out += p
	}
	return out
}

func (s *Store) DeleteChat(userID, id string) error {
	if _, err := s.DB.Exec("DELETE FROM messages WHERE chat_id IN (SELECT id FROM chats WHERE id = ? AND user_id = ?)", id, userID); err != nil {
		return err
	}
	res, err := s.DB.Exec("DELETE FROM chats WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
