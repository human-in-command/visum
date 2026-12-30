package notifier

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestKeyWakeCommandEnvironment(t *testing.T) {
	environ := []string{"PATH=/bin", "VISUM_CLIENT_KEY=a", "VISUM_SERVED_BY_SOCKET=1", "VISUM_SERVED_PEER_UID=1000",
		"VISUM_LANG=fr"}
	all := WithKeys(nil, conf(t), []core.KeyWakeCommand{{KeyID: 3, Command: "lab-agent"}}, nil, nil, translator(t))
	channel, _ := core.ChannelOf(all, 3)
	own, ok := channel.(*CommandNotifier)
	if !ok {
		t.Fatalf("channel of key 3: %T", channel)
	}
	if got, want := own.env(environ), []string{"PATH=/bin", "VISUM_LANG=fr"}; !slices.Equal(got, want) {
		t.Errorf("key wake environment %q, want %q", got, want)
	}
	if got := (&CommandNotifier{}).env(environ); got != nil {
		t.Errorf("the main wake inherits everything, got %q", got)
	}
}
