package repo

import "fmt"

func messageBlockKey(owner, peer uint64) string {
	return fmt.Sprintf("message_block:%d:%d", owner, peer)
}

func (c *ConversationRepo) MessageBlockedBy(owner, peer uint64) (bool, error) {
	var blocked bool
	_, err := c.r.S.GetJSON(messageBlockKey(owner, peer), &blocked)
	return blocked, err
}

func (c *ConversationRepo) SetMessageBlock(owner, peer uint64, blocked bool) error {
	if owner == 0 || peer == 0 || owner == peer {
		return ErrConversationInput
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.r.S.PutJSON(messageBlockKey(owner, peer), blocked)
}

// Called under the same lock as sending and changes to block settings.
func (c *ConversationRepo) checkMessageBlock(a, b uint64) error {
	for _, pair := range [][2]uint64{{a, b}, {b, a}} {
		blocked, err := c.MessageBlockedBy(pair[0], pair[1])
		if err != nil {
			return err
		}
		if blocked {
			return ErrConversationBlocked
		}
	}
	return nil
}

type ConversationDraft struct {
	Recipient string `json:"recipient,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Body      string `json:"body,omitempty"`
}

func conversationDraftKey(owner, conversation uint64) string {
	return fmt.Sprintf("conversation_draft:%d:%d", owner, conversation)
}

func (c *ConversationRepo) authorizeDraft(owner, conversation uint64) error {
	if owner == 0 {
		return ErrConversationAccess
	}
	if conversation != 0 {
		conv, ok := c.Get(conversation)
		if !ok || !hasParticipant(conv.Participants, owner) {
			return ErrConversationAccess
		}
	}
	return nil
}

// Conversation zero is the new-message composer; other drafts are per conversation.
func (c *ConversationRepo) Draft(owner, conversation uint64) (ConversationDraft, error) {
	var draft ConversationDraft
	if err := c.authorizeDraft(owner, conversation); err != nil {
		return draft, err
	}
	_, err := c.r.S.GetJSON(conversationDraftKey(owner, conversation), &draft)
	return draft, err
}

func (c *ConversationRepo) SaveDraft(owner, conversation uint64, draft ConversationDraft) error {
	if err := c.authorizeDraft(owner, conversation); err != nil {
		return err
	}
	if conversation != 0 {
		draft.Recipient, draft.Subject = "", ""
	}
	if len(draft.Recipient) > 30 || len(draft.Subject) > 160 || len(draft.Body) > 20000 {
		return ErrConversationInput
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.r.S.PutJSON(conversationDraftKey(owner, conversation), draft)
}
