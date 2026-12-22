// Pure tests of the wake-up subscriptions on the command line (visum#433): the options of both verbs, the public names
// of the reasons, and the answer. No SQLite database is opened.

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestClientKeySubscribeArgumentParsing(t *testing.T) {
	parsed := parseClientKeyLeaf(t, "subscribe", "3", "--account", "work-mail", "--topic", "boiler", "--reason", "owner",
		"--reason", "topic_to_scope", "--space", "lab")
	if parsed.errReason != "" || len(parsed.unknown) != 0 || parsed.posInt(0) != 3 {
		t.Fatalf("subscribe: %+v", parsed)
	}
	if got := parsed.all("motif"); !slices.Equal(got, []string{core.WakeupOwner, core.WakeupTopicToScope}) {
		t.Errorf("reasons are read by their public name: %v", got)
	}
	if strings.Join(parsed.all("sujet"), ",") != "boiler" || strings.Join(parsed.all("compte"), ",") != "work-mail" { //nolint:misspell // internal dest names
		t.Errorf("targets: %+v", parsed)
	}
	if parsed := parseClientKeyLeaf(t, "subscribe", "3", "--reason", "whim"); parsed.errReason == "" {
		t.Error("an unknown reason is accepted")
	}
	if parsed := parseClientKeyLeaf(t, "subscribe", "--space", "lab"); parsed.errReason == "" {
		t.Error("a subscription without a key is accepted")
	}
	if parsed := parseClientKeyLeaf(t, "unsubscribe", "3", "--all"); !parsed.flag("all") {
		t.Errorf("unsubscribe --all: %+v", parsed)
	}
}

func TestSubscriptionAnswerNamesTargets(t *testing.T) {
	row := func(axis, reason, name string) store.WakeSubscriptionRow {
		return store.WakeSubscriptionRow{WakeupSubscription: core.WakeupSubscription{KeyID: 3, Axis: axis, Reason: reason}, Name: name}
	}
	text, err := core.EncodeJSON(subscriptionData(store.SubscriptionChange{
		Key: store.ClientKeyRecord{ID: 3, Label: "lab-agent", Prefix: "AbCd1234"}, Returned: 2,
		Changed: make([]core.WakeupSubscription, 1),
	}, "removed", []store.WakeSubscriptionRow{row(core.SubscriptionSpace, "", "lab"),
		row(core.SubscriptionReason, core.WakeupOwner, core.WakeupOwner)}), false)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":3,"label":"lab-agent","prefix":"AbCd1234","removed":1,"wakeups_returned":2,` +
		`"subscriptions":{"accounts":[],"spaces":["lab"],"topics":[],"reasons":["owner"]}}`
	if text != want {
		t.Errorf("got %s\nwant %s", text, want)
	}
}
