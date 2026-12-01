package repo

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/buraksocial/IgnisForum/internal/domain"
	"github.com/buraksocial/IgnisForum/internal/store"
)

var ErrConversationAccess = errors.New("conversation access denied")
var ErrConversationBlocked = errors.New("private messaging unavailable")
var ErrConversationInput = errors.New("invalid conversation input")

type ConversationRepo struct {
	r  *Repos
	mu sync.Mutex // serializes message ordering and read cursor mutations
}

func conversationUnreadKey(userID uint64) string {
	return fmt.Sprintf("idx:conversation_unread:%d", userID)
}
func conversationReadKey(userID, convID uint64) string {
	return fmt.Sprintf("conversation_read:%d:%d", userID, convID)
}

func (c *ConversationRepo) Count(userID uint64) int { return c.r.S.ZCard(userConversationsIdx(userID)) }
func (c *ConversationRepo) UnreadCount(userID uint64) int {
	return c.r.S.ZCard(conversationUnreadKey(userID))
}
func (c *ConversationRepo) Unread(userID, convID uint64) bool {
	_, ok := c.r.S.ZScoreOf(conversationUnreadKey(userID), convID)
	return ok
}

func (c *ConversationRepo) MessageCount(userID, convID uint64) (int, error) {
	conv, ok := c.Get(convID)
	if !ok || !hasParticipant(conv.Participants, userID) {
		return 0, ErrConversationAccess
	}
	return c.r.S.ZCard(conversationMessagesIdx(convID)), nil
}

// MarkRead advances only through a message actually shown to this participant.
func (c *ConversationRepo) MarkRead(userID, convID, through uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	conv, ok := c.Get(convID)
	if !ok || !hasParticipant(conv.Participants, userID) {
		return ErrConversationAccess
	}
	var msg domain.ConversationMessage
	if ok, err := c.r.S.GetJSON(keyConversationMessage(through), &msg); err != nil || !ok || msg.ConversationID != convID {
		return ErrConversationAccess
	}
	key := conversationReadKey(userID, convID)
	var cursor uint64
	if _, err := c.r.S.GetJSON(key, &cursor); err != nil {
		return err
	}
	if through > cursor {
		if err := c.r.S.PutJSON(key, through); err != nil {
			return err
		}
		cursor = through
	}
	idx := conversationUnreadKey(userID)
	if newest, ok := c.r.S.ZScoreOf(idx, convID); ok && newest <= float64(cursor) {
		c.r.S.ZRem(idx, convID)
	}
	return nil
}

func hasParticipant(ids []uint64, id uint64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func (c *ConversationRepo) Create(sender, recipient uint64, subject, body string) (*domain.Conversation, error) {
	subject, body = strings.TrimSpace(subject), strings.TrimSpace(body)
	if sender == 0 || recipient == 0 || sender == recipient || subject == "" || len(subject) > 160 || body == "" || len(body) > 20000 {
		return nil, ErrConversationInput
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkMessageBlock(sender, recipient); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id := c.r.S.NextID()
	c.r.S.MarkID(store.TypeConversation, id)
	conv := &domain.Conversation{ID: id, Participants: []uint64{sender, recipient}, Subject: subject, CreatedAt: now, UpdatedAt: now}
	if err := c.r.S.PutJSON(keyConversation(id), conv); err != nil {
		return nil, err
	}
	msgID := c.r.S.NextID()
	c.r.S.MarkID(store.TypeConvMessage, msgID)
	msg := &domain.ConversationMessage{ID: msgID, ConversationID: id, AuthorID: sender, Body: body, CreatedAt: now}
	if err := c.r.S.PutJSON(keyConversationMessage(msgID), msg); err != nil {
		return nil, err
	}
	c.index(conv, msg)
	c.r.S.Delete(conversationDraftKey(sender, 0))
	return conv, nil
}

func (c *ConversationRepo) Get(id uint64) (*domain.Conversation, bool) {
	var v domain.Conversation
	ok, err := c.r.S.GetJSON(keyConversation(id), &v)
	return &v, err == nil && ok && v.ID == id
}

func (c *ConversationRepo) List(userID uint64, offset, count int) []*domain.Conversation {
	ids := c.r.S.ZPage(userConversationsIdx(userID), offset, count)
	out := make([]*domain.Conversation, 0, len(ids))
	for _, id := range ids {
		if v, ok := c.Get(id); ok && hasParticipant(v.Participants, userID) {
			out = append(out, v)
		}
	}
	return out
}

func (c *ConversationRepo) Messages(userID, convID uint64, offset, count int) ([]*domain.ConversationMessage, error) {
	conv, ok := c.Get(convID)
	if !ok || !hasParticipant(conv.Participants, userID) {
		return nil, ErrConversationAccess
	}
	ids := c.r.S.ZPage(conversationMessagesIdx(convID), offset, count)
	out := make([]*domain.ConversationMessage, 0, len(ids))
	for _, id := range ids {
		var v domain.ConversationMessage
		if ok, err := c.r.S.GetJSON(keyConversationMessage(id), &v); err == nil && ok && v.ConversationID == convID {
			out = append(out, &v)
		}
	}
	return out, nil
}

func (c *ConversationRepo) Reply(userID, convID uint64, body string) (*domain.ConversationMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	conv, ok := c.Get(convID)
	if !ok || !hasParticipant(conv.Participants, userID) {
		return nil, ErrConversationAccess
	}
	body = strings.TrimSpace(body)
	if body == "" || len(body) > 20000 {
		return nil, ErrConversationInput
	}
	for _, peer := range conv.Participants {
		if peer != userID {
			if err := c.checkMessageBlock(userID, peer); err != nil {
				return nil, err
			}
		}
	}
	now := time.Now().UTC()
	id := c.r.S.NextID()
	c.r.S.MarkID(store.TypeConvMessage, id)
	msg := &domain.ConversationMessage{ID: id, ConversationID: convID, AuthorID: userID, Body: body, CreatedAt: now}
	if err := c.r.S.PutJSON(keyConversationMessage(id), msg); err != nil {
		return nil, err
	}
	conv.UpdatedAt = now
	if err := c.r.S.PutJSON(keyConversation(convID), conv); err != nil {
		return nil, err
	}
	c.index(conv, msg)
	c.r.S.Delete(conversationDraftKey(userID, convID))
	return msg, nil
}

func (c *ConversationRepo) index(conv *domain.Conversation, msg *domain.ConversationMessage) {
	for _, uid := range conv.Participants {
		c.indexLatest(userConversationsIdx(uid), conv.ID, msg.ID)
		if uid == msg.AuthorID {
			continue
		}
		var cursor uint64
		if _, err := c.r.S.GetJSON(conversationReadKey(uid, conv.ID), &cursor); err == nil && msg.ID > cursor {
			c.indexLatest(conversationUnreadKey(uid), conv.ID, msg.ID)
		}
	}
	c.r.S.ZAddIdx(conversationMessagesIdx(conv.ID), float64(msg.ID), msg.ID)
}

func (c *ConversationRepo) indexLatest(key string, convID, msgID uint64) {
	if score, ok := c.r.S.ZScoreOf(key, convID); !ok || score < float64(msgID) {
		c.r.S.ZAddIdx(key, float64(msgID), convID)
	}
}
func (c *ConversationRepo) rebuildMessageHook(_ string, blob []byte) {
	var v domain.ConversationMessage
	if c.r.S.DecodeJSON(blob, &v) != nil || v.ID == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if conv, ok := c.Get(v.ConversationID); ok && hasParticipant(conv.Participants, v.AuthorID) {
		c.index(conv, &v)
	}
}
