// The enforcement of protected mode at CLI entry (#673): which key a call presents (--client-key
// over VISUM_CLIENT_KEY), whether it runs under the Visum socket (VISUM_SERVED_BY_SOCKET, set by the
// server alone), and the shared gate every database-backed command passes — open mode skips it
// entirely, protected mode refuses the call unless an active client key verifies, then checks the key's role against
// the class of the leaf called (#795). The presented key
// never reaches an error message, a log line or the journal.
package main

import (
	"context"
	"fmt"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// The environment variables of the client-key gate: the key an agent presents, and the two the
// `visum serve` child runner alone sets — never a client, `ipc.FilterEnv` refuses them.
const (
	envClientKey      = "VISUM_CLIENT_KEY"
	envServedBySocket = "VISUM_SERVED_BY_SOCKET"
	envServedPeerUID  = "VISUM_SERVED_PEER_UID"
)

// resolvePresentedClientKey is the key a call presents: the --client-key flag (flagKey) over the
// VISUM_CLIENT_KEY variable, an empty flag falling back to it. Pure.
func resolvePresentedClientKey(flagKey string, getenv func(string) string) string {
	if flagKey != "" {
		return flagKey
	}
	return getenv(envClientKey)
}

// servedIdentity reads the mark the socket server left on its child: whether the call was served,
// and the uid of the calling process when the server's kernel told it. A peer uid read without the
// served mark is worth nothing and is dropped. Pure.
func servedIdentity(getenv func(string) string) (servedBySocket bool, peerUID string) {
	if getenv(envServedBySocket) != "1" {
		return false, ""
	}
	return true, getenv(envServedPeerUID)
}

// enforceClientKeyGate is the gate every database-backed command passes, before any user data is
// read or written: in open mode it answers (nil, nil) and nothing else happens, but for `client-key` through the
// socket, which asks for a key in both modes (#795); in protected mode
// the call must present a key that verifies against an active one. On success it answers the record
// of the authenticated key, whose label and prefix tag the audit actor. confFile is the
// configuration as the file gives it, the effective mode reading the database row over it.
func enforceClientKeyGate(ctx context.Context, db *store.DB, confFile *core.INIFile, command,
	presentedKey string, servedBySocket bool) (*store.ClientKeyRecord, error) {
	raw, found, err := db.Setting(ctx, core.SettingKey(core.SettingAccessMode, ""))
	if err != nil {
		return nil, err
	}
	if !core.ClientKeyGateRequired(core.EffectiveAccessMode(confFile, raw, found), command, servedBySocket,
		presentedKey != "") {
		return nil, nil
	}
	if presentedKey == "" {
		return nil, core.VerifyClientKey("", "", "") // client_key_required, exit 7
	}
	rec, storedHash, found, err := db.LookupClientKeyByHash(ctx, core.HashClientKey(presentedKey))
	if err != nil {
		return nil, err
	}
	revokedAt := ""
	if found && rec.RevokedAt != nil {
		revokedAt = *rec.RevokedAt
	}
	if !found {
		storedHash = "" // an unknown key and a revoked one answer the same client_key_invalid
	}
	if err := core.VerifyClientKey(presentedKey, storedHash, revokedAt); err != nil {
		return nil, err
	}
	return &rec, nil
}

// unappliedReachWarning says, when the gate asked no key, that the reach of the key presented cuts nothing: outside
// protected mode the call reads everything. Empty for no key, a key that does not verify, or one without a reach.
func unappliedReachWarning(ctx context.Context, db *store.DB, rt runtimeConfig, presented string) string {
	if presented == "" || rt.tr == nil {
		return ""
	}
	rec, _, found, err := db.LookupClientKeyByHash(ctx, core.HashClientKey(presented))
	if err != nil || !found || rec.RevokedAt != nil {
		return ""
	}
	reach, err := db.ResolveClientKeyReach(ctx, rec.ID)
	if err != nil || reach == nil {
		return ""
	}
	return rt.tr.T("msg.client_keys.reach_not_applied", core.StringParam("label", rec.Label))
}

// refuseOutsideConsole refuses a console leaf (core.ClassConsole) that opens the owner's database to a call through the
// socket or with a client key, before the gate: asking for a key, or naming a role, would promise what no key gets.
func refuseOutsideConsole(rt runtimeConfig, leaf, presentedKey string, servedBySocket bool) error {
	if d, _ := commandOf(leaf); d.class != core.ClassConsole {
		return nil
	}
	return core.ConsoleOnly(presentedKey, servedBySocket, rt.tr)
}

// authorizeClientKey is what the authenticated key may do with the leaf called: its role first (#795), then its
// reach (#721). Nothing for a call the gate asked no key of (rec nil). leaf is the catalogue name of the command.
func authorizeClientKey(ctx context.Context, db *store.DB, rt runtimeConfig, rec *store.ClientKeyRecord,
	leaf string) error {
	if rec == nil {
		return nil
	}
	if err := checkClientKeyRole(rt, rec, leaf); err != nil {
		return err
	}
	if err := enforceClientKeyReach(ctx, db, rec, leaf); err != nil {
		return err
	}
	// the refusals that list the accounts of the configuration name those of the reach only
	if reach := db.Reach(); reach != nil && rt.tr != nil {
		rt.tr.NameOnlyAccounts(reach.AccountSlugs)
	}
	return nil
}

// checkClientKeyRole refuses a leaf whose class the role of the key does not reach (`role_refused`), an unknown leaf
// included. Pure but for the translation.
func checkClientKeyRole(rt runtimeConfig, rec *store.ClientKeyRecord, leaf string) error {
	d, _ := commandOf(leaf) // an unknown leaf has no class: refused
	return requireClass(rt, rec, leaf, d.gateClass())
}

// checkClientKeyForm refuses a sub-command or an option whose class is above its leaf's and that the role of the key
// does not reach (commandDescriptor.forms). Nothing for another word, or when the gate asked no key. Pure but for the
// translation.
func checkClientKeyForm(rt runtimeConfig, rec *store.ClientKeyRecord, leaf, form string) error {
	d, _ := commandOf(leaf)
	class, stronger := d.forms[form]
	if rec == nil || !stronger {
		return nil
	}
	return requireClass(rt, rec, leaf+" "+form, class)
}

// requireFormRole is checkClientKeyForm for a command under way: when refused, the answer is written, done is true
// and code is the exit.
func requireFormRole(native nativeRead, internal, leaf, form string, wantJSON bool,
	stdout, stderr io.Writer) (code int, done bool) {
	err := checkClientKeyForm(native.rt, native.clientKey, leaf, form)
	if err == nil {
		return 0, false
	}
	return writeFailure(internal, nativeFailure(err), native.now, native.rt.loc, native.rt.tr, wantJSON,
		stdout, stderr), true
}

// requireClass is the `role_refused` refusal of a key whose role does not reach class, nil when it does. shown is the
// command as the refusal names it.
func requireClass(rt runtimeConfig, rec *store.ClientKeyRecord, shown string, class core.CommandClass) error {
	if core.RoleAllows(rec.Role, class) {
		return nil
	}
	needed := core.RoleNeeded(class)
	if needed == "" {
		needed = core.RoleAdmin
	}
	params := []core.Param{core.StringParam("label", rec.Label), core.StringParam("role", rec.Role),
		core.StringParam("leaf", shown), core.StringParam("needed", needed), core.IntParam("id", rec.ID),
		core.StringParam("prog", rt.prog)}
	fix := rt.tr.T("msg.client_key.role_refused_fix", params...)
	return core.NewRefusals(core.Refusal{
		Code: core.CodeRoleRefused, Reason: rt.tr.T("msg.client_key.role_refused", params...), Fix: &fix,
	})
}

// auditCallerOf is what authenticated the call, for historique.appelant: the label and public
// prefix of the verified client key, and the socket peer uid the server vouched for. The key and
// its hash never appear. Pure.
func auditCallerOf(rec *store.ClientKeyRecord, peerUID string) string {
	label, prefix := "", ""
	if rec != nil {
		label, prefix = rec.Label, rec.Prefix
	}
	return core.AuditCaller(label, prefix, peerUID)
}

// enforceClientKeyReach cuts the call to the reach of the authenticated key (#721): nothing in open mode or for a key
// without a reach; for a key with one, a leaf that is not reach-aware is refused (`outside_reach`, deny by default),
// and every later read of the depot is cut to the reach. leaf is the catalogue name of the command.
func enforceClientKeyReach(ctx context.Context, db *store.DB, rec *store.ClientKeyRecord, leaf string) error {
	if rec == nil {
		return nil
	}
	reach, err := db.ResolveClientKeyReach(ctx, rec.ID)
	if err != nil || reach == nil {
		return err
	}
	if reachWriteLeaf(leaf) {
		db.SetReachWriting()
	}
	if !reachAwareLeaf(leaf) && !reachWriteLeaf(leaf) {
		return core.OutsideReachError(fmt.Sprintf(
			"the client key %q has a reach, and `%s` is not cut to a reach yet: only the reach-aware commands run",
			rec.Label, leaf))
	}
	return db.SetReach(ctx, reach, reachCutsMemory(leaf))
}

// catalogueLeafOf is the leaf of an internal command name ("reveil voir" → "wakeup show"), "" when the table has none.
func catalogueLeafOf(internal string) string {
	for _, d := range commandTable() {
		if d.internalName() == internal {
			return d.path
		}
	}
	return ""
}
