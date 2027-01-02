// The protected-mode gate (#673, #795): every database-backed command passes it.
// The presented key never reaches an error message, a log line or the journal.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// The served mark and the peer uid are set by the `visum serve` child runner alone:
// `ipc.FilterEnv` refuses them from a client.
const (
	envClientKey      = "VISUM_CLIENT_KEY"
	envServedBySocket = "VISUM_SERVED_BY_SOCKET"
	envServedPeerUID  = "VISUM_SERVED_PEER_UID"
)

// An empty --client-key falls back to VISUM_CLIENT_KEY.
func resolvePresentedClientKey(flagKey string, getenv func(string) string) string {
	if flagKey != "" {
		return flagKey
	}
	return getenv(envClientKey)
}

// A peer uid read without the served mark is worth nothing and is dropped.
func servedIdentity(getenv func(string) string) (servedBySocket bool, peerUID string) {
	if getenv(envServedBySocket) != "1" {
		return false, ""
	}
	return true, getenv(envServedPeerUID)
}

// Runs before any user data is read or written. (nil, nil) means no key was asked: open mode, except
// `client-key` through the socket (#795). confFile is as the file gives it: the database row overrides it.
func enforceClientKeyGate(ctx context.Context, db *store.DB, confFile *core.INIFile, command,
	presentedKey string, servedBySocket bool, tr *core.Translator) (*store.ClientKeyRecord, error) {
	raw, found, err := db.Setting(ctx, core.SettingKey(core.SettingAccessMode, ""))
	if err != nil {
		return nil, err
	}
	if !core.ClientKeyGateRequired(core.EffectiveAccessMode(confFile, raw, found), command, servedBySocket,
		presentedKey != "") {
		return nil, nil
	}
	if presentedKey == "" {
		return nil, core.LocalizeKeyRefusal(core.VerifyClientKey("", "", ""), tr) // client_key_required, exit 7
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
		return nil, core.LocalizeKeyRefusal(err, tr)
	}
	return &rec, nil
}

// Outside protected mode the reach of a key cuts nothing: the call reads everything, so it is said.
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

func applyOpenWakeupReachWarning(sink *warnSink, tr *core.Translator, clientKey *store.ClientKeyRecord, viewKeyID int64, label string) {
	if clientKey != nil || viewKeyID == core.MainWakeupKey || sink == nil || tr == nil {
		return
	}
	plain := tr.T("msg.client_keys.reach_not_applied", core.StringParam("label", label))
	wakeups := tr.T("msg.client_keys.reach_not_applied_wakeups", core.StringParam("label", label))
	for i, line := range sink.lines {
		if line == plain {
			sink.lines[i] = wakeups
			return
		}
	}
}

func noteOpenWakeupReachWarning(ctx context.Context, native nativeRead, globals globalOpts, viewKeyID int64) {
	if native.clientKey != nil || viewKeyID == core.MainWakeupKey || native.gateWarnings == nil ||
		len(native.gateWarnings.lines) == 0 || native.rt.tr == nil {
		return
	}
	presented := resolvePresentedClientKey(globals.clientKey, os.Getenv)
	if presented == "" {
		return
	}
	rec, _, found, err := native.db.LookupClientKeyByHash(ctx, core.HashClientKey(presented))
	if err != nil || !found || rec.RevokedAt != nil {
		return
	}
	applyOpenWakeupReachWarning(native.gateWarnings, native.rt.tr, native.clientKey, viewKeyID, rec.Label)
}

// A console leaf is refused before the gate: asking for a key, or naming a role, would promise what
// no key gets.
func refuseOutsideConsole(rt runtimeConfig, leaf, presentedKey string, servedBySocket bool) error {
	if d, _ := commandOf(leaf); d.class != core.ClassConsole {
		return nil
	}
	return core.ConsoleOnly(presentedKey, servedBySocket, rt.tr)
}

// The role is checked first (#795), then the reach (#721). rec is nil when the gate asked no key.
func authorizeClientKey(ctx context.Context, db *store.DB, rt runtimeConfig, rec *store.ClientKeyRecord,
	leaf string) error {
	if rec == nil {
		return nil
	}
	if err := checkClientKeyRole(rt, rec, leaf); err != nil {
		return err
	}
	if err := enforceClientKeyReach(ctx, db, rec, leaf); err != nil {
		var refused *core.AppError
		if errors.As(err, &refused) && refused.Code == core.CodeOutsideReach && rt.tr != nil {
			refused.Fix = rt.tr.T("msg.client_key.outside_reach_fix", core.StringParam("prog", rt.prog))
		}
		return err
	}
	// the refusals that list the accounts of the configuration name those of the reach only
	if reach := db.Reach(); reach != nil && rt.tr != nil {
		rt.tr.NameOnlyAccounts(reach.AccountSlugs)
	}
	return nil
}

func checkClientKeyRole(rt runtimeConfig, rec *store.ClientKeyRecord, leaf string) error {
	d, _ := commandOf(leaf) // an unknown leaf has no class: refused
	return requireClass(rt, rec, leaf, d.gateClass())
}

// A sub-command or option can be of a class above its leaf's (commandDescriptor.forms): checked too.
func checkClientKeyForm(rt runtimeConfig, rec *store.ClientKeyRecord, leaf, form string) error {
	d, _ := commandOf(leaf)
	class, stronger := d.forms[form]
	if rec == nil || !stronger {
		return nil
	}
	return requireClass(rt, rec, leaf+" "+form, class)
}

func requireFormRole(native nativeRead, internal, leaf, form string, wantJSON bool,
	stdout, stderr io.Writer) (code int, done bool) {
	err := checkClientKeyForm(native.rt, native.clientKey, leaf, form)
	if err == nil {
		return 0, false
	}
	return writeFailure(internal, nativeFailure(err), native.now, native.rt.loc, native.rt.tr, wantJSON,
		stdout, stderr), true
}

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
	fix := rt.tr.T("msg.client_key.role_refused_ask_owner_fix", params...)
	if needed == core.RoleAdmin {
		fix = rt.tr.T("msg.client_key.role_refused_owner_fix", params...)
	}
	return core.NewRefusals(core.Refusal{
		Code: core.CodeRoleRefused, Reason: rt.tr.T("msg.client_key.role_refused", params...), Fix: &fix,
	})
}

func subscriptionRefusal(native nativeRead, reasonKey, fixKey string) error {
	refusal := core.OutsideReachError(native.rt.tr.T(reasonKey))
	if native.clientKey != nil {
		refusal.Fix = native.rt.tr.T(fixKey,
			core.IntParam("id", native.clientKey.ID), core.StringParam("prog", native.rt.prog))
	}
	return refusal
}

func ownerTerminalKeyFix(rt runtimeConfig, failure core.Failure) core.Failure {
	block := failure.Block()
	if block.Code != "client_key_required" {
		return failure
	}
	return &core.AppError{Code: block.Code, Reason: block.Reason,
		Fix: rt.tr.T("msg.client_key.owner_recovery_fix", core.StringParam("prog", rt.prog))}
}

// For historique.appelant: the key and its hash never appear.
func auditCallerOf(rec *store.ClientKeyRecord, peerUID string) string {
	label, prefix := "", ""
	if rec != nil {
		label, prefix = rec.Label, rec.Prefix
	}
	return core.AuditCaller(label, prefix, peerUID)
}

// A key with a reach is denied any leaf that is not reach-aware (`outside_reach`, #721), and every later
// read of the depot is cut to the reach. Open mode and a key without a reach: nothing.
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

// "" when the command table has no such leaf.
func catalogueLeafOf(internal string) string {
	for _, d := range commandTable() {
		if d.internalName() == internal {
			return d.path
		}
	}
	return ""
}
