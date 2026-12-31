package core

import (
	"testing"
	"time"
)

func TestReplyAlreadySentAlertNeverBlocks(t *testing.T) {
	tr := englishTranslator(t)
	id := int64(2)
	seen := map[string]bool{}
	for _, reply := range []LaterReply{{}, {ProposalID: &id}, {Owner: true}, {Owner: true, Group: true}} {
		reply.At = "2026-12-24T10:00:00Z"
		alert := ReplyAlreadySentAlert(reply, time.UTC, tr)
		if alert.Blocks() || PublicAlertCode(alert.Code) != "reply_already_sent" || seen[alert.Text] {
			t.Errorf("%+v: got %+v", reply, alert)
		}
		seen[alert.Text] = true
	}
}
