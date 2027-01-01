// Suspending never needs the owner's approval (an empty one only warns: the kill switch must not fail on it).
// Resuming, changing the phase and switching the incoming wake-up go through the approval gate first.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func approvalOption(required bool) optDecl {
	return approvalOptionAs(required, "arg.parole")
}

func approvalOptionAs(required bool, help string) optDecl {
	return optDecl{flag: "--approval", dest: "parole", kind: optText, required: required, help: help} //nolint:misspell // internal dest name
}

func autoStateAnswer(native nativeRead, internal string, warnings []string, wantJSON bool, stdout, stderr io.Writer,
	extra ...core.Field) int {
	data, err := autoStateValue(native, extra...)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

func autoStateValue(native nativeRead, extra ...core.Field) (core.Value, error) {
	ctx := context.Background()
	result, err := native.db.AutoState(ctx, store.AutoStateOptions{Now: nowISO(native)})
	if err != nil {
		return core.Value{}, err
	}
	limits, err := native.db.CallerKeyLimits(ctx, native.now)
	if err != nil {
		return core.Value{}, err
	}
	autoKey := core.AutoSwitchKey(result.Suspended, result.MandateInForce)
	fields := []core.Field{
		fld("interrupteur_auto", core.StringValue(native.rt.tr.T(autoKey))), //nolint:misspell // internal key, translated at the boundary
		fld("suspendu", core.BoolValue(result.Suspended)),                   //nolint:misspell // internal key, translated at the boundary
		fld("phase", core.StringValue(result.Phase)),
		fld("mandats_actifs", core.IntValue(result.ActiveMandates)),              //nolint:misspell // internal key, translated at the boundary
		fld("lignes_auto_actives", core.IntValue(int64(result.ActiveAutoLines))), //nolint:misspell // internal key, translated at the boundary
	}
	if limits != nil {
		fields = append(fields, fld("suspended_globally", core.BoolValue(result.SuspendedGlobally)))
	}
	fields = append(fields, callerKeyFields(limits, native.rt.loc)...)
	return objectOf(append(fields, extra...)...), nil
}

// The kill switch: every key, or only the one --key names (#797).
func autoSuspendDecl() verbDecl {
	return verbDecl{
		internal: "auto suspendre", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: []optDecl{approvalOption(false), keyOption("arg.auto suspend.key")}},
		native:   autoSuspendVerb,
	}
}

func autoSuspendVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	reference := textOptPtr(v, "parole") //nolint:misspell // internal dest name
	var warnings []string
	if reference != nil && pythonStrip(*reference) == "" {
		warnings = append(warnings, native.rt.tr.T("warn.auto.parole_vide_ignoree"))
		reference = nil
	}
	approval := store.MandateApproval{}
	if reference != nil {
		checked, outcome := requireApproval(native, v, internal, reference, wantJSON, io.Discard, io.Discard)
		if outcome == nil {
			approval = checked
		} else {
			warnings = append(warnings, native.rt.tr.T("warn.auto.parole_non_verifiee_ignoree"))
		}
	}
	if code, done := setKeySuspended(native, v, internal, true, approval.ID, warnings, wantJSON, stdout, stderr); done {
		return code
	}
	if err := native.db.SetSetting(context.Background(), core.KillSwitchSetting, "1", v.globals.actor, approval.ID); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return autoStateAnswer(native, internal, warnings, wantJSON, stdout, stderr)
}

func autoResumeDecl() verbDecl {
	return verbDecl{
		internal: "auto reprendre", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: []optDecl{approvalOption(true), keyOption("arg.auto resume.key")}},
		native:   autoResumeVerb,
	}
}

func autoResumeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	if code, done := setKeySuspended(native, v, internal, false, approval.ID, nil, wantJSON, stdout, stderr); done {
		return code
	}
	if err := native.db.SetSetting(context.Background(), core.KillSwitchSetting, "0", v.globals.actor, approval.ID); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return autoStateAnswer(native, internal, nil, wantJSON, stdout, stderr)
}

func incomingWakeupValue(native nativeRead) (core.Value, error) {
	result, err := native.db.PhaseShow(context.Background())
	if err != nil {
		return core.Value{}, err
	}
	return objectOf(
		fld("reglage", core.BoolValue(result.IncomingMessageWakeup.Setting)), //nolint:misspell // internal key, translated at the boundary
		fld("phase", core.StringValue(result.IncomingMessageWakeup.Phase)),
		fld("actif", core.BoolValue(result.IncomingMessageWakeup.Active)), //nolint:misspell // internal key, translated at the boundary
		fld("note", core.StringValue(native.rt.tr.M("msg.services_regles.incoming_note"))),
	), nil
}

func phaseSetDecl() verbDecl {
	return verbDecl{
		internal: "phase poser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options:     []optDecl{approvalOption(true)},
			positionals: []posDecl{{name: "{adoption,cruise}", required: true, choices: core.PhaseNames, property: "phase", help: "arg.phase set.phase"}},
		},
		native: phaseSetVerb,
	}
}

func phaseSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	phase := v.pos(0)
	ctx := context.Background()
	if err := native.db.SetSetting(ctx, "phase", phase, v.globals.actor, approval.ID); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	result, err := native.db.PhaseShow(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	incoming, err := incomingWakeupValue(native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	note := native.rt.tr.M("msg.services_regles.phase_adoption_note")
	if phase == core.PhaseCruise {
		note = native.rt.tr.T("msg.services_regles.phase_cruise_note")
	}
	data := objectOf(
		fld("phase", core.StringValue(result.Phase)),
		fld("comptes_rendus", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("apres_chaque", core.BoolValue(result.Reports.AfterEach)), //nolint:misspell // internal key, translated at the boundary
			fld("quotidien", core.BoolValue(result.Reports.Daily)),        //nolint:misspell // internal key, translated at the boundary
			fld("hebdo", core.BoolValue(result.Reports.Weekly)),           //nolint:misspell // internal key, translated at the boundary
		)),
		fld("reveil_message_entrant", incoming), //nolint:misspell // internal key, translated at the boundary
		fld("note", core.StringValue(note)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func wakeupIncomingDecl() verbDecl {
	return verbDecl{
		internal: "reveil entrants", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{approvalOptionAs(false, "arg.reveil entrants.parole")},
			positionals: []posDecl{{name: "{enable,disable,state}", required: true,
				choices: core.IncomingWakeupActions, property: "action", help: "arg.reveil entrants.action"}},
		},
		native: wakeupIncomingVerb,
	}
}

func wakeupIncomingVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	action := v.pos(0)
	if action != "etat" { //nolint:misspell // internal value shared with Python
		approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
		if outcome != nil {
			return outcome.code
		}
		value := "0"
		if action == "activer" { //nolint:misspell // internal value shared with Python
			value = "1"
		}
		if err := native.db.SetSetting(context.Background(), "reveil_message_entrant", value, v.globals.actor,
			approval.ID); err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
	}
	data, err := incomingWakeupValue(native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func runLeafVerb(argv []string, prog0, public string, tokens []string, globals globalOpts, before []string,
	decl verbDecl, stdout, stderr io.Writer) int {
	parsed := parseCommandArgs(tokens, globals, decl.decl)
	parsed.argv = argv
	if parsed.help {
		return writeHelp(argv, public, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public), "argument "+parsed.missingOpt+": expected one argument",
			stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.errReason != "" {
		return writeUsage(argv, stringPointer(public), parsed.errReason, stdout, stderr)
	}
	if unrecognized := append(append([]string{}, before...), parsed.unknown...); len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, decl.internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	return runNativeVerb(native, decl, &parsed, wantJSON, stdout, stderr)
}
