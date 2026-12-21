// The port for reading a single team channel message on demand (`lire_message_canal_equipe` of
// `assistant/connecteurs/m365/connecteur.py`).

package core

import "context"

// ConnectorTeamChannelRead reads one message (or reply) of a team channel on demand.
type ConnectorTeamChannelRead interface {
	ReadTeamChannelMessage(ctx context.Context, channelRef, messageRef, parentRef string) (*SourceMessage, error)
}
