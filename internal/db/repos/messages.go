package repos

import (
	"database/sql"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/model"
)

func (s *Store) AddMessage(m *model.Message) error {
	m.ID = NewID()
	m.CreatedAt = time.Now()
	_, err := s.DB.Exec(
		"INSERT INTO messages (id, chat_id, role, content, turn_id, created_at) VALUES (?,?,?,?,?,?)",
		m.ID, m.ChatID, m.Role, m.Content, m.TurnID, m.CreatedAt.UnixMilli())
	return err
}

func (s *Store) ListMessages(chatID string) ([]model.Message, error) {
	rows, err := s.DB.Query(
		`SELECT m.id, m.chat_id, m.role, m.content, m.turn_id, m.created_at
		 FROM messages m JOIN chats c ON c.id = m.chat_id
		 WHERE m.chat_id = ? ORDER BY m.created_at, m.id`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		var m model.Message
		var created int64
		var turnID sql.NullString
		if err := rows.Scan(&m.ID, &m.ChatID, &m.Role, &m.Content, &turnID, &created); err != nil {
			return nil, err
		}
		if turnID.Valid {
			v := turnID.String
			m.TurnID = &v
		}
		m.CreatedAt = timeFromMS(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

// LastUserMessage returns the most recent user message of a chat.
func (s *Store) LastUserMessage(chatID string) (*model.Message, error) {
	var m model.Message
	var created int64
	err := s.DB.QueryRow(
		`SELECT id, chat_id, role, content, turn_id, created_at FROM messages
		 WHERE chat_id = ? AND role = 'user' ORDER BY created_at DESC, id DESC LIMIT 1`, chatID).
		Scan(&m.ID, &m.ChatID, &m.Role, &m.Content, &m.TurnID, &created)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.CreatedAt = timeFromMS(created)
	return &m, nil
}
