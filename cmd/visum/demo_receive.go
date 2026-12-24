// `visum demo --receive work|home`: a fictional message arrives in the trial database of `--two-spaces`. It goes
// through the collection pass of a real message, so the wake-up it raises follows the subscriptions, the reach and the
// wake commands of the client keys. It opens no other file than the trial database and calls no provider.

//nolint:misspell // the SQL names and internal French values shared with Python are French, byte for byte
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// demoArrival is the conversation a fictional message arrives in, for one account of the two-spaces trial.
type demoArrival struct {
	chatRef, title, author, mail, text string
}

var demoArrivals = map[string]demoArrival{
	demoWorkAccount: {"chat-daniel", "Daniel Okafor", "Daniel Okafor", "daniel.okafor@brightwater-foods.example",
		"One more question before Monday: can the board see the dashboard from their phones?"},
	demoHomeAccount: {"chat-nina", "Nina Morgan", "Nina Morgan", "nina@morgan.example",
		"Also, could you bring the photo album on Saturday?"},
}

// demoMessageAge is how long ago the arriving message was written: past the calm delay, so it wakes at once.
const demoMessageAge = (core.CalmMinutes + 1) * time.Minute

// demoArrivalMessage is the message as the source would give it. Pure.
func demoArrivalMessage(arrival demoArrival, text string, now time.Time) core.SourceMessage {
	if text == "" {
		text = arrival.text
	}
	return core.SourceMessage{
		ChannelRef: arrival.chatRef,
		Ref:        fmt.Sprintf("demo-received-%d", now.UnixNano()),
		Author:     core.SourcePerson{Name: arrival.author, Mail: arrival.mail},
		ReceivedAt: core.ToUTCISO(now.Add(-demoMessageAge)),
		Body:       text,
	}
}

// demoSource is the trial connector with one message waiting.
type demoSource struct {
	core.ConnectorRead
	channel core.SourceChannel
	message core.SourceMessage
}

// Collect gives the waiting message.
func (s demoSource) Collect(_ context.Context, request core.CollectRequest) (core.Collection, error) {
	return core.Collection{Channels: []core.SourceChannel{s.channel}, Messages: []core.SourceMessage{s.message},
		Cursors: request.Cursors}, nil
}

// receiveDemo delivers one message to an account of an existing two-spaces trial database.
func receiveDemo(rt runtimeConfig, folder, account, text string) (core.Value, core.Failure) {
	ctx := context.Background()
	refused := func(reason string) (core.Value, core.Failure) {
		return core.Value{}, &core.AppError{Code: "usage", Reason: reason}
	}
	arrival, known := demoArrivals[account]
	if !known {
		return refused(rt.tr.T("msg.demo.receive_account", core.StringParam("comptes",
			demoWorkAccount+", "+demoHomeAccount)))
	}
	target := demoDBPath(folder)
	// the trial mark below is the guard: a rehearsal may well name the trial database in ASSISTANT_DB
	if _, err := os.Stat(target); err != nil {
		return refused(rt.tr.T("msg.demo.no_two_spaces", core.StringParam("chemin", target)))
	}
	if trial, err := isTrialDatabase(ctx, target); err != nil || !trial {
		return refused(rt.tr.T("msg.demo.not_a_demo", core.StringParam("chemin", target)))
	}
	db, err := store.OpenDepot(ctx, target)
	if err != nil {
		return refused(err.Error())
	}
	defer func() { _ = db.Close() }()
	var accountID, spaceID int64
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		var qerr error
		if accountID, qerr = ops.QueryInt64(ctx, "SELECT COALESCE(MAX(id), 0) FROM compte WHERE slug=?",
			account); qerr != nil || accountID == 0 {
			return qerr
		}
		spaceID, qerr = ops.QueryInt64(ctx, "SELECT espace_id FROM compte WHERE id=?", accountID)
		return qerr
	}); err != nil {
		return refused(err.Error())
	}
	if accountID == 0 {
		return refused(rt.tr.T("msg.demo.no_two_spaces", core.StringParam("chemin", target)))
	}

	now := time.Now().UTC()
	conf := core.DemoINI(rt.lang, rt.conf.Opt("general", "fuseau"))
	native := nativeRead{rt: rt, db: db, conf: conf, now: now}
	wake, err := withKeyChannels(ctx, native, nil)
	if err != nil {
		return refused(err.Error())
	}
	trialConnector, err := demo.Open(connectors.Environment{Translator: rt.tr})
	if err != nil {
		return refused(err.Error())
	}
	message := demoArrivalMessage(arrival, text, now)
	source := demoSource{ConnectorRead: trialConnector, message: message,
		channel: core.SourceChannel{Ref: arrival.chatRef, Type: "chat_1a1", Title: arrival.title}}
	result, err := db.RunCollection(ctx, source, demoPassConfig(rt, accountID, spaceID, wake))
	if err != nil {
		return refused(err.Error())
	}
	if result.Error != "" {
		return refused(result.Error)
	}
	var messageID int64
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		var qerr error
		messageID, qerr = ops.QueryInt64(ctx, "SELECT COALESCE(MAX(id), 0) FROM message WHERE ref_message=?", message.Ref)
		return qerr
	}); err != nil {
		return refused(err.Error())
	}
	if messageID == 0 { // the collection keeps nothing from a sealed person (#931)
		return refused(rt.tr.T("msg.demo.sealed_sender", core.StringParam("nom", message.Author.Name)))
	}
	wakeups, _ := collectReport(result).Get("reveils") //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "account", Value: core.StringValue(account)},
		core.Field{Key: "message_id", Value: core.IntValue(messageID)},
		core.Field{Key: "wakeups", Value: wakeups},
	)), nil
}

// demoPassConfig is the pass of the arrival: open at every hour, so the trial wakes whenever it is tried.
func demoPassConfig(rt runtimeConfig, accountID, spaceID int64, wake core.WakeupNotifier) store.PassConfig {
	return store.PassConfig{
		Mode: "reel", AccountID: &accountID, SpaceID: &spaceID, WindowStartHour: 0, WindowEndHour: 24,
		Location: rt.loc, Translator: rt.tr, Notifier: wake,
		Now: func() string { return core.ToUTCISO(time.Now()) },
	}
}
