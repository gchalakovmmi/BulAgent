package repos

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/db"
	"github.com/gchalakovmmi/BulAgent/internal/model"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.OpenTemp()
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d)
}

func TestUserCRUD(t *testing.T) {
	s := newStore(t)
	n, err := s.CountUsers()
	if err != nil || n != 0 {
		t.Fatalf("expected 0 users, got %d (%v)", n, err)
	}
	u, err := s.CreateUser("alice", "hash1", "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := s.UserByUsername("alice")
	if err != nil || got == nil || got.ID != u.ID {
		t.Fatalf("lookup failed: %v %+v", err, got)
	}
	missing, err := s.UserByUsername("bob")
	if err != nil || missing != nil {
		t.Fatalf("missing user must be nil, got %+v (%v)", missing, err)
	}
	byID, err := s.UserByID(u.ID)
	if err != nil || byID == nil || byID.Username != "alice" {
		t.Fatalf("by id failed: %v %+v", err, byID)
	}
}

func TestChatCRUDAndScoping(t *testing.T) {
	s := newStore(t)
	u1, _ := s.CreateUser("u1", "h", "user")
	u2, _ := s.CreateUser("u2", "h", "user")

	c := &model.Chat{UserID: u1.ID, Title: "t1"}
	if err := s.CreateChat(c); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if c.ID == "" {
		t.Fatal("chat id must be generated")
	}

	got, err := s.GetChat(u1.ID, c.ID)
	if err != nil || got == nil {
		t.Fatalf("get own chat: %v %+v", err, got)
	}
	other, err := s.GetChat(u2.ID, c.ID)
	if err != nil || other != nil {
		t.Fatalf("other user must not see chat: %+v (%v)", other, err)
	}

	list, err := s.ListChats(u1.ID, false)
	if err != nil || len(list) != 1 || list[0].ID != c.ID {
		t.Fatalf("list: %v %+v", err, list)
	}
	empty, err := s.ListChats(u2.ID, false)
	if err != nil || len(empty) != 0 {
		t.Fatalf("u2 must see no chats: %+v (%v)", empty, err)
	}

	title := "renamed"
	if err := s.UpdateChat(u1.ID, c.ID, title, nil, nil, nil, nil); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ = s.GetChat(u1.ID, c.ID)
	if got.Title != title {
		t.Fatalf("title not updated: %q", got.Title)
	}

	archived := true
	if err := s.UpdateChat(u1.ID, c.ID, "", nil, nil, nil, &archived); err != nil {
		t.Fatalf("archive: %v", err)
	}
	active, _ := s.ListChats(u1.ID, false)
	if len(active) != 0 {
		t.Fatal("archived chat must not appear in active list")
	}
	all, _ := s.ListChats(u1.ID, true)
	if len(all) != 1 {
		t.Fatal("archived chat must appear when includeArchived")
	}

	if err := s.DeleteChat(u2.ID, c.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleting another user's chat must fail: %v", err)
	}
	if err := s.DeleteChat(u1.ID, c.ID); err != nil {
		t.Fatalf("delete own chat: %v", err)
	}
	gone, err := s.GetChat(u1.ID, c.ID)
	if err != nil || gone != nil {
		t.Fatalf("chat must be gone: %+v (%v)", gone, err)
	}
}

func TestMessageOrdering(t *testing.T) {
	s := newStore(t)
	u, _ := s.CreateUser("u", "h", "user")
	c := &model.Chat{UserID: u.ID, Title: "t"}
	_ = s.CreateChat(c)

	for _, role := range []string{"user", "assistant", "user"} {
		if err := s.AddMessage(&model.Message{ChatID: c.ID, Role: role, Content: `{"text":"x"}`}); err != nil {
			t.Fatalf("add: %v", err)
		}
	}
	msgs, err := s.ListMessages(c.ID)
	if err != nil || len(msgs) != 3 {
		t.Fatalf("messages: %v %+v", err, msgs)
	}
	for i := 1; i < len(msgs); i++ {
		if msgs[i].CreatedAt.Before(msgs[i-1].CreatedAt) {
			t.Fatal("messages not ordered by created_at")
		}
	}
	last, err := s.LastUserMessage(c.ID)
	if err != nil || last == nil || last.Role != "user" {
		t.Fatalf("last user message: %v %+v", err, last)
	}
}

func TestContainerScopingAndIdle(t *testing.T) {
	s := newStore(t)
	u1, _ := s.CreateUser("u1", "h", "user")
	u2, _ := s.CreateUser("u2", "h", "user")

	c := &model.Container{
		UserID: u1.ID, Name: "n1", Backend: "mock", BackendRef: "mock://x",
		Status: "running", Workdir: "/tmp/w1",
	}
	if err := s.CreateContainer(c); err != nil {
		t.Fatalf("create container: %v", err)
	}
	if c.ID == "" {
		t.Fatal("container id must be generated when empty")
	}

	got, err := s.GetContainer(u2.ID, c.ID)
	if err != nil || got != nil {
		t.Fatalf("other user must not see container: %+v (%v)", got, err)
	}

	if err := s.TouchContainer(u1.ID, c.ID); err != nil {
		t.Fatalf("touch: %v", err)
	}
	got, _ = s.GetContainer(u1.ID, c.ID)
	if got.LastUsedAt == nil {
		t.Fatal("last_used_at must be set after touch")
	}

	// Old running container with NULL last_used_at must be idle.
	old := &model.Container{
		UserID: u1.ID, Name: "old", Backend: "mock", BackendRef: "mock://y",
		Status: "running", Workdir: "/tmp/w2",
	}
	if err := s.CreateContainer(old); err != nil {
		t.Fatalf("create old: %v", err)
	}
	if _, err := s.DB.Exec("UPDATE containers SET created_at = ? WHERE id = ?",
		time.Now().Add(-2*time.Hour).UnixMilli(), old.ID); err != nil {
		t.Fatalf("age container: %v", err)
	}
	idle, err := s.IdleContainers(time.Now().Add(-30 * time.Minute))
	if err != nil {
		t.Fatalf("idle: %v", err)
	}
	found := false
	for _, ic := range idle {
		if ic.ID == old.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("old running container must be idle: %+v", idle)
	}

	n, err := s.CountChatsUsingContainer(u1.ID, c.ID)
	if err != nil || n != 0 {
		t.Fatalf("count chats: %d %v", n, err)
	}
	chat := &model.Chat{UserID: u1.ID, Title: "t", ContainerID: &c.ID}
	_ = s.CreateChat(chat)
	n, _ = s.CountChatsUsingContainer(u1.ID, c.ID)
	if n != 1 {
		t.Fatalf("expected 1 chat using container, got %d", n)
	}

	if err := s.DeleteContainer(u2.ID, c.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleting another user's container must fail: %v", err)
	}
	// In use → the HTTP layer refuses; the repo enforces the FK. Detach first.
	if _, err := s.DB.Exec("UPDATE chats SET container_id = NULL WHERE id = ?", chat.ID); err != nil {
		t.Fatalf("detach chat: %v", err)
	}
	if err := s.DeleteContainer(u1.ID, c.ID); err != nil {
		t.Fatalf("delete own: %v", err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	s := newStore(t)
	u, _ := s.CreateUser("u", "h", "user")
	sess, err := s.CreateSession(u.ID, time.Hour)
	if err != nil || sess.CSRFToken == "" {
		t.Fatalf("create session: %v (csrf %q)", err, sess.CSRFToken)
	}
	got, err := s.SessionByID(sess.ID)
	if err != nil || got == nil || got.CSRFToken != sess.CSRFToken {
		t.Fatalf("session lookup: %v %+v", err, got)
	}
	if err := s.TouchSession(sess.ID, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatalf("touch: %v", err)
	}
	if err := s.RevokeSession(sess.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	revoked, err := s.SessionByID(sess.ID)
	if err != nil || revoked != nil {
		t.Fatalf("revoked session must not resolve: %+v (%v)", revoked, err)
	}
	missing, err := s.SessionByID("nope")
	if err != nil || missing != nil {
		t.Fatalf("missing session must be nil: %+v (%v)", missing, err)
	}
}