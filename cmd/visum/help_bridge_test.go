package main

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
)

// sampleOf decodes a JSON sample, failing the test when it is not JSON.
func sampleOf(t *testing.T, text string) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("sample %q is not JSON: %v", text, err)
	}
	return out
}

// TestBridgeHelpSamplesAreWhatTheClientDoes runs every sample of the page through the bridge client with a stand-in
// runner: the request the client writes is the sample, and the sample reply is accepted.
func TestBridgeHelpSamplesAreWhatTheClientDoes(t *testing.T) {
	conf, err := core.ParseINI([]byte(bridgeConfigExample))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]bridgeAction{}
	for _, action := range bridgeActions {
		byName[action.name] = action
	}
	var seen string
	client := bridge.New(conf, func(_ context.Context, _ []string, input string, _ time.Duration) (bridge.RunResult, error) {
		seen = input
		return bridge.RunResult{Stdout: byName[sampleOf(t, input).(map[string]any)["action"].(string)].reply}, nil
	})
	ctx := context.Background()
	one := 1
	runs := map[string]func() error{
		"wake": func() error { return client.Notify(ctx, "2 new messages need you") },
		"post": func() error {
			_, err := client.Post(ctx, "10", "Report: 3 messages sent", bridge.PostOptions{Summary: "3 sent"})
			return err
		},
		"ask": func() error {
			_, err := client.Ask(ctx, "10", "Send this reply?", bridge.AskOptions{Options: []string{"yes", "no"},
				Recommended: &one, Summary: "Send reply?", To: "owner@example.com"})
			return err
		},
		"read": func() error {
			message, found, err := client.Read(ctx, "10", core.IntValue(4821))
			if err == nil && (!found || message.Kind != core.ValueObject) {
				t.Errorf("the sample read reply must hold a message")
			}
			return err
		},
	}
	for _, action := range bridgeActions {
		run, known := runs[action.name]
		if !known {
			t.Fatalf("action %s has no check", action.name)
		}
		if err := run(); err != nil {
			t.Errorf("%s: the sample reply is refused: %v", action.name, err)
		}
		if !reflect.DeepEqual(sampleOf(t, seen), sampleOf(t, action.request)) {
			t.Errorf("%s: the client writes %s, the page says %s", action.name, seen, action.request)
		}
	}
	if len(bridgeActions) != 4 {
		t.Errorf("the contract has four actions, the page shows %d", len(bridgeActions))
	}
	sampleOf(t, bridgeFailureReply)
}

// TestBridgeHelpConfigurationIsComplete: the block of the page parses, holds nothing unknown and misses nothing.
func TestBridgeHelpConfigurationIsComplete(t *testing.T) {
	conf, err := core.ParseINI([]byte(bridgeConfigExample))
	if err != nil {
		t.Fatal(err)
	}
	if unknown := core.UnknownSettings(conf); len(unknown) != 0 {
		t.Errorf("the example holds unknown settings: %+v", unknown)
	}
	if missing := core.BridgeMissingKeys(conf); len(missing) != 0 {
		t.Errorf("the example misses %v", missing)
	}
}

// TestBridgeHelpPageIsInBothLanguages renders the page in English and in French: every key of the block is explained,
// no key falls back to its name, and no line runs past the help width but the JSON samples.
func TestBridgeHelpPageIsInBothLanguages(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		page := renderBridgeHelp(tr)
		for _, want := range []string{"[bridge] cmd", "owner_channel", "owner_author", "timeout_s", "commande_reveil",
			"help bridge", `"action": "wake"`, `"action": "post"`, `"action": "ask"`, `"action": "read"`} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the page misses %q", lang, want)
			}
		}
		for _, line := range strings.Split(page, "\n") {
			if strings.HasPrefix(line, "help.") || strings.Contains(line, "help.bridge.") {
				t.Errorf("%s: a text key is shown as is: %q", lang, line)
			}
			if len(line) > helpWidth+8 && !strings.HasPrefix(strings.TrimSpace(line), "stdin:") &&
				!strings.HasPrefix(strings.TrimSpace(line), "stdout:") {
				t.Errorf("%s: line over the width: %q", lang, line)
			}
		}
		if topics := renderHelpTopics(tr); !strings.Contains(topics, "bridge") {
			t.Errorf("%s: the topic list misses bridge: %q", lang, topics)
		}
	}
}
