// `follow test` (visum#809) only reads, so it asks no approval.

package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
)

const followTestSince = "30d"

func followTestDecl() verbDecl {
	return verbDecl{
		internal: "suivi essayer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--rule", dest: "rule", kind: optText, required: true, help: "arg.suivi poser.rule"},
			{flag: "--priority", dest: "priority", kind: optInt, help: "arg.suivi poser.priority"},
			{flag: "--since", dest: "since", kind: optText, help: "arg.suivi essayer.since"},
		}},
		native: followTestVerb,
	}
}

func followTestVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	rule, err := followRuleOfOptions(ctx, native, v)
	if err != nil {
		return followEntityFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	since := v.text("since")
	if since == "" {
		since = followTestSince
	}
	bound, err := core.ExchangeSinceBound(since, nowISO(native), native.rt.loc)
	if err != nil {
		return failUsage(native, internal, native.rt.tr.T("msg.follow_rule.bad_since",
			core.StringParam("value", since)), wantJSON, stdout, stderr)
	}
	result, err := native.db.FollowTest(ctx, rule, bound)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	name, err := native.db.FollowRefNames(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	changes := make([]core.Value, len(result.Changes))
	for i, change := range result.Changes {
		changes[i] = objectOf(
			fld("from", core.StringValue(change.From)), fld("to", core.StringValue(change.To)),
			fld("count", core.IntValue(int64(change.Count))), fld("message_ids", int64ListValue(change.IDs)),
		)
	}
	senders := make([]core.Value, len(result.Senders))
	for i, sender := range result.Senders {
		senders[i] = objectOf(
			fld("person_id", int64PtrValue(sender.PersonID)), fld("name", core.StringValue(sender.Name)),
			fld("address", core.StringValue(sender.Address)), fld("messages", core.IntValue(int64(sender.Messages))),
		)
	}
	data := objectOf(
		fld("text", core.StringValue(core.FollowRuleText(rule, name, native.rt.tr))),
		fld("since", core.StringValue(bound)),
		fld("messages", core.IntValue(int64(result.Messages))),
		fld("decided", core.IntValue(int64(result.Decided))),
		fld("decided_human", core.IntValue(int64(result.DecidedHuman))),
		fld("changes", core.ListValue(changes)),
		fld("replaces", int64ListValue(result.Replaces)),
		fld("senders", core.ListValue(senders)),
		fld("senders_total", core.IntValue(int64(result.SendersTotal))),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
