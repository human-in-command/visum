package core

import "context"

type ConnectorTeamChannelRead interface {
	ReadTeamChannelMessage(ctx context.Context, channelRef, messageRef, parentRef string) (*SourceMessage, error)
}
