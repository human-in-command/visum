// RPC wrappers, SIM payload resolution, and bounded conversation/media caches for LiveBackend.
package bridge

import (
	"context"
	"io"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func (b *LiveBackend) ListConversations(ctx context.Context, folder gmproto.ListConversationsRequest_Folder, limit int64, cursor *gmproto.Cursor) (*gmproto.ListConversationsResponse, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	return cli.ListConversations(ctx, &gmproto.ListConversationsRequest{
		Count:  limit,
		Folder: folder,
		Cursor: cursor,
	})
}

func (b *LiveBackend) GetConversation(ctx context.Context, conversationID string) (*gmproto.Conversation, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	return cli.GetConversation(ctx, conversationID)
}

func (b *LiveBackend) GetOrCreateConversation(ctx context.Context, phone string) (*gmproto.Conversation, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	resp, err := cli.GetOrCreateConversation(ctx, &gmproto.GetOrCreateConversationRequest{
		Numbers: []*gmproto.ContactNumber{{
			MysteriousInt: 2,
			Number:        phone,
			Number2:       phone,
		}},
	})
	if err != nil {
		return nil, err
	}
	return resp.GetConversation(), nil
}

func (b *LiveBackend) FetchMessages(ctx context.Context, conversationID string, limit int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	return cli.FetchMessages(ctx, conversationID, limit, cursor)
}

func (b *LiveBackend) SendMessage(ctx context.Context, req *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	noRetryCtx := context.WithValue(ctx, noRetryOnSendContextKey{}, struct{}{})
	return cli.SendMessage(noRetryCtx, req)
}

func (b *LiveBackend) MarkRead(ctx context.Context, conversationID, messageID string) error {
	cli, err := b.activeClient()
	if err != nil {
		return err
	}
	return cli.MarkRead(ctx, conversationID, messageID)
}

func (b *LiveBackend) DownloadMedia(ctx context.Context, mediaID string, key []byte) (io.ReadCloser, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	return cli.DownloadMedia(ctx, mediaID, key)
}

func (b *LiveBackend) GetFullSizeImage(ctx context.Context, messageID, actionMessageID string) (*gmproto.Message, error) {
	cli, err := b.activeClient()
	if err != nil {
		return nil, err
	}
	return cli.GetFullSizeImage(ctx, messageID, actionMessageID)
}

// ResolveSIMPayload picks the best SIMPayload for outgoing messages on conv from conversation metadata or Settings.
func (b *LiveBackend) ResolveSIMPayload(conv *gmproto.Conversation) *gmproto.SIMPayload {
	if conv != nil {
		if sp := conv.GetSimCard().GetSIMData().GetSIMPayload(); sp != nil {
			return sp
		}
	}
	outgoingID := ""
	if conv != nil {
		outgoingID = conv.GetDefaultOutgoingID()
	}
	b.mu.RLock()
	cards := b.simCards
	b.mu.RUnlock()
	var fallback *gmproto.SIMPayload
	for _, card := range cards {
		if card == nil {
			continue
		}
		sp := card.GetSIMData().GetSIMPayload()
		if sp == nil {
			continue
		}
		if outgoingID != "" && card.GetSIMParticipant().GetID() == outgoingID {
			return sp
		}
		if card.GetSIMData().GetBool1() {
			fallback = sp
		} else if fallback == nil {
			fallback = sp
		}
	}
	if fallback != nil {
		return fallback
	}
	if conv != nil {
		var anyMe *gmproto.SIMPayload
		for _, p := range conv.GetParticipants() {
			if p == nil || !p.GetIsMe() || p.GetSimPayload() == nil {
				continue
			}
			if outgoingID != "" && p.GetID().GetParticipantID() == outgoingID {
				return p.GetSimPayload()
			}
			if anyMe == nil {
				anyMe = p.GetSimPayload()
			}
		}
		return anyMe
	}
	return nil
}

// CacheConversation stores one conversation in a bounded FIFO cache.
func (b *LiveBackend) CacheConversation(conv *gmproto.Conversation) {
	if conv == nil {
		return
	}
	id := conv.GetConversationID()
	if id == "" {
		id = conv.GetSomeKindOfGroupID().GetConversationID()
	}
	if id == "" {
		return
	}
	b.convMu.Lock()
	defer b.convMu.Unlock()
	if _, exists := b.convCache[id]; !exists {
		if len(b.convOrder) >= maxCachedConversations {
			evict := b.convOrder[0]
			b.convOrder = b.convOrder[1:]
			delete(b.convCache, evict)
		}
		b.convOrder = append(b.convOrder, id)
	}
	b.convCache[id] = conv
}

// CachedConversation returns the last cached conversation metadata for conversationID, or nil.
func (b *LiveBackend) CachedConversation(conversationID string) *gmproto.Conversation {
	b.convMu.RLock()
	defer b.convMu.RUnlock()
	return b.convCache[conversationID]
}

// RememberMedia stores server-side attachment decryption descriptors in a bounded in-memory cache.
func (b *LiveBackend) RememberMedia(descriptors []MediaDescriptor) {
	if len(descriptors) == 0 {
		return
	}
	b.mediaMu.Lock()
	defer b.mediaMu.Unlock()
	for _, d := range descriptors {
		k := MediaKey{
			ConversationID: d.ConversationID,
			MessageID:      d.MessageID,
			PartID:         d.PartID,
		}
		if _, exists := b.mediaCache[k]; !exists {
			if len(b.mediaOrder) >= maxCachedMedia {
				evict := b.mediaOrder[0]
				b.mediaOrder = b.mediaOrder[1:]
				delete(b.mediaCache, evict)
			}
			b.mediaOrder = append(b.mediaOrder, k)
		}
		b.mediaCache[k] = d
	}
}

// LookupMedia retrieves one cached server-side attachment descriptor.
func (b *LiveBackend) LookupMedia(key MediaKey) (MediaDescriptor, bool) {
	b.mediaMu.RLock()
	defer b.mediaMu.RUnlock()
	d, ok := b.mediaCache[key]
	return d, ok
}
