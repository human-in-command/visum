// Pure tests of the delivery per client key (visum#433).

package core

import (
	"context"
	"errors"
	"testing"
)

func TestConsoleOnlyRefusesEveryKeyAndTheSocket(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	if err := ConsoleOnly("", false, tr); err != nil {
		t.Errorf("the owner's terminal is refused: %v", err)
	}
	for _, c := range []struct {
		key    string
		served bool
	}{{"vk_any", false}, {"", true}, {"vk_any", true}} {
		var refused *AppError
		if err := ConsoleOnly(c.key, c.served, tr); !errors.As(err, &refused) || refused.Code != CodeConsoleOnly {
			t.Errorf("%+v: got %v, want %s", c, err, CodeConsoleOnly)
		}
	}
}

func TestKeyCardPrefix(t *testing.T) {
	for label, want := range map[string]string{"": "", "  ": "", "lab-agent": "[lab-agent] "} {
		if got := KeyCardPrefix(label); got != want {
			t.Errorf("%q: got %q, want %q", label, got, want)
		}
	}
}

type plainChannel struct{}

func (plainChannel) Wake(context.Context, string) (bool, string, error) { return true, "", nil }

func TestChannelOfAPlainNotifierIsTheMainOne(t *testing.T) {
	if channel, own := ChannelOf(plainChannel{}, 3); channel != (plainChannel{}) || own {
		t.Errorf("got %v, %v", channel, own)
	}
}
