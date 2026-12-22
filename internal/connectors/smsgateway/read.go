// Unit reads of the SMS Gateway adapter: one conversation from the inbox, its 1-on-1 member derived from the E.164
// phone number with zero network calls, and the refusal of mail reads.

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

// ReadChat returns the messages of one SMS channel, oldest first, strictly after query.After when set.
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
	if len(kept) > limit {
		kept = kept[len(kept)-limit:]
	}
	return kept, nil
}

// ReadMail refuses: SMS Gateway has no mail.
func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

// ChatMembers returns the single E.164 member of a 1-on-1 SMS channel without making any network call.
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
