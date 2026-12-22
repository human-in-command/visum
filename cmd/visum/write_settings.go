// The native writes of the operating switches (ported from `assistant/services_regles.py`): the kill switch
// `auto suspend|resume`, `phase set`, and `wakeup incoming enable|disable|state`. Suspending never needs the
// owner's approval (an empty one is ignored with a warning, the kill switch must not fail on it); resuming,
// changing the phase and switching the incoming wake-up all go through the approval gate first.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// approvalOption is the `--approval` option, required or not.
func approvalOption(required bool) optDecl {
	return approvalOptionAs(required, "arg.parole")
}

// approvalOptionAs is the `--approval` option of a command that documents it in its own words.
func approvalOptionAs(required bool, help string) optDecl {
	return optDecl{flag: "--approval", dest: "parole", kind: optText, required: required, help: help} //nolint:misspell // internal dest name
}

// autoStateAnswer writes the switch state after a write (`_etat_auto`), with the extra fields of the command.
func autoStateAnswer(native nativeRead, internal string, warnings []string, wantJSON bool, stdout, stderr io.Writer,
	extra ...core.Field) int {
	data, err := autoStateValue(native, extra...)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// autoStateValue is what `auto state|suspend|resume` answer: whether the automatic sends of the caller are suspended,
// and for a call with a key whether the global switch is what suspends them, with the limits of that key (#797).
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
	fields := []core.Field{
		fld("suspendu", core.BoolValue(result.Suspended)), //nolint:misspell // internal key, translated at the boundary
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

// autoSuspendDecl is the native `auto suspend`, the kill switch: every key, or the one --key names (#797).
func autoSuspendDecl() verbDecl {
	return verbDecl{
		internal: "auto suspendre", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: []optDecl{approvalOption(false), keyOption("arg.auto suspend.key")}},
		native:   autoSuspendVerb,
	}
}

// autoSuspendVerb answers `auto suspend` (`cmd_auto_suspendre`).
func autoSuspendVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	reference := textOptPtr(v, "parole") //nolint:misspell // internal dest name
	var warnings []string
	if reference != nil && pythonStrip(*reference) == "" {
		warnings = append(warnings, native.rt.tr.T("warn.auto.parole_vide_ignoree"))
		reference = nil
	}
	approval := store.MandateApproval{}
	if reference != nil {
		var outcome *gateOutcome
		if approval, outcome = requireApproval(native, v, internal, reference, wantJSON, stdout, stderr); outcome != nil {
			return outcome.code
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

// autoResumeDecl is the native `auto resume`.
func autoResumeDecl() verbDecl {
	return verbDecl{
		internal: "auto reprendre", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: []optDecl{approvalOption(true), keyOption("arg.auto resume.key")}},
		native:   autoResumeVerb,
	}
}

// autoResumeVerb answers `auto resume` (`cmd_auto_reprendre`): the owner's approval is required.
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

// incomingWakeupValue is the incoming-message wake-up state (`_etat_entrants`).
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

// phaseSetDecl is the native `phase set adoption|cruise --approval A`.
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

// phaseSetVerb answers `phase set` (`cmd_phase_poser`).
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

// wakeupIncomingDecl is the native `wakeup incoming enable|disable|state [--approval A]`.
func wakeupIncomingDecl() verbDecl {
	return verbDecl{
		internal: "reveil entrants", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{approvalOptionAs(false, "arg.reveil entrants.parole")},
			positionals: []posDecl{{name: "{enable,disable,state}", required: true,
				choices: core.IncomingWakeupActions, property: "action", help: "arg.action"}},
		},
		native: wakeupIncomingVerb,
	}
}

// wakeupIncomingVerb answers `wakeup incoming` (`cmd_reveil_entrants`): enabling and disabling need the owner's
// approval, reading the state does not.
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

// runLeafVerb answers one native verb of a group read by hand (wakeup): the leaf reading, its parser failures,
// then the native answer, exactly as runGroup does for the declarative groups.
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
