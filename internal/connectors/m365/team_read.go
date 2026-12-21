// On-demand single-message read of a Teams team channel (ported from `lire_message_canal_equipe` of
// `assistant/connecteurs/m365/connecteur.py`).

package m365

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorTeamChannelRead = (*Connector)(nil)

// ReadTeamChannelMessage reads one message (or reply) of a team channel from Graph.
func (c *Connector) ReadTeamChannelMessage(ctx context.Context, channelRef, messageRef,
	parentRef string) (*core.SourceMessage, error) {
	team, channel, ok := teamChannel(channelRef)
	if !ok || isBlankID(messageRef) {
		return nil, nil
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	path := teamChannelPath(team, channel) + "/"
	if !isBlankID(parentRef) {
		path += escapeID(parentRef) + "/replies/"
	}
	path += escapeID(messageRef)
	var raw graphChatMessage
	if err := c.graph.get(ctx, path, nil, &raw); err != nil {
		return nil, err
	}
	if !raw.written() {
		return nil, nil
	}
	msg := raw.message(owner, channelRef, parentRef)
	return &msg, nil
}
