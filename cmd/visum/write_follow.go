package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func followSetDecl() verbDecl {
	return verbDecl{
		internal: "suivi poser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--person", dest: "personne", kind: optAppendText, help: "arg.suivi poser.personne"},                    //nolint:misspell // internal dest name
			{flag: "--event-change", dest: "changement", kind: optText, help: "arg.suivi poser.changement"},                //nolint:misspell // internal dest name
			{flag: "--conversation", dest: "discussion", kind: optText, help: "arg.suivi poser.discussion"},                //nolint:misspell // internal dest name
			{flag: "--domain", dest: "domaine", kind: optText, help: "arg.suivi poser.domaine"},                            //nolint:misspell // internal dest name
			{flag: "--team", dest: "equipe", kind: optText, help: "arg.suivi poser.equipe"},                                //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText, help: "arg.suivi poser.sujet"},                                 //nolint:misspell // internal dest name
			{flag: "--account", dest: "compte", kind: optText, help: "arg.suivi poser.compte"},                             //nolint:misspell // internal dest name
			{flag: "--source-type", dest: "type_source", kind: optText, help: "arg.suivi poser.type-source"},               //nolint:misspell // internal dest name
			{flag: "--level", dest: "niveau", kind: optChoice, choices: core.FollowLevels, help: "arg.suivi poser.niveau"}, //nolint:misspell // internal dest name
			{flag: "--rule", dest: "rule", kind: optText, help: "arg.suivi poser.rule"},
			{flag: "--priority", dest: "priority", kind: optInt, help: "arg.suivi poser.priority"},
			keyOption("arg.suivi poser.key"),
			approvalOption(true),
		}},
		native: followSetVerb,
	}
}

func followPriorityDecl() verbDecl {
	return verbDecl{
		internal: "suivi prioriser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.follow remove.id"}, {name: "priority", required: true, help: "arg.follow priority.priority"}},
			options:     []optDecl{approvalOption(true)},
		},
		native: followPriorityVerb,
	}
}

func followAxisOptions(v *leafValues) map[string]string {
	return map[string]string{
		"sender":       v.text("personne"),    //nolint:misspell // internal dest name
		"event_change": v.text("changement"),  //nolint:misspell // internal dest name
		"conversation": v.text("discussion"),  //nolint:misspell // internal dest name
		"domain":       v.text("domaine"),     //nolint:misspell // internal dest name
		"team":         v.text("equipe"),      //nolint:misspell // internal dest name
		"topic":        v.text("sujet"),       //nolint:misspell // internal dest name
		"account":      v.text("compte"),      //nolint:misspell // internal dest name
		"source_type":  v.text("type_source"), //nolint:misspell // internal dest name
	}
}

// A checked `follow set`, run only once the owner approved it.
type followWrite func(ctx context.Context, keyID, approval int64, by, now string) (store.FollowSetResult, error)

func followSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	var write followWrite
	var err error
	if v.has("rule") {
		write, err = followRuleWrite(ctx, native, v)
	} else {
		if !v.has("niveau") { //nolint:misspell // internal dest name
			return failUsage(native, internal, "the following arguments are required: --level", wantJSON, stdout, stderr)
		}
		write, err = followAxisWrite(ctx, native, v)
	}
	if err != nil {
		return followEntityFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	keyID, named := v.intValue("cle_client") //nolint:misspell // internal dest name
	if named {
		if _, err := native.db.ActiveClientKey(ctx, keyID); err != nil {
			return clientKeyFailure(native, internal, keyID, err, wantJSON, stdout, stderr)
		}
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	result, err := write(ctx, keyID, approval.ID, v.globals.actor, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	name, err := native.db.FollowRefNames(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{followRulesField(result, name, native.rt.tr, len(v.all("personne")) > 1)}
	if len(result.Replaced) > 0 {
		fields = append(fields, fld("remplace", int64ListValue(result.Replaced))) //nolint:misspell // internal key, translated at the boundary
	}
	var warnings []string
	if _, onMeeting := result.Rules[0].Rule.When[core.FactEventChange]; onMeeting && named {
		// a key's rule alone creates no calendar notice: a rule accepted and without effect would be a trap
		warnings = []string{native.rt.tr.T("msg.follow_rule.key_event_change")}
	}
	return succeed(native, internal, objectOf(fields...), warnings, wantJSON, stdout, stderr)
}

func followRulesField(result store.FollowSetResult, name core.FollowRefName, tr *core.Translator, many bool) core.Field {
	if !many {
		return fld("regle", followListedValue(result.Rules[0], name, tr)) //nolint:misspell // internal key, translated at the boundary
	}
	values := make([]core.Value, len(result.Rules))
	for i, line := range result.Rules {
		values[i] = followListedValue(line, name, tr)
	}
	return fld("regles", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
}

// nil when --priority is not given.
func followPriorityFlag(v *leafValues) *int64 {
	if priority, ok := v.intValue("priority"); ok {
		return &priority
	}
	return nil
}

func followRuleWrite(ctx context.Context, native nativeRead, v *leafValues) (followWrite, error) {
	tr := native.rt.tr
	alone := !v.has("niveau") //nolint:misspell // internal dest name
	for _, value := range followAxisOptions(v) {
		alone = alone && value == ""
	}
	if !alone {
		return nil, &core.AppError{Reason: tr.T("msg.follow_rule.rule_alone")}
	}
	rule, err := followRuleOfOptions(ctx, native, v)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, keyID, approval int64, by, now string) (store.FollowSetResult, error) {
		return native.db.FollowSetRule(ctx, rule, keyID, approval, by, now)
	}, nil
}

func followRuleOfOptions(ctx context.Context, native nativeRead, v *leafValues) (core.FollowConditionRule, error) {
	tr := native.rt.tr
	rule, err := native.db.ResolveFollowRuleText(ctx, v.text("rule"), tr)
	if err != nil {
		return rule, err
	}
	if priority := followPriorityFlag(v); priority != nil {
		if rule.Priority != nil {
			return rule, &core.AppError{Reason: tr.T("msg.follow_rule.priority_twice")}
		}
		rule.Priority = priority
	}
	return rule, nil
}

func followAxisWrite(ctx context.Context, native nativeRead, v *leafValues) (followWrite, error) {
	if persons := v.all("personne"); len(persons) > 1 { //nolint:misspell // internal dest name
		return followPeopleWrite(ctx, native, v, persons)
	}
	axis, raw, err := core.SelectFollowAxis(followAxisOptions(v), native.rt.tr)
	if err != nil {
		return nil, err
	}
	value, err := core.ValidateFollowTargetValue(axis, raw, native.rt.tr)
	if err != nil {
		return nil, err
	}
	target, err := native.db.ResolveFollowTarget(ctx, axis, value)
	if err != nil {
		return nil, err
	}
	level := v.choice("niveau") //nolint:misspell // internal dest name
	if err := core.ValidateFollowLevel(level, native.rt.tr); err != nil {
		return nil, err
	}
	priority := followPriorityFlag(v)
	return func(ctx context.Context, keyID, approval int64, by, now string) (store.FollowSetResult, error) {
		return native.db.FollowSet(ctx, target, level, priority, keyID, approval, by, now)
	}, nil
}

func followPeopleWrite(ctx context.Context, native nativeRead, v *leafValues, persons []string) (followWrite, error) {
	tr := native.rt.tr
	axes := followAxisOptions(v)
	axes["sender"] = persons[0]
	if _, _, err := core.SelectFollowAxis(axes, tr); err != nil {
		return nil, err
	}
	targets := []core.FollowTarget{}
	seen := map[int64]bool{}
	for _, person := range persons {
		value, err := core.ValidateFollowTargetValue("sender", person, tr)
		if err != nil {
			return nil, err
		}
		if value == "" {
			return nil, &core.AppError{Reason: tr.T("msg.services_suivi.one_axis")}
		}
		target, err := native.db.ResolveFollowTarget(ctx, "sender", value)
		if err != nil {
			return nil, err
		}
		if target.PersonID == nil || seen[*target.PersonID] {
			continue
		}
		seen[*target.PersonID] = true
		targets = append(targets, target)
	}
	level := v.choice("niveau") //nolint:misspell // internal dest name
	if err := core.ValidateFollowLevel(level, tr); err != nil {
		return nil, err
	}
	priority := followPriorityFlag(v)
	return func(ctx context.Context, keyID, approval int64, by, now string) (store.FollowSetResult, error) {
		return native.db.FollowSetMany(ctx, targets, level, priority, keyID, approval, by, now)
	}, nil
}

func followPriorityVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	ctx := context.Background()
	priority, err := core.FollowPriorityOf(v.pos(1), native.rt.tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	found, validTo, err := native.db.FollowRuleStatus(ctx, id)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if err := core.CanRemoveFollowRule(found, validTo, id, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	line, err := native.db.FollowSetPriority(ctx, id, priority, approval.ID, v.globals.actor, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	name, err := native.db.FollowRefNames(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(fld("regle", followListedValue(line, name, native.rt.tr))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func followEntityFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	var refusal *store.GovernanceEntityError
	if errors.As(err, &refusal) {
		genreKey := map[string]string{ //nolint:misspell // internal kind names, shared with Python
			"channel": "msg.services_regles.kind_channel",
			"person":  "msg.services_regles.kind_person",
			"topic":   "msg.services_regles.kind_topic",
			"compte":  "compte",
			"group":   "msg.services_regles.kind_group",
			"space":   "msg.follow_rule.fact.space",
		}[refusal.Kind]
		candidates := refusal.Candidates
		if !refusal.Ambiguous {
			candidates = nil
		}
		failure := entityRefusal(native, genreKey, refusal.Ref, candidates)
		return failCode(native, internal, failure.code, failure.reason, wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
}
