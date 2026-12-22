// The wake command of a client key on the command line (visum#433): `client-key wake ID --command CMD [--detach]`
// gives a key a program of its own, which the collection runs for the wake-ups of that key, and `--clear` takes it
// away: its wake-ups then go through the main channel, with its label in front. Because it is a program Visum will
// run, only the owner's terminal writes it (core.ClassConsole): a call through the socket or with any client key,
// `admin` included, is refused.

package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
)

// clientKeyWakeDecl is the native `client-key wake <id> --command CMD [--detach] | --clear`.
func clientKeyWakeDecl() verbDecl {
	return verbDecl{
		internal: "cle-client reveil", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.id-cle-client"}},
			options: []optDecl{
				{flag: "--command", dest: "command", kind: optText, help: "arg.cle-client reveil.command"}, //nolint:misspell // message key
				{flag: "--detach", dest: "detach", kind: optFlag, help: "arg.cle-client reveil.detach"},    //nolint:misspell // message key
				{flag: "--clear", dest: "clear", kind: optFlag, help: "arg.cle-client reveil.clear"},       //nolint:misspell // message key
			},
		},
		native: clientKeyWakeVerb,
	}
}

// keyWakeAsked reads the options of a call: the command to write, empty to remove it, or the reason of the refusal.
func keyWakeAsked(v *leafValues, tr *core.Translator) (core.KeyWakeCommand, string) {
	wake := core.KeyWakeCommand{KeyID: v.posInt(0), Command: strings.TrimSpace(v.text("command")), Detach: v.flag("detach")}
	if v.flag("clear") == (wake.Command != "") || (v.flag("clear") && (wake.Detach || v.has("command"))) {
		return wake, tr.T("msg.client_key.wake_usage")
	}
	if wake.Command != "" {
		if _, err := bridge.SplitCommand(wake.Command); err != nil {
			return wake, tr.T("msg.client_key.wake_unreadable", core.StringParam("detail", err.Error()))
		}
	}
	return wake, ""
}

// clientKeyWakeVerb answers `client-key wake`. The gate has refused every call but the console's (refuseOutsideConsole).
func clientKeyWakeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	wake, refusal := keyWakeAsked(v, tr)
	if refusal != "" {
		return failUsage(native, internal, refusal, wantJSON, stdout, stderr)
	}
	rec, err := native.db.SetKeyWakeCommand(context.Background(), wake, v.globals.actor)
	if err != nil {
		return clientKeyChangeFailure(native, internal, wake.KeyID, "msg.client_key.revoked_subscription", err, wantJSON,
			stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("prefix", core.StringValue(rec.Prefix)),
		fld("wake", keyWakeValue(rec.ID, []core.KeyWakeCommand{wake})),
	), nil, wantJSON, stdout, stderr)
}

// keyWakeValue is the wake command of a key as the answers show it, null when it has none.
func keyWakeValue(keyID int64, commands []core.KeyWakeCommand) core.Value {
	for _, c := range commands {
		if c.KeyID == keyID && c.Command != "" {
			return objectOf(fld("command", core.StringValue(c.Command)), fld("detach", core.BoolValue(c.Detach)))
		}
	}
	return core.NullValue()
}
