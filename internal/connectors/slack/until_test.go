package slack

import (
	"context"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestReadChatStopsAtUntil(t *testing.T) {
	c, _ := openOnChannel(t, &fakeChannel{history: append([]slackMessage{said(-500, "target")}, run(-100, 25, "later")...)})
	instant := func(offset int64) string { return core.ToUTCISO(time.Unix(testNow+offset, 0).UTC()) }
	got, err := c.ReadChat(context.Background(),
		core.ChatQuery{Ref: "sl:C_1", After: instant(-501), Until: instant(-499), Limit: 20})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 1 || got[0].Body != "target" {
		t.Fatalf("messages = %q", bodies(got))
	}
}
