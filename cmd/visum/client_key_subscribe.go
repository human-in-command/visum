// The wake-up subscriptions of a client key on the command line (visum#433): `client-key subscribe ID` and
// `client-key unsubscribe ID` name the accounts, spaces, topics and wake-up reasons a key is woken for, and
// `client-key list` shows them. What no key takes keeps waking the main path, and a key with no subscription changes
// nothing. Like the rest of `client-key`, these run on the owner's terminal, or through the Visum socket with an
// `admin` key (#795).

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// clientKeySubscriptionOptions are the options that name the targets of a subscription, each repeatable.
func clientKeySubscriptionOptions() []optDecl {
	return append(withHelp(clientKeyReachOptions(), map[string]string{
		"--space":   "arg.cle-client abonner.espace", //nolint:misspell // message key
		"--account": "arg.cle-client abonner.compte", //nolint:misspell // message key
	}),
		optDecl{flag: "--topic", dest: "sujet", kind: optAppendText, help: "arg.cle-client abonner.sujet"}, //nolint:misspell // internal dest name
		optDecl{flag: "--reason", dest: "motif", kind: optAppendChoice, choices: core.SubscriptionReasons,
			help: "arg.cle-client abonner.motif"},
	)
}

// clientKeySubscribeDecl is the native `client-key subscribe <id> [--space S]… [--account A]… [--topic T]… [--reason R]…`.
func clientKeySubscribeDecl() verbDecl {
	return verbDecl{
		internal: "cle-client abonner",
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.id-cle-client"}},
			options:     clientKeySubscriptionOptions(),
		},
		native: clientKeySubscribeVerb,
	}
}

// clientKeyUnsubscribeDecl is the native `client-key unsubscribe <id> [the same options] | --all`.
func clientKeyUnsubscribeDecl() verbDecl {
	return verbDecl{
		internal: "cle-client desabonner",
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.id-cle-client"}},
			options: append(clientKeySubscriptionOptions(),
				optDecl{flag: "--all", dest: "all", kind: optFlag, help: "arg.cle-client desabonner.all"}),
		},
		native: clientKeyUnsubscribeVerb,
	}
}

// subscriptionsAsked resolves the targets of a call. The refusal, when one is not found or is ambiguous, is already
// written: done is true and code is the exit.
func subscriptionsAsked(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (asked []core.WakeupSubscription, code int, done bool) {
	keyID := v.posInt(0)
	spaces, accounts, code, done := clientKeyReachIDs(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return nil, code, true
	}
	add := func(axis string, ids []int64) {
		for _, id := range ids {
			asked = append(asked, core.WakeupSubscription{KeyID: keyID, Axis: axis, TargetID: id})
		}
	}
	add(core.SubscriptionSpace, spaces)
	add(core.SubscriptionAccount, accounts)
	for _, ref := range v.all("sujet") { //nolint:misspell // internal dest name
		id, refusal, err := resolveRuleTopic(native, ref)
		if refusal != nil {
			return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
		}
		if err != nil {
			return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
		}
		add(core.SubscriptionTopic, []int64{id})
	}
	for _, reason := range v.all("motif") {
		asked = append(asked, core.WakeupSubscription{KeyID: keyID, Axis: core.SubscriptionReason, Reason: reason})
	}
	return asked, 0, false
}

// clientKeySubscribeVerb answers `client-key subscribe`. A target the key's reach keeps from ever waking it is
// recorded all the same, since the owner may widen the reach later, and told in a warning.
func clientKeySubscribeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	asked, code, done := subscriptionsAsked(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	if len(asked) == 0 {
		return failUsage(native, internal, tr.T("msg.client_key.subscribe_usage"), wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	change, err := native.db.SubscribeClientKey(ctx, v.posInt(0), asked, v.globals.actor)
	if err != nil {
		return clientKeyChangeFailure(native, internal, v.posInt(0), "msg.client_key.revoked_subscription", err, wantJSON,
			stdout, stderr)
	}
	reach, err := native.db.ResolveClientKeyReach(ctx, change.Key.ID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	var warnings []string
	if silent := core.SubscriptionsOutOfReach(asked, reach); len(silent) > 0 {
		warnings = append(warnings, tr.T("msg.client_key.subscription_out_of_reach",
			core.IntParam("n", int64(len(silent))), core.StringParam("label", change.Key.Label)))
	}
	return subscriptionAnswer(native, internal, change, "added", warnings, wantJSON, stdout, stderr)
}

// clientKeyUnsubscribeVerb answers `client-key unsubscribe`.
func clientKeyUnsubscribeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	asked, code, done := subscriptionsAsked(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	if v.flag("all") == (len(asked) > 0) {
		return failUsage(native, internal, native.rt.tr.T("msg.client_key.unsubscribe_usage"), wantJSON, stdout, stderr)
	}
	change, err := native.db.UnsubscribeClientKey(context.Background(), v.posInt(0), asked, v.flag("all"), v.globals.actor)
	if err != nil {
		return clientKeyChangeFailure(native, internal, v.posInt(0), "msg.client_key.revoked_subscription", err, wantJSON,
			stdout, stderr)
	}
	return subscriptionAnswer(native, internal, change, "removed", checkpointReturnWarnings(native, change.Shared),
		wantJSON, stdout, stderr)
}

// checkpointReturnWarnings tells the owner that the shared checkpoint moved back, to when and why (visum#912).
func checkpointReturnWarnings(native nativeRead, moved *store.CheckpointReturn) []string {
	switch {
	case moved == nil:
		return nil
	case moved.At == nil:
		return []string{native.rt.tr.T("msg.client_key.checkpoint_returned_none")}
	}
	at := *moved.At
	if parsed, err := core.ParseUTC(at); err == nil {
		at = core.ToLocal(parsed, native.rt.loc).Format("2006-01-02 15:04")
	}
	return []string{native.rt.tr.T("msg.client_key.checkpoint_returned", core.StringParam("date", at))}
}

// clientKeyChangeFailure words the failure of a change on one key: not found, revoked (revokedKey is its message), or
// anything else.
func clientKeyChangeFailure(native nativeRead, internal string, id int64, revokedKey string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return failCode(native, internal, "introuvable", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.not_found", core.IntParam("id", id)), wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrClientKeyRevoked):
		return failCode(native, internal, "etat_conflit", //nolint:misspell // internal error code, translated at the boundary
			tr.T(revokedKey, core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	return clientKeyRuleFailure(native, internal, err, wantJSON, stdout, stderr)
}

// subscriptionAnswer is the answer of both verbs: the key, how many rows changed (under count) and what it is
// subscribed to now.
func subscriptionAnswer(native nativeRead, internal string, change store.SubscriptionChange, count string,
	warnings []string, wantJSON bool, stdout, stderr io.Writer) int {
	all, err := native.db.WakeSubscriptions(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, subscriptionData(change, count, all[change.Key.ID]), warnings, wantJSON, stdout, stderr)
}

func subscriptionData(change store.SubscriptionChange, count string, rows []store.WakeSubscriptionRow) core.Value {
	return objectOf(
		fld("id", core.IntValue(change.Key.ID)),
		fld("label", core.StringValue(change.Key.Label)),
		fld("prefix", core.StringValue(change.Key.Prefix)),
		fld(count, core.IntValue(int64(len(change.Changed)))),
		fld("wakeups_returned", core.IntValue(change.Returned)),
		fld("subscriptions", subscriptionsValue(rows)),
	)
}

// subscriptionsValue is what a key is subscribed to: its accounts, spaces and topics by slug, its reasons by their
// public name.
func subscriptionsValue(rows []store.WakeSubscriptionRow) core.Value {
	names := map[string][]string{}
	for _, row := range rows {
		name := row.Name
		if row.Axis == core.SubscriptionReason {
			name = choiceEnglish(strings.TrimSpace(row.Reason))
		}
		names[row.Axis] = append(names[row.Axis], name)
	}
	return objectOf(
		fld("accounts", stringListValue(names[core.SubscriptionAccount])),
		fld("spaces", stringListValue(names[core.SubscriptionSpace])),
		fld("topics", stringListValue(names[core.SubscriptionTopic])),
		fld("reasons", stringListValue(names[core.SubscriptionReason])),
	)
}
