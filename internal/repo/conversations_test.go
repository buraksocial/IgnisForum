package repo

import (
	"errors"
	"testing"

	"github.com/buraksocial/IgnisForum/internal/store"
)

func TestConversationPreferencesSurviveRestart(t *testing.T) {
	s, dir := openTestStore(t)
	c := New(s).Conversations
	conv, err := c.Create(10, 20, "Subject", "First")
	if err != nil {
		t.Fatal(err)
	}
	newDraft := ConversationDraft{Recipient: "reader", Body: "unsent new message"}
	replyDraft := ConversationDraft{Body: "unsent reply"}
	if err := c.SaveDraft(10, 0, newDraft); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveDraft(10, conv.ID, replyDraft); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveDraft(30, conv.ID, replyDraft); !errors.Is(err, ErrConversationAccess) {
		t.Fatalf("outsider draft write: %v", err)
	}
	if _, err := c.Draft(30, conv.ID); !errors.Is(err, ErrConversationAccess) {
		t.Fatalf("outsider draft read: %v", err)
	}
	if err := c.SetMessageBlock(10, 20, true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMessageBlock(20, 10, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := store.Open(store.OpenConfig{DataDir: dir, CacheSize: 4 << 20, MemtableSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	r := New(s2)
	s2.RebuildContent(r.Hooks)
	c = r.Conversations
	if got, err := c.Draft(10, 0); err != nil || got != newDraft {
		t.Fatalf("new draft after restart: %+v, %v", got, err)
	}
	if got, err := c.Draft(10, conv.ID); err != nil || got != replyDraft {
		t.Fatalf("reply draft after restart: %+v, %v", got, err)
	}
	if got, err := c.Draft(20, conv.ID); err != nil || got != (ConversationDraft{}) {
		t.Fatalf("peer read someone else's draft: %+v, %v", got, err)
	}
	if err := c.SetMessageBlock(10, 20, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reply(10, conv.ID, replyDraft.Body); !errors.Is(err, ErrConversationBlocked) {
		t.Fatalf("peer's surviving block ignored: %v", err)
	}
	if err := c.SetMessageBlock(20, 10, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reply(10, conv.ID, replyDraft.Body); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Draft(10, conv.ID); err != nil || got != (ConversationDraft{}) {
		t.Fatalf("sent reply retained a draft: %+v, %v", got, err)
	}
	if got, err := c.Draft(10, 0); err != nil || got != newDraft {
		t.Fatalf("reply changed the new-message draft: %+v, %v", got, err)
	}
}

func TestConversationUnreadAndPaginationAfterRestart(t *testing.T) {
	s, dir := openTestStore(t)
	c := New(s).Conversations
	conv, err := c.Create(10, 20, "Subject", "First")
	if err != nil {
		t.Fatal(err)
	}
	if c.UnreadCount(10) != 0 || c.UnreadCount(20) != 1 {
		t.Fatal("only recipient should have an unread conversation")
	}
	first, err := c.Messages(20, conv.ID, 0, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first page: %v, %v", first, err)
	}
	last, err := c.Reply(10, conv.ID, "Second")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.MarkRead(20, conv.ID, first[0].ID); err != nil {
		t.Fatal(err)
	}
	if !c.Unread(20, conv.ID) {
		t.Fatal("read cursor swallowed a newer message")
	}
	if _, err := c.MessageCount(30, conv.ID); err != ErrConversationAccess {
		t.Fatalf("outsider count: %v", err)
	}
	if err := c.MarkRead(30, conv.ID, last.ID); err != ErrConversationAccess {
		t.Fatalf("outsider mark: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := store.Open(store.OpenConfig{DataDir: dir, CacheSize: 4 << 20, MemtableSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	r := New(s2)
	s2.RebuildContent(r.Hooks)
	c = r.Conversations
	older, err := c.Messages(20, conv.ID, 1, 1)
	if err != nil || len(older) != 1 || older[0].ID != first[0].ID {
		t.Fatalf("older page: %v, %v", older, err)
	}
	if c.UnreadCount(20) != 1 {
		t.Fatal("unread index not restored")
	}
	if err := c.MarkRead(20, conv.ID, last.ID); err != nil {
		t.Fatal(err)
	}
	s2.RebuildContent(r.Hooks)
	if c.UnreadCount(20) != 0 || c.UnreadCount(10) != 0 {
		t.Fatal("rebuild revived read messages")
	}
}
