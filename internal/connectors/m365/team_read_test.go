package m365

import (
	"context"
	"net/http"
	"testing"
)

func TestReadTeamChannelMessage(t *testing.T) {
	const msgJSON = `{"id":"m1","messageType":"message","createdDateTime":"2026-10-16T09:59:04Z",
		"from":{"user":{"id":"u1","displayName":"Camille"}},"body":{"contentType":"text","content":"Hello team"}}`
	provider := &teams{answers: map[string]reply{
		"/teams/t1/channels/c1/messages/m1":            answer(http.StatusOK, msgJSON),
		"/teams/t1/channels/c1/messages/m0/replies/m1": answer(http.StatusOK, msgJSON),
		"/teams/t1/channels/c1/messages/deleted":       answer(http.StatusOK, `{"id":"deleted","deletedDateTime":"2026-10-16T10:00:00Z"}`),
	}}
	opened := openTeams(t, provider)

	got, err := opened.ReadTeamChannelMessage(context.Background(), "t1/c1", "m1", "")
	if err != nil || got == nil || got.Ref != "m1" || got.Body != "Hello team" || got.ReplyToRef != "" {
		t.Fatalf("root message: got %+v, err=%v", got, err)
	}
	replyMsg, err := opened.ReadTeamChannelMessage(context.Background(), "t1/c1", "m1", "m0")
	if err != nil || replyMsg == nil || replyMsg.ReplyToRef != "m0" {
		t.Fatalf("reply message: got %+v, err=%v", replyMsg, err)
	}
	deleted, err := opened.ReadTeamChannelMessage(context.Background(), "t1/c1", "deleted", "")
	if err != nil || deleted != nil {
		t.Fatalf("deleted message must answer nil, got %+v, err=%v", deleted, err)
	}
	invalid, err := opened.ReadTeamChannelMessage(context.Background(), "not-a-team-ref", "m1", "")
	if err != nil || invalid != nil {
		t.Fatalf("invalid channel ref must answer nil, got %+v, err=%v", invalid, err)
	}
}
