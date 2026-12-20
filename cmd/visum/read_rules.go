// The native read-only rules family (issue #401): `rule list` and `rule show` with their target
// filters resolved the way `services_rule.cible` resolves them, `follow list`, and the wake-up pace
// listing under the `wakeup` group. Write verbs stay with Python; `rule list --account/--space`
// also stay with Python (the store exports no account/space listing to resolve them against).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// ruleTargetRefusal is a target-filter refusal of `rule list`, carrying its catalogue code.
type ruleTargetRefusal struct {
	code   string
	reason string
}

func (e *ruleTargetRefusal) Error() string { return e.reason }

// runRule answers the `rule` group.
func runRule(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, ruleGroupDecl())
}

func ruleGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"add":     {internal: "rule ajouter"}, //nolint:misspell // internal command name, translated at the boundary
		"attach":  ruleAttachDecl(),
		"confirm": ruleConfirmDecl(),
		"list": {
			internal: "rule lister", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--moment", dest: "moment", kind: optAppendChoice, choices: core.RuleMoments},
				{flag: "--person", dest: "personne", kind: optAppendText},                                                      //nolint:misspell // internal dest name
				{flag: "--group", dest: "groupe", kind: optAppendText},                                                         //nolint:misspell // internal dest name
				{flag: "--topic", dest: "sujet", kind: optAppendText},                                                          //nolint:misspell // internal dest name
				{flag: "--conversation", dest: "discussion", kind: optAppendText},                                              //nolint:misspell // internal dest name
				{flag: "--conversation-type", dest: "type_discussion", kind: optAppendChoice, choices: core.StyleChannelTypes}, //nolint:misspell // internal dest name
				{flag: "--account", dest: "compte", kind: optAppendText},                                                       //nolint:misspell // internal dest name
				{flag: "--space", dest: "espace", kind: optAppendText},                                                         //nolint:misspell // internal dest name
				{flag: "--to-sort", dest: "a_trier", kind: optFlag},                                                            //nolint:misspell // internal dest name
				{flag: "--all", dest: "toutes", kind: optFlag},                                                                 //nolint:misspell // internal dest name
				{flag: "--limit", dest: "limite", kind: optInt},                                                                //nolint:misspell // internal dest name
			}},
			native: ruleListVerb,
			when:   func(v *leafValues) bool { return !v.has("compte") && !v.has("espace") }, //nolint:misspell // internal dest name
		},
		"remove": ruleRemoveDecl(),
		"show": {
			internal: "rule voir", //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, isInt: true}}},
			native:   ruleShowVerb,
		},
	}
	return groupDecl{object: "rule", verbs: verbs, order: sortedVerbs(verbs)}
}

// ruleListVerb answers `rule list` natively.
func ruleListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	targets, refusal, err := resolveRuleTargets(native, v)
	if refusal != nil {
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	sink := &warnSink{}
	result, err := native.db.RuleList(ctx, store.RuleListOptions{
		NowISO:     nowISO(native),
		All:        v.flag("toutes"),  //nolint:misspell // internal dest name
		ToSortOnly: v.flag("a_trier"), //nolint:misspell // internal dest name
		Moments:    v.all("moment"),
		Targets:    targets,
		Limit:      v.limitPtr("limite"), //nolint:misspell // internal dest name
		Location:   native.rt.loc,
		Warn:       sink.add,
		Translator: native.rt.tr,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Rules))
	for i, line := range result.Rules {
		values[i] = ruleLineValue(line)
	}
	data := objectOf(
		fld("regles", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// ruleShowVerb answers `rule show` natively.
func ruleShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	result, err := native.db.RuleShow(context.Background(), id, native.rt.loc, native.rt.tr)
	if err != nil {
		if errors.Is(err, store.ErrRuleNotFound) {
			reason := native.rt.tr.T("msg.services_rule.not_found", core.IntParam("id", id))
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	obj := ruleLineValue(result.RuleLine).Object
	obj.Set("le", nullableTextValue(result.At))
	if result.Origin != nil {
		obj.Set("origine", ruleOriginValue(result.Origin)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Replaced) > 0 {
		values := make([]core.Value, len(result.Replaced))
		for i, line := range result.Replaced {
			values[i] = ruleAncestryValue(line)
		}
		obj.Set("remplacees", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Trace) > 0 {
		values := make([]core.Value, len(result.Trace))
		for i, line := range result.Trace {
			values[i] = objectOf(
				fld("le", nullableTextValue(line.At)),
				fld("champ", core.StringValue(line.Field)),   //nolint:misspell // internal key, translated at the boundary
				fld("avant", nullableTextValue(line.Before)), //nolint:misspell // internal key, translated at the boundary
				fld("apres", nullableTextValue(line.After)),  //nolint:misspell // internal key, translated at the boundary
				fld("par", core.StringValue(line.By)),        //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("trace", core.ListValue(values))
	}
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}

// ruleOriginValue is one `origine` of `rule show`.
func ruleOriginValue(origin *store.RuleOrigin) core.Value {
	return objectOf(
		fld("table", core.StringValue(origin.Table)),
		fld("id", core.IntValue(origin.ID)),
		fld("texte", nullableTextValue(origin.Text)), //nolint:misspell // internal key, translated at the boundary
	)
}

// ruleAncestryValue is one replaced rule of `rule show` (`_ascendance`).
func ruleAncestryValue(line store.RuleAncestryLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("texte", core.StringValue(line.Text)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(line.Source)),
		fld("retiree_le", nullableTextValue(line.WithdrawnAt)), //nolint:misspell // internal key, translated at the boundary
		fld("parole", nullableTextValue(line.Approval)),        //nolint:misspell // internal key, translated at the boundary
	)
	if line.Citation != nil && *line.Citation != "" {
		obj.Set("citation", core.StringValue(*line.Citation))
	}
	if line.Origin != nil {
		obj.Set("origine", ruleOriginValue(line.Origin)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(line.Replaced) > 0 {
		values := make([]core.Value, len(line.Replaced))
		for i, nested := range line.Replaced {
			values[i] = ruleAncestryValue(nested)
		}
		obj.Set("remplacees", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// resolveRuleTargets resolves the target filters of `rule list` in the OPTIONS_AXE order of the
// reference, deduping each axis the way `_cibles` does.
func resolveRuleTargets(native nativeRead, v *leafValues) (core.RuleTargetSet, *ruleTargetRefusal, error) {
	var targets core.RuleTargetSet
	axes := []struct {
		dest    string
		apply   func(id int64)
		resolve func(ref string) (int64, *ruleTargetRefusal, error)
	}{
		{"personne", func(id int64) { targets.Person = append(targets.Person, id) }, //nolint:misspell // internal dest name
			func(ref string) (int64, *ruleTargetRefusal, error) { return resolveRulePerson(native, ref) }},
		{"groupe", func(id int64) { targets.Group = append(targets.Group, id) }, //nolint:misspell // internal dest name
			func(ref string) (int64, *ruleTargetRefusal, error) { return resolveRuleGroup(native, ref) }},
		{"sujet", func(id int64) { targets.Topic = append(targets.Topic, id) }, //nolint:misspell // internal dest name
			func(ref string) (int64, *ruleTargetRefusal, error) { return resolveRuleTopic(native, ref) }},
		{"discussion", func(id int64) { targets.Discussion = append(targets.Discussion, id) }, //nolint:misspell // internal dest name
			func(ref string) (int64, *ruleTargetRefusal, error) { return resolveRuleChannel(native, ref) }},
		{"compte", func(id int64) { targets.Account = append(targets.Account, id) }, //nolint:misspell // internal dest name
			func(ref string) (int64, *ruleTargetRefusal, error) { return resolveRuleAccount(native, ref) }},
		{"espace", func(id int64) { targets.Space = append(targets.Space, id) }, //nolint:misspell // internal dest name
			func(ref string) (int64, *ruleTargetRefusal, error) { return resolveRuleSpace(native, ref) }},
	}
	for _, axis := range axes {
		seen := map[int64]bool{}
		for _, ref := range v.all(axis.dest) {
			id, refusal, err := axis.resolve(ref)
			if refusal != nil || err != nil {
				return core.RuleTargetSet{}, refusal, err
			}
			if !seen[id] {
				seen[id] = true
				axis.apply(id)
			}
		}
	}
	seenTypes := map[string]bool{}
	for _, ref := range v.all("type_discussion") { //nolint:misspell // internal dest name
		if !seenTypes[ref] {
			seenTypes[ref] = true
			targets.ConversationType = append(targets.ConversationType, ref)
		}
	}
	return targets, nil, nil
}

// entityRefusal builds the `_unique` refusal of one axis.
func entityRefusal(native nativeRead, genreKey, ref string, candidates []string) *ruleTargetRefusal {
	tr := native.rt.tr
	genre := tr.T(genreKey)
	if candidates == nil {
		return &ruleTargetRefusal{code: "introuvable", //nolint:misspell // internal error code
			reason: tr.T("msg.services_regles.entity_not_found", core.StringParam("genre", genre), core.StringParam("ref", ref))}
	}
	return &ruleTargetRefusal{code: "reference_ambigue", //nolint:misspell // internal error code
		reason: tr.T("msg.services_regles.entity_ambiguous", core.StringParam("genre", genre), core.StringParam("ref", ref),
			core.StringParam("candidats", strings.Join(candidates, "; ")))} //nolint:misspell // locale parameter name shared with Python
}

// personNotFoundRefusal is the `personne_introuvable` refusal naming a reference.
func personNotFoundRefusal(native nativeRead, ref string) *ruleTargetRefusal {
	return &ruleTargetRefusal{code: "personne_introuvable", //nolint:misspell // internal error code
		reason: native.rt.tr.T("msg.services_memoire.person_not_found", core.StringParam("ref", ref))}
}

// ambiguousPersonRefusal rebuilds the candidate list of an ambiguous person reference.
func ambiguousPersonRefusal(native nativeRead, ref string) *ruleTargetRefusal {
	tr := native.rt.tr
	candidateList := ""
	if hits, err := native.db.PersonSearch(context.Background(), ref, nil, native.rt.loc); err == nil && len(hits.Results) > 0 {
		top := hits.Results[0].Score
		parts := []string{}
		for _, hit := range hits.Results {
			if hit.Score != top {
				continue
			}
			parts = append(parts, fmt.Sprintf("#%d %s [%s] (%.2f)", hit.ID, hit.Name, hit.Slug, hit.Score))
		}
		candidateList = strings.Join(parts, tr.ListSeparator())
	}
	return &ruleTargetRefusal{code: "reference_ambigue", //nolint:misspell // internal error code
		reason: tr.T("msg.services_memoire.ambiguous_person", core.StringParam("ref", ref), core.StringParam("candidats", candidateList))} //nolint:misspell // locale parameter name shared with Python
}

// resolveRulePerson is the exact person resolution of `services_rule.cible`.
func resolveRulePerson(native nativeRead, ref string) (int64, *ruleTargetRefusal, error) {
	result, err := native.db.PersonShow(context.Background(), ref, native.rt.loc)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrPersonNotFound):
			return 0, personNotFoundRefusal(native, ref), nil
		case errors.Is(err, store.ErrAmbiguousPerson):
			return 0, ambiguousPersonRefusal(native, ref), nil
		default:
			return 0, nil, err
		}
	}
	if result.ResolutionNote != "" && rulePersonScore(native, ref, result.Profile.ID) < 1.0 {
		tr := native.rt.tr
		return 0, &ruleTargetRefusal{code: "reference_ambigue", //nolint:misspell // internal error code
			reason: tr.T("msg.services_memoire.fuzzy_write_refused", core.StringParam("ref", ref),
				core.IntParam("id", result.Profile.ID), core.StringParam("nom", result.Profile.Name),
				core.StringParam("slug", result.Profile.Slug))}, nil //nolint:misspell // internal param name
	}
	if result.Profile.Archived {
		return 0, personNotFoundRefusal(native, ref), nil
	}
	return result.Profile.ID, nil, nil
}

// rulePersonScore is the search score of one person for a reference, 0 when the search misses it:
// the exact write resolution refuses an approximate match below a perfect score.
func rulePersonScore(native nativeRead, ref string, id int64) float64 {
	hits, err := native.db.PersonSearch(context.Background(), ref, nil, native.rt.loc)
	if err != nil {
		return 0
	}
	for _, hit := range hits.Results {
		if hit.ID == id {
			return hit.Score
		}
	}
	return 0
}

// resolveRuleGroup is the group resolution of `services_rule.cible`.
func resolveRuleGroup(native nativeRead, ref string) (int64, *ruleTargetRefusal, error) {
	profile, err := native.db.GroupShow(context.Background(), ref, nowISO(native), native.rt.loc)
	if err != nil {
		if errors.Is(err, store.ErrGroupNotFound) {
			return 0, entityRefusal(native, "msg.services_regles.kind_group", ref, nil), nil
		}
		return 0, nil, err
	}
	return profile.ID, nil, nil
}

// resolveRuleTopic is the topic resolution of `services_regles.trouver_sujet`.
func resolveRuleTopic(native nativeRead, ref string) (int64, *ruleTargetRefusal, error) {
	result, err := native.db.TopicList(context.Background(), "")
	if err != nil {
		return 0, nil, err
	}
	trimmed := strings.TrimSpace(ref)
	if isAllDigits(trimmed) {
		if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			for _, topic := range result.Topics {
				if topic.ID == id {
					return id, nil, nil
				}
			}
		}
	}
	matches := []store.TopicLine{}
	for _, topic := range result.Topics {
		if topic.Slug == trimmed {
			matches = append(matches, topic)
		}
	}
	if len(matches) == 0 {
		normalized := core.NormalizeName(trimmed)
		for _, topic := range result.Topics {
			if normalized != "" && core.NormalizeName(topic.Caption) == normalized {
				matches = append(matches, topic)
			}
		}
	}
	if len(matches) == 0 {
		return 0, entityRefusal(native, "msg.services_regles.kind_topic", ref, nil), nil
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].ID < matches[j].ID }) //nolint:gocritic // stable id order, like the reference table scans
	if len(matches) > 1 {
		candidates := make([]string, 0, len(matches))
		for _, topic := range matches {
			label := topic.Caption
			if label == "" {
				label = topic.Slug
			}
			candidates = append(candidates, fmt.Sprintf("#%d %s", topic.ID, label))
		}
		return 0, entityRefusal(native, "msg.services_regles.kind_topic", ref, candidates), nil
	}
	return matches[0].ID, nil, nil
}

// resolveRuleChannel is the conversation resolution of `services_regles.trouver_canal`.
func resolveRuleChannel(native nativeRead, ref string) (int64, *ruleTargetRefusal, error) {
	big := 1000000
	result, err := native.db.ChannelList(context.Background(), store.ChannelListOptions{
		Limit: &big, Location: native.rt.loc, Now: nowISO(native),
	})
	if err != nil {
		return 0, nil, err
	}
	trimmed := strings.TrimSpace(ref)
	if isAllDigits(trimmed) {
		if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			for _, channel := range result.Channels {
				if channel.ID == id {
					return id, nil, nil
				}
			}
		}
	}
	matches := []store.ChannelLine{}
	for _, channel := range result.Channels {
		if channel.ExternalRef == trimmed {
			matches = append(matches, channel)
		}
	}
	if len(matches) == 0 {
		normalized := core.NormalizeName(trimmed)
		for _, channel := range result.Channels {
			title := ""
			if channel.Title != nil {
				title = *channel.Title
			}
			if normalized != "" && strings.Contains(core.NormalizeName(title), normalized) {
				matches = append(matches, channel)
			}
		}
	}
	if len(matches) == 0 {
		return 0, entityRefusal(native, "msg.services_regles.kind_channel", ref, nil), nil
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].ID < matches[j].ID }) //nolint:gocritic // stable id order, like the reference table scans
	if len(matches) > 1 {
		candidates := make([]string, 0, len(matches))
		for _, channel := range matches {
			label := "None"
			if channel.Title != nil {
				label = *channel.Title
			}
			candidates = append(candidates, fmt.Sprintf("#%d %s", channel.ID, label))
		}
		return 0, entityRefusal(native, "msg.services_regles.kind_channel", ref, candidates), nil
	}
	return matches[0].ID, nil, nil
}

// isAllDigits reports whether text is a non-empty run of digits.
func isAllDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, ch := range text {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

// runFollow answers the `follow` group.
func runFollow(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, followGroupDecl())
}

func followGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"list": {
			internal: "suivi lister", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--all", dest: "toutes", kind: optFlag}, //nolint:misspell // internal dest name
			}},
			native: followListVerb,
		},
		"remove": followRemoveDecl(),
		"set":    followSetDecl(),
	}
	return groupDecl{object: "follow", verbs: verbs, order: sortedVerbs(verbs)}
}

// followListVerb answers `follow list` natively.
func followListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.FollowList(context.Background(), v.flag("toutes")) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Rules))
	for i, line := range result.Rules {
		values[i] = followLineValue(line)
	}
	data := objectOf(
		fld("regles", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// paceLineValue formats one wake-up pace for JSON output.
func paceLineValue(line store.PaceLine) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("axe", core.StringValue(line.Axis)),                        //nolint:misspell // internal key, translated at the boundary
		fld("cible", nullableTextValue(line.Target)),                   //nolint:misspell // internal key, translated at the boundary
		fld("toutes_les_min", core.IntValue(int64(line.EveryMinutes))), //nolint:misspell // internal key, translated at the boundary
		fld("raison", core.StringValue(line.Reason)),                   //nolint:misspell // internal key, translated at the boundary
		fld("fin_le", nullableTextValue(line.EndsAt)),                  //nolint:misspell // internal key, translated at the boundary
	)
}

// paceListVerb answers `wakeup pace list` natively.
func paceListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.PaceList(context.Background(), nowISO(native), native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Paces))
	for i, line := range result.Paces {
		values[i] = paceLineValue(line)
	}
	data := objectOf(
		fld("rythmes", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// ruleTargetAxisInternal is the internal name of one English target axis of a shown rule.
func ruleTargetAxisInternal(axis string) string {
	switch axis {
	case "conversation":
		return "discussion" //nolint:misspell // internal axis name, shared with Python
	case "person":
		return "personne" //nolint:misspell // internal axis name, shared with Python
	case "group":
		return "groupe" //nolint:misspell // internal axis name, shared with Python
	case "topic":
		return "sujet" //nolint:misspell // internal axis name, shared with Python
	case "conversation_type":
		return "type_discussion" //nolint:misspell // internal axis name, shared with Python
	case "account":
		return "compte" //nolint:misspell // internal axis name, shared with Python
	case "space":
		return "espace" //nolint:misspell // internal axis name, shared with Python
	case "case":
		return "dossier" //nolint:misspell // internal axis name, shared with Python
	default:
		return axis
	}
}

// orderedRuleAxes lists the target axes of a shown rule in the order of its stored target rows (the order
// Python's dict keeps); axes the order does not name follow, sorted.
func orderedRuleAxes(rule store.RuleLine) []string {
	axes := make([]string, 0, len(rule.Targets))
	seen := map[string]bool{}
	for _, axis := range rule.TargetOrder {
		if _, ok := rule.Targets[axis]; ok && !seen[axis] {
			seen[axis] = true
			axes = append(axes, axis)
		}
	}
	rest := []string{}
	for axis := range rule.Targets {
		if !seen[axis] {
			rest = append(rest, axis)
		}
	}
	sort.Strings(rest)
	return append(axes, rest...)
}
