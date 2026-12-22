// Tests of the channel of each client key (visum#433), with stand-ins: no process is started.

package notifier

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestEachKeyRunsItsOwnCommand(t *testing.T) {
	var ran [][]string
	run := func(_ context.Context, argv []string, _ time.Duration) (CommandResult, error) {
		ran = append(ran, argv)
		return CommandResult{}, nil
	}
	c := conf(t, "notification", "mode", "command", "notification", "commande_reveil", "main-agent")
	main, err := New(c, Options{Translator: translator(t), CommandRun: run})
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[int64]*fakeWakeHost{}
	hostOf := func(keyID int64) core.WakeHost {
		hosts[keyID] = &fakeWakeHost{}
		return hosts[keyID]
	}
	all := WithKeys(main, c, []core.KeyWakeCommand{{KeyID: 3, Command: "lab-agent --quiet"},
		{KeyID: 5, Command: "home-agent", Detach: true}}, run, hostOf, translator(t))
	for _, want := range []struct {
		keyID int64
		own   bool
	}{{core.MainWakeupKey, false}, {3, true}, {4, false}, {5, true}} {
		channel, own := core.ChannelOf(all, want.keyID)
		if own != want.own {
			t.Errorf("key %d: own channel %v", want.keyID, own)
		}
		if _, _, err := channel.Wake(context.Background(), "wakeup 1: urgent"); err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{{"main-agent", "wakeup 1: urgent"}, {"lab-agent", "--quiet", "wakeup 1: urgent"},
		{"main-agent", "wakeup 1: urgent"}}
	if !reflect.DeepEqual(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}
	if got := hosts[5].started; len(got) != 1 || got[0][0] != "home-agent" {
		t.Errorf("the detached command of key 5: %q", got)
	}
}

func TestWithKeysWithoutKeyIsTheMainChannel(t *testing.T) {
	if got := WithKeys(nil, conf(t), nil, nil, nil, translator(t)); got != nil {
		t.Errorf("no channel and no key: %v", got)
	}
}

func TestAKeyIsWokenWithoutAMainChannel(t *testing.T) {
	ran := 0
	run := func(context.Context, []string, time.Duration) (CommandResult, error) {
		ran++
		return CommandResult{}, nil
	}
	all := WithKeys(nil, conf(t), []core.KeyWakeCommand{{KeyID: 3, Command: "lab-agent"}}, run, nil, translator(t))
	if channel, own := core.ChannelOf(all, core.MainWakeupKey); channel != nil || own {
		t.Errorf("the main path has no channel: %v, %v", channel, own)
	}
	channel, _ := core.ChannelOf(all, 3)
	if ok, _, err := channel.Wake(context.Background(), "wakeup 1: urgent"); !ok || err != nil || ran != 1 {
		t.Errorf("key 3: %v, %v, runs %d", ok, err, ran)
	}
}
