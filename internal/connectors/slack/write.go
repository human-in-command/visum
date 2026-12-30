// Guarded outbound chat writes for Slack: Permit first, never replayed.
package slack

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const chatPostMessageMethod = "chat.postMessage"

var mrkdwnEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

type postMessagePayload struct {
	Channel  string `json:"channel"`
	Text     string `json:"text"`
	ThreadTS string `json:"thread_ts,omitempty"`
}

type postMessageReply struct {
	slackReply
	TS string `json:"ts"`
}

func (c *Connector) SendChat(
	ctx context.Context, authorization core.WriteAuthorization, message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	if message.HTML || len(message.Images) > 0 {
		return core.WriteReceipt{}, c.unsupported()
	}
	if !c.settings.directSend {
		return core.WriteReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.slack.send_disabled"),
		}
	}
	channelID, threadTS, ok := parseSendTarget(message.ChatRef)
	if !ok {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	text := mrkdwnEscaper.Replace(message.Body)
	if strings.TrimSpace(message.Body) == "" || utf8.RuneCountInString(text) > MaxTextRunes {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}

	payload := postMessagePayload{Channel: channelID, Text: text, ThreadTS: threadTS}
	var reply postMessageReply
	status, err := c.postWriteJSON(ctx, chatPostMessageMethod, payload, &reply)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	if !isValidTS(reply.TS) {
		return core.WriteReceipt{}, c.unreadableReply(chatPostMessageMethod, status, true)
	}
	return core.WriteReceipt{
		Status:     status,
		MessageRef: messageRef(channelID, reply.TS),
	}, nil
}

func (c *Connector) SendOwnerMail(
	_ context.Context, authorization core.WriteAuthorization, _ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}
