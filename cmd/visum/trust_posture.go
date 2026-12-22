// The trust posture block of `welcome` and `state` (#743): the facts of what the setup guarantees — the approval mode
// as configured, the access mode, whether the call came through the socket, whether the caller can read the database
// file, the automatic-send caps and the attachment block, each automatic mandate with the flags that apply to it, and the
// reach of the client key the call presented (#721).
// The mandates are read here, from the database, read-only; the decision and the warning are pure (core). Both commands
// lay the same block on their data, so this file is the one place that renders it.
package main

import (
	"context"
	"os"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// trustPostureKey is the key of the trust posture block in `welcome` and `state`.
const trustPostureKey = "trust_posture"

// withTrustPosture lays the trust posture block on the data of `welcome` or `state` and adds its warning when an
// automatic mandate rests on declared approvals. A block that cannot be read is a warning, never a failure of the
// command it heads: the block is then left out.
func withTrustPosture(data core.Value, native nativeRead, safety autoSendSafetyState, warnings *[]string) core.Value {
	tr := native.rt.tr
	verify, verifyErr := core.ApprovalVerifyMode(native.conf.Opt("approval", "verify"), tr)
	if verifyErr != nil {
		*warnings = append(*warnings, verifyErr.Error())
	}
	mandates, err := trustAutoMandates(context.Background(), native)
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return data
	}
	reach, err := trustKeyReach(context.Background(), native)
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return data
	}
	served, _ := servedIdentity(os.Getenv)
	posture := core.TrustPostureOf(core.TrustInput{
		ApprovalVerify:       verifyOrEmpty(verify, verifyErr),
		AccessMode:           safety.accessMode,
		ServedBySocket:       served,
		DatabaseReadable:     databaseReadableBy(native, served),
		AutoBlockAttachments: safety.blockAttachments,
		AutoMandates:         mandates,
		KeyReach:             reach,
	})
	if data.Kind == core.ValueObject {
		data.Object.Set(trustPostureKey, trustPostureValue(posture, safety, native.rt.loc))
	}
	if posture.DeclaredAutoWarning {
		*warnings = append(*warnings, tr.T("msg.trust_posture.declared_auto"))
	}
	return data
}

// verifyOrEmpty is the approval mode as configured, empty when the configured value is refused (then the block says
// nothing about it and the refusal is the warning).
func verifyOrEmpty(verify string, err error) string {
	if err != nil {
		return ""
	}
	return verify
}

// trustAutoMandates reads the active mandates (`mandate list`, a pure reading) and keeps the automatic ones, with the
// flags that apply. Mandates that only propose or never send are not in the block.
func trustAutoMandates(ctx context.Context, native nativeRead) ([]core.TrustMandate, error) {
	result, err := native.db.MandateList(ctx, store.MandateListOptions{Now: core.ToUTCISO(native.now), Location: native.rt.loc})
	if err != nil {
		return nil, err
	}
	out := []core.TrustMandate{}
	for _, line := range result.Mandates {
		if line.State != core.MandateStateActive {
			continue
		}
		rules := make([]core.TrustRule, len(line.Lines))
		for i, rule := range line.Lines {
			rules[i] = core.TrustRule{Send: rule.Send, Mark: rule.Mark}
		}
		facts := core.TrustMandateFacts{
			ID: line.ID, Commitment: line.Commitment, Supervision: line.Supervision,
			HasExpiry: line.ExpiresAt != nil, Rules: rules,
		}
		if mandate, automatic := core.TrustMandateOf(facts); automatic {
			out = append(out, mandate)
		}
	}
	return out, nil
}

// trustKeyReach is the reach of the client key the call presented, nil when it presented none (open mode).
func trustKeyReach(ctx context.Context, native nativeRead) (*core.TrustKeyReach, error) {
	if native.clientKey == nil {
		return nil, nil
	}
	reaches, err := native.db.ClientKeyReaches(ctx)
	if err != nil {
		return nil, err
	}
	reach := &core.TrustKeyReach{}
	for _, row := range reaches[native.clientKey.ID] {
		if row.SpaceID != nil {
			reach.Spaces = append(reach.Spaces, row.SpaceSlug)
		}
		if row.AccountID != nil {
			reach.Accounts = append(reach.Accounts, row.AccountSlug)
		}
	}
	return reach, nil
}

// databaseReadableBy answers whether the caller can read the database file. A call served through the socket runs as
// the Visum user, not as the caller, so nothing is said (nil); a direct call is the caller itself, and the file is
// opened read-only to check it. An in-memory database has no file to read (nil).
func databaseReadableBy(native nativeRead, servedBySocket bool) *bool {
	path := native.db.Path()
	if servedBySocket || path == "" || path == ":memory:" {
		return nil
	}
	file, err := os.Open(path)
	readable := err == nil
	if err == nil {
		_ = file.Close()
	}
	return &readable
}

// trustPostureValue is the block as the answer carries it: English keys, facts only, the caps as `state` shows them.
func trustPostureValue(posture core.TrustPosture, safety autoSendSafetyState, loc *time.Location) core.Value {
	readable := core.NullValue()
	if posture.DatabaseReadable != nil {
		readable = core.BoolValue(*posture.DatabaseReadable)
	}
	caps := core.NullValue()
	if safety.caps.Active() {
		caps = core.AutoSendCapsValue(safety.caps, safety.capStatus, loc)
	}
	reach := core.NullValue()
	if r := posture.KeyReach; r != nil {
		reach = reachValue(r.Spaces, r.Accounts)
	}
	return objectOf(
		fld("approval_verify", nullableTextValue(nonEmptyPtr(posture.ApprovalVerify))),
		fld("access_mode", core.StringValue(posture.AccessMode)),
		fld("served_by_socket", core.BoolValue(posture.ServedBySocket)),
		fld("database_readable_by_caller", readable),
		fld("auto_send_caps", caps),
		fld("auto_block_attachments", core.BoolValue(posture.AutoBlockAttachments)),
		fld("auto_mandates", trustMandatesValue(posture)),
		fld("client_key_reach", reach),
	)
}

// trustMandatesValue lists the automatic mandates with their flags, null when they are withheld from the caller.
func trustMandatesValue(posture core.TrustPosture) core.Value {
	if posture.MandatesWithheld {
		return core.NullValue()
	}
	mandates := make([]core.Value, len(posture.AutoMandates))
	for i, mandate := range posture.AutoMandates {
		mandates[i] = objectOf(fld("id", core.IntValue(mandate.ID)), fld("flags", stringListValue(mandate.Flags)))
	}
	return core.ListValue(mandates)
}
