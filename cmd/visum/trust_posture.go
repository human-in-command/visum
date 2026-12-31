package main

import (
	"context"
	"os"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const trustPostureKey = "trust_posture"

// a block that cannot be read is a warning and is left out, never a failure of the command it heads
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
	state, err := native.db.AutoState(context.Background(), store.AutoStateOptions{Now: core.ToUTCISO(native.now)})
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
		AutoInForce:          state.MandateInForce,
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

// empty when the configured value is refused: the refusal is then the warning
func verifyOrEmpty(verify string, err error) string {
	if err != nil {
		return ""
	}
	return verify
}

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

// nil when the call presented no key (open mode)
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

// nil through the socket (the call runs as the Visum user, not the caller) and for an in-memory database;
// a direct call is the caller itself, so the file is opened read-only to check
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

// null when the mandates are withheld from the caller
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
