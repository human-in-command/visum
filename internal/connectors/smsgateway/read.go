package smsgateway

import (
	"context"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func (c *Connector) resolveChannelRef(ref string) (chRef string, phone string, ok bool) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "", "", false
	}
	if tel, isPhone := c.phoneTarget(trimmed); isPhone {
		return RefPrefix + ":" + tel, tel, true
	}
	bare := withoutPrefix(trimmed)
	if bare == "" || wire.HasUnsafeRefChars(bare) {
		return "", "", false
	}
	return RefPrefix + ":" + bare, "", true
}

func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	chRef, _, ok := c.resolveChannelRef(query.Ref)
	if !ok {
		return nil, c.invalidTarget(query.Ref)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultReadChatLimit
	}
	limit = min(limit, maxReadChatLimit)
	after := ""
	if query.After != "" {
		after = instantISO(query.After)
	}
	rawMsgs, _, err := c.listInbox(ctx, after, 0, maxPages)
	if err != nil {
		return nil, err
	}
	msgs := normalizeMessages(rawMsgs, c.settings.defaultCountryCode)
	kept := make([]core.SourceMessage, 0, len(msgs))
	for _, msg := range msgs {
		if msg.ChannelRef != chRef {
			continue
		}
		if after != "" && msg.ReceivedAt <= after {
			continue
		}
		kept = append(kept, msg)
	}
	kept = wire.NotAfter(kept, query.Until)
	if len(kept) > limit {
		kept = kept[len(kept)-limit:]
	}
	return kept, nil
}

// ReadMail refuses: SMS Gateway has no mail.
func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

func (c *Connector) ChatMembers(_ context.Context, chatRef string) ([]core.SourcePerson, error) {
	_, phone, ok := c.resolveChannelRef(chatRef)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	if phone == "" {
		return nil, nil
	}
	return []core.SourcePerson{memberFromPhone(phone)}, nil
}
