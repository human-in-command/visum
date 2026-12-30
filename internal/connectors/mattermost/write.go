// Guarded outbound chat writes for Mattermost: Permit first, never replayed.
package mattermost

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const postsPath = "/posts"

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
			Reason: c.tr.M("msg.mattermost.send_disabled"),
		}
	}
	channelID, rootID, ok := parseSendTarget(message.ChatRef)
	if !ok {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}
	if strings.TrimSpace(message.Body) == "" || utf8.RuneCountInString(message.Body) > MaxTextRunes {
		return core.WriteReceipt{}, c.invalidTarget(message.ChatRef)
	}

	payload := struct {
		ChannelID string `json:"channel_id"`
		Message   string `json:"message"`
		RootID    string `json:"root_id,omitempty"`
	}{
		ChannelID: channelID,
		Message:   message.Body,
		RootID:    rootID,
	}

	var reply struct {
		ID string `json:"id"`
	}
	status, err := c.postWriteJSON(ctx, postsPath, payload, &reply)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	postID := strings.TrimSpace(reply.ID)
	if !isValidID(postID) {
		return core.WriteReceipt{}, c.unreadableReply(http.MethodPost, postsPath, status, true)
	}
	return core.WriteReceipt{
		Status:     status,
		MessageRef: messageRef(channelID, postID),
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
