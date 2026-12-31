// #913: every verdict of `client-key can` comes from the command table. A key asks for itself, another
// is asked on the owner's terminal; the answer never names a space or account out of the key's reach.

package main

import (
	"context"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const (
	whyRole         = "role"
	whyReach        = "reach"
	whySubscription = "subscription"
	whyConsole      = "console"
)

type keyProfile struct {
	id          int64
	role        string
	limited     bool // the key has a reach
	subscribed  bool
	checkpoints bool // one of them is to checkpoint wake-ups
	ownerAsks   bool
}

func keyProfileOf(ctx context.Context, db *store.DB, id int64, role string) (keyProfile, []store.ClientKeyReachRow, error) {
	reaches, err := db.ClientKeyReaches(ctx)
	if err != nil {
		return keyProfile{}, nil, err
	}
	subscriptions, err := db.WakeSubscriptions(ctx)
	if err != nil {
		return keyProfile{}, nil, err
	}
	return keyProfile{id: id, role: role, limited: len(reaches[id]) > 0, subscribed: len(subscriptions[id]) > 0,
		checkpoints: slices.ContainsFunc(subscriptions[id], func(s store.WakeSubscriptionRow) bool {
			return s.Axis == core.SubscriptionReason && s.Reason == core.WakeupCheckpoint
		})}, reaches[id], nil
}

func adviseClientKey(ctx context.Context, db *store.DB, tr *core.Translator, rec *store.ClientKeyRecord) error {
	if tr == nil || rec.Role == core.RoleOwner {
		return nil
	}
	profile, _, err := keyProfileOf(ctx, db, rec.ID, rec.Role)
	if err != nil {
		return err
	}
	var refused []string
	for _, v := range keyVerdicts(commandTable(), profile) {
		if len(v.why) > 0 {
			refused = append(refused, v.command)
		}
	}
	tr.SetKeyRefused(refused)
	return nil
}

// keyVerdict is what the table says of one command, or one of its forms, for one key: allowed when why is empty.
type keyVerdict struct {
	command string
	why     []string
	needs   string // the role that would do, with whyRole
}

func (d commandDescriptor) gateClass() core.CommandClass {
	// a leaf run on one's own wake-ups starts at reading; the verb then holds a reader to them (#911)
	if d.ownPath {
		return core.ClassRead
	}
	return d.class
}

// A form that asks more than its command has its own line. Leaves that open no database for a key
// (help, demo, mcp, serve) are left out: the gate never judges them.
func keyVerdicts(table []commandDescriptor, key keyProfile) []keyVerdict {
	var out []keyVerdict
	for _, d := range table {
		if d.path == "help" || (d.class == core.ClassConsole && d.verb == nil) {
			continue
		}
		if d.class == core.ClassConsole {
			out = append(out, keyVerdict{command: d.path, why: []string{whyConsole}})
			continue
		}
		verdict := keyVerdictOf(d.path, d.gateClass(), key, d.reach || d.reachWrite)
		// its own path only: a key with a reach, and a role below the class that the gate lets through (#911)
		ownOnly := key.limited || !core.RoleAllows(key.role, d.class)
		subscribed := key.subscribed
		if d.ownCheckpoint {
			subscribed = key.checkpoints
		}
		if len(verdict.why) == 0 && d.ownPath && ownOnly && !subscribed {
			verdict.why = []string{whySubscription}
		}
		out = append(out, verdict)
		if len(verdict.why) > 0 {
			continue
		}
		for form, class := range d.forms {
			// a key with a reach runs no form: each reads or writes beyond a reach
			if f := keyVerdictOf(d.path+" "+form, class, key, !key.limited); len(f.why) > 0 {
				out = append(out, f)
			}
		}
	}
	slices.SortFunc(out, func(a, b keyVerdict) int { return strings.Compare(a.command, b.command) })
	return out
}

// keyVerdictOf judges one class against the role, and the reach when the command is not cut to one.
func keyVerdictOf(command string, class core.CommandClass, key keyProfile, cut bool) keyVerdict {
	verdict := keyVerdict{command: command}
	if !core.RoleAllows(key.role, class) {
		verdict.why, verdict.needs = []string{whyRole}, core.RoleNeeded(class)
	}
	if key.limited && !cut {
		verdict.why = append(verdict.why, whyReach)
	}
	return verdict
}

func byObject(commands []string) []string {
	var order []string
	verbs := map[string][]string{}
	for _, command := range commands {
		object, verb, _ := strings.Cut(command, " ")
		if _, seen := verbs[object]; !seen {
			order = append(order, object)
			verbs[object] = []string{}
		}
		if verb != "" {
			verbs[object] = append(verbs[object], verb)
		}
	}
	out := make([]string, len(order))
	for i, object := range order {
		out[i] = object
		if len(verbs[object]) > 0 {
			out[i] += ": " + strings.Join(verbs[object], ", ")
		}
	}
	return out
}

func refusalTexts(tr *core.Translator, prog string, key keyProfile, v keyVerdict) (reason, unlock string) {
	params := []core.Param{core.StringParam("prog", prog), core.StringParam("id", strconv.FormatInt(key.id, 10)),
		core.StringParam("needed", v.needs)}
	reasons, unlocks := make([]string, len(v.why)), make([]string, len(v.why))
	for i, why := range v.why {
		reasons[i] = tr.T("msg.client_key.can_"+why, params...)
		unlock := "msg.client_key.can_" + why + "_unlock"
		if !key.ownerAsks && (why == whyRole || why == whyReach) {
			unlock = "msg.client_key.can_ask_owner_unlock"
			params = append(params, core.StringParam("command", v.command))
		}
		unlocks[i] = tr.T(unlock, params...)
	}
	return strings.Join(reasons, "; "), strings.Join(slices.Compact(unlocks), "; ")
}

func keyCanSummary(tr *core.Translator, prog string, key keyProfile, verdicts []keyVerdict) (allowed, refused core.Value) {
	var open, causes []string
	first := map[string]keyVerdict{}
	commands := map[string][]string{}
	for _, v := range verdicts {
		if len(v.why) == 0 {
			open = append(open, v.command)
			continue
		}
		cause := strings.Join(v.why, "+") + " " + v.needs
		if _, seen := first[cause]; !seen {
			causes = append(causes, cause)
			first[cause] = v
		}
		commands[cause] = append(commands[cause], v.command)
	}
	slices.Sort(causes)
	groups := make([]core.Value, len(causes))
	for i, cause := range causes {
		reason, unlock := refusalTexts(tr, prog, key, first[cause])
		groups[i] = objectOf(
			fld("reason", core.StringValue(reason)),
			fld("unlock", core.StringValue(unlock)),
			fld("count", core.IntValue(int64(len(commands[cause])))),
			fld("commands", stringListValue(byObject(commands[cause]))),
		)
	}
	return stringListValue(byObject(open)), core.ListValue(groups)
}

func keyCanFull(tr *core.Translator, prog string, key keyProfile, verdicts []keyVerdict) core.Value {
	items := make([]core.Value, len(verdicts))
	for i, v := range verdicts {
		fields := []core.Field{fld("command", core.StringValue(v.command)), fld("allowed", core.BoolValue(len(v.why) == 0))}
		if len(v.why) > 0 {
			reason, unlock := refusalTexts(tr, prog, key, v)
			fields = append(fields, fld("why", stringListValue(v.why)), fld("reason", core.StringValue(reason)),
				fld("unlock", core.StringValue(unlock)))
		}
		items[i] = objectOf(fields...)
	}
	return core.ListValue(items)
}

func clientKeyCanDecl() verbDecl {
	return verbDecl{
		internal: "cle-client pouvoir", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", isInt: true, help: "arg.cle-client pouvoir.id"}},
			options:     []optDecl{{flag: "--full", dest: "tout", kind: optFlag, help: "arg.cle-client pouvoir.full"}}, //nolint:misspell // internal dest name
		},
		native: clientKeyCanVerb,
	}
}

func clientKeyCanVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx, tr := context.Background(), native.rt.tr
	fail := func(err error) int { return writeAppFailure(native, internal, err, wantJSON, stdout, stderr) }
	presented := resolvePresentedClientKey(v.globals.clientKey, os.Getenv)
	caller := native.clientKey
	// open mode asks no key of the gate: the one presented still says who asks
	if caller == nil && presented != "" {
		rec, _, found, err := native.db.LookupClientKeyByHash(ctx, core.HashClientKey(presented))
		if err != nil {
			return fail(err)
		}
		if found && rec.RevokedAt == nil {
			caller = &rec
		}
	}
	var id int64
	switch {
	case len(v.positionals) > 0:
		id = v.posInt(0)
		served, _ := servedIdentity(os.Getenv)
		if caller == nil || caller.ID != id {
			if presented != "" || served {
				return fail(&core.AppError{Code: core.CodeConsoleOnly, Reason: tr.T("msg.client_key.can_other")})
			}
		}
	case caller != nil:
		id = caller.ID
	default:
		return failUsage(native, internal, tr.T("msg.client_key.can_which"), wantJSON, stdout, stderr)
	}
	keys, err := native.db.ListClientKeys(ctx)
	if err != nil {
		return fail(err)
	}
	at := slices.IndexFunc(keys, func(k store.ClientKeyRecord) bool { return k.ID == id })
	if at < 0 {
		return failCode(native, internal, "introuvable", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.not_found", core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	if keys[at].RevokedAt != nil {
		return failCode(native, internal, "etat_conflit", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.can_revoked", core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	profile, reach, err := keyProfileOf(ctx, native.db, id, keys[at].Role)
	if err != nil {
		return fail(err)
	}
	mode, found, err := native.db.Setting(ctx, core.SettingKey(core.SettingAccessMode, ""))
	if err != nil {
		return fail(err)
	}
	mode = core.EffectiveAccessMode(native.rt.conf, mode, found)
	notes := []string{tr.T("msg.client_key.can_note")}
	if mode != core.AccessModeProtected {
		notes = append(notes, tr.T("msg.client_key.can_open_mode"))
	}
	verdicts := keyVerdicts(commandTable(), profile)
	profile.ownerAsks = caller == nil || caller.ID != id || caller.Role == core.RoleOwner
	fields := []core.Field{
		fld("id", core.IntValue(id)),
		fld("label", core.StringValue(keys[at].Label)),
		fld("role", core.StringValue(profile.role)),
		fld("access_mode", core.StringValue(mode)),
		fld("reach", clientKeyReachValue(reach)),
		fld("subscribed", core.BoolValue(profile.subscribed)),
	}
	if v.flag("tout") { //nolint:misspell // internal dest name
		fields = append(fields, fld("commands", keyCanFull(tr, native.rt.prog, profile, verdicts)))
	} else {
		allowed, refused := keyCanSummary(tr, native.rt.prog, profile, verdicts)
		fields = append(fields, fld("allowed", allowed), fld("refused", refused))
	}
	fields = append(fields, fld("notes", stringListValue(notes)))
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}
