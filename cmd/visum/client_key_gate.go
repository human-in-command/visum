// The enforcement of protected mode at CLI entry (#673): which key a call presents (--client-key
// over VISUM_CLIENT_KEY), whether it runs under the Visum socket (VISUM_SERVED_BY_SOCKET, set by the
// server alone), and the shared gate every database-backed command passes — open mode skips it
// entirely, protected mode refuses the call unless an active client key verifies. The presented key
// never reaches an error message, a log line or the journal.
package main

import (
	"context"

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
// read or written: in open mode it answers (nil, nil) and nothing else happens; in protected mode
// the call must present a key that verifies against an active one. On success it answers the record
// of the authenticated key, whose label and prefix tag the audit actor. confFile is the
// configuration as the file gives it, the effective mode reading the database row over it.
func enforceClientKeyGate(ctx context.Context, db *store.DB, confFile *core.INIFile, command,
	presentedKey string, servedBySocket bool) (*store.ClientKeyRecord, error) {
	raw, found, err := db.Setting(ctx, core.SettingKey(core.SettingAccessMode, ""))
	if err != nil {
		return nil, err
	}
	if !core.ClientKeyGateRequired(core.EffectiveAccessMode(confFile, raw, found), command, servedBySocket) {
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

// auditActorOf tags the base actor with what authenticated the call: the label and public prefix of
// the verified client key, and the socket peer uid the server vouched for. The key and its hash
// never appear. Pure.
func auditActorOf(rec *store.ClientKeyRecord, peerUID, baseActor string) string {
	label, prefix := "", ""
	if rec != nil {
		label, prefix = rec.Label, rec.Prefix
	}
	return core.AuditActor(baseActor, label, prefix, peerUID)
}

// auditTag is the actor the write audit records for one opened call: the base actor, tagged with the
// client key that authenticated it and the socket peer the server vouched for. In open mode, with
// no key and no peer, it is the base actor unchanged.
func (n nativeRead) auditTag(baseActor string) string {
	return auditActorOf(n.keyRec, n.peerUID, baseActor)
}
