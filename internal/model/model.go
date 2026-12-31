// Package model holds the domain structs shared across packages.
package model

import "time"

type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
	CreatedAt    time.Time
}

type Session struct {
	ID         string
	UserID     string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	RevokedAt  *time.Time
	CSRFToken  string
}

// Container is the DB row for a runtime container. The executor package
// has its own runtime Container type; repos map between the two.
type Container struct {
	ID         string
	UserID     string
	Name       string
	Backend    string
	BackendRef string
	Status     string
	Workdir    string
	Image      string
	Labels     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

type Chat struct {
	ID          string
	UserID      string
	Title       string
	ContainerID *string
	Model       *string
	PiSessionID *string
	Archived    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Message content is stored as a JSON payload.
type Message struct {
	ID        string
	ChatID    string
	Role      string // user | assistant | tool | system
	Content   string // JSON payload
	TurnID    *string
	CreatedAt time.Time
}

// MessagePayload is the structured form of Message.Content.
type MessagePayload struct {
	Text   string         `json:"text"`
	Tool   string         `json:"tool,omitempty"`
	Output string         `json:"output,omitempty"`
	Extra  map[string]any `json:"extra,omitempty"`
}

type ModelInfo struct {
	Provider  string `json:"provider"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Reasoning bool   `json:"reasoning"`

	// PickerID is provider/id — what gets stored on chats.model.
	PickerID string `json:"picker_id"`
}

func NowMS() int64              { return time.Now().UnixMilli() }
func FromMS(ms int64) time.Time { return time.UnixMilli(ms) }

func (m ModelInfo) Display() string {
	if m.Name != "" {
		return m.Name
	}
	return m.PickerID
}
