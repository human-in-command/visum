// The native `visum welcome` command (from `cmd_accueil` in `services_accueil.py`):
// everything a fresh session must read from the database — role, mandates, wake-ups,
// to-handle counts, rules, people, pre-flight — in one answer. Strictly read-only in Go: the
// welcomed-version recording of the reference is not repeated, and `--short` is a pure read
// in both implementations.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

// welcomeDocPaths are the three documents the role lines cite (`DOCS` of the reference).
var welcomeDocPaths = []struct{ key, rel string }{
	{"readme", "README.md"},
	{"agents", "AGENTS.md"},
	{"guide", "docs/guides/ASSISTANT.md"},
}

// runWelcome answers `welcome [--short]` natively.
func runWelcome(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "accueil" //nolint:misspell // internal command name, shared with Python
	const public = "welcome"
	parsed := parseLeaf(argv[req.index+1:], before, leafSpec{allowShort: true})
	if parsed.help {
		return pythonDelegate(argv, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if unrecognized := append(append([]string{}, parsed.unknown...), parsed.positionals...); len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	tr := native.rt.tr
	mode := strings.ToLower(strings.TrimSpace(native.conf.Opt("approval", "verify")))
	if mode == "" {
		mode = "none"
	}
	switch mode {
	case "none", "notes", "bridge":
	default:
		return writeFailure(internal, &core.AppError{Code: "config_invalide",
			Reason: tr.T("erreur.approval.verify_inconnu",
				core.StringParam("valeur", mode), core.StringParam("valeurs", "none | notes | bridge"))},
			native.now, native.rt.loc, tr, wantJSON, stdout, stderr)
	}
	opts := store.WelcomeOptions{
		NowISO: core.ToUTCISO(native.now), Location: native.rt.loc, Translator: tr,
		Short: parsed.short, DefaultMark: native.rt.conf.Opt("general", "marque_defaut"),
	}
	opts.LearningWindowDays = confIntValue(native.conf, "apprentissage", "fenetre_jours", core.LearningWindowDays)
	opts.LearningCap = confIntValue(native.conf, "apprentissage", "plafond", core.LearningDefaultCap)
	opts.LearningIntervalDays = confIntValue(native.conf, "apprentissage", "intervalle_jours", core.LearningMaintenanceIntervalDays)
	opts.EmbeddingModel = strings.TrimSpace(native.conf.Opt("recherche", "modele"))
	if opts.EmbeddingModel == "" {
		opts.EmbeddingModel = "multilingual-e5-small"
	}
	result, err := native.db.Welcome(context.Background(), opts)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	warnings := []string{}
	complement, complementWarning := welcomeComplement(native, tr)
	if complementWarning != "" {
		warnings = append(warnings, complementWarning)
	}
	if result.OnboardingWarn != "" {
		warnings = append(warnings, result.OnboardingWarn)
	}
	data := welcomeData(result, native, mode, complement, parsed.short)
	return writeSuccess(internal, core.Translate(data, tr), warnings, native.now,
		native.rt.loc, tr, native.rt.lang, wantJSON, stdout, stderr)
}

// welcomeData builds the internal data object of `welcome`, in the reference order.
func welcomeData(result store.WelcomeResult, native nativeRead, approvalMode string, complement []string, short bool) core.Value {
	tr := native.rt.tr
	obj := core.NewOrderedObject()
	obj.Set("titulaire", core.StringValue(result.Owner)) //nolint:misspell // internal key, translated at the boundary
	if fresh, present := welcomeNews(result, native, short); present {
		obj.Set("nouveautes", fresh) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Onboarding != nil {
		obj.Set("mise_en_service", onboardingValue(*result.Onboarding, native)) //nolint:misspell // internal key, translated at the boundary
	}
	role := welcomeRoleLines(result.Owner, native, tr)
	role = append(role, complement...)
	if short {
		role = append(append([]string{}, role[:minInt(4, len(role))]...), role[minInt(11, len(role)):]...)
	}
	obj.Set("role", strListValue(role))
	obj.Set("phase", nullableTextValue(result.Phase))
	autoKey := "accueil.interrupteur_actif"
	if result.AutoSuspended {
		autoKey = "accueil.interrupteur_coupe"
	}
	obj.Set("interrupteur_auto", core.StringValue(tr.T(autoKey)))                          //nolint:misspell // internal key, translated at the boundary
	obj.Set("verification_accord", core.StringValue(tr.T("accueil.accord."+approvalMode))) //nolint:misspell // internal key, translated at the boundary
	mandates := make([]core.Value, len(result.Mandates))
	for i, mandate := range result.Mandates {
		mandates[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mandate.ID)},
			core.Field{Key: "titre", Value: nullableTextValue(mandate.Title)},               //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "texte", Value: nullableTextValue(mandate.Text)},                //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "origine", Value: nullableTextValue(mandate.Origin)},            //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "supervision", Value: nullableTextValue(mandate.Supervision)},   //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "engagement", Value: core.StringValue(mandate.Commitment)},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "expire_paris", Value: nullableTextValue(mandate.ExpiresLocal)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "regles", Value: strListValue(mandate.Rules)},                   //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("mandats_actifs", core.ListValue(mandates)) //nolint:misspell // internal key, translated at the boundary
	wakeups := make([]core.Value, len(result.OpenWakeups))
	for i, wake := range result.OpenWakeups {
		wakeups[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(wake.ID)},
			core.Field{Key: "motif", Value: core.StringValue(wake.Cause)},               //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "le", Value: nullableTextValue(wake.AtLocal)},               //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "pris_en_compte", Value: core.BoolValue(wake.Acknowledged)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("reveils_ouverts", core.ListValue(wakeups)) //nolint:misspell // internal key, translated at the boundary
	if len(result.FailedWakeups) > 0 {
		failed := make([]core.Value, len(result.FailedWakeups))
		for i, wake := range result.FailedWakeups {
			failed[i] = core.ObjectValue(core.NewOrderedObject(
				core.Field{Key: "id", Value: core.IntValue(wake.ID)},
				core.Field{Key: "motif", Value: core.StringValue(wake.Cause)}, //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "le", Value: nullableTextValue(wake.AtLocal)}, //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "voir", Value: core.StringValue(wake.Show)},   //nolint:misspell // internal key, translated at the boundary
			))
		}
		obj.Set("reveils_rates", core.ListValue(failed)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("a_traiter", welcomeToHandleValue(result.ToHandle, tr)) //nolint:misspell // internal key, translated at the boundary
	if result.Duplicates > 0 {
		obj.Set("fiches_a_rapprocher", core.StringValue( //nolint:misspell // internal key, translated at the boundary
			fmt.Sprintf("%d (`%s person duplicates`)", result.Duplicates, tr.Prog)))
	}
	if result.GroupsLine != "" {
		obj.Set("groupes_a_decider", core.StringValue(result.GroupsLine)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Paces) > 0 {
		paces := make([]core.Value, len(result.Paces))
		for i, pace := range result.Paces {
			paces[i] = paceValue(pace)
		}
		obj.Set("rythmes_reveil", core.ListValue(paces)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("styles_a_valider", core.IntValue(int64(result.StylesToValidate))) //nolint:misspell // internal key, translated at the boundary
	uncertain := make([]core.Value, len(result.Uncertain))
	for i, send := range result.Uncertain {
		uncertain[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "envoi", Value: core.IntValue(send.ID)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "type", Value: core.StringValue(send.Type)},
			core.Field{Key: "le", Value: nullableTextValue(send.AtLocal)},  //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "canal", Value: ptrIntValue(send.ChannelID)},   //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "message", Value: ptrIntValue(send.MessageID)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("envois_incertains", core.ListValue(uncertain)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("recherche", core.StringValue(searchLineOf(native, tr)))
	obj.Set("apprentissage", welcomeLearningValue(result.Learning, short))
	preflight := make([]core.Value, 0, 8)
	for i := 1; i <= 8; i++ {
		preflight = append(preflight, core.StringValue(tr.T(fmt.Sprintf("accueil.preflight.%d", i))))
	}
	obj.Set("preflight", core.ListValue(preflight))
	obj.Set("rappel_engagement", core.StringValue(tr.T("msg.preflight.commitment_reminder"))) //nolint:misspell // internal key, translated at the boundary
	if short {
		obj.Set("regles", core.IntValue(int64(len(result.Rules))))             //nolint:misspell // internal key, translated at the boundary
		obj.Set("regles_a_trier", core.IntValue(int64(result.RulesToSort)))    //nolint:misspell // internal key, translated at the boundary
		obj.Set("regles_suivi", core.IntValue(int64(len(result.FollowRules)))) //nolint:misspell // internal key, translated at the boundary
		obj.Set("personnes_cles", core.IntValue(int64(result.KeyPeopleCount))) //nolint:misspell // internal key, translated at the boundary
		obj.Set("suite", core.StringValue(tr.T("accueil.suite")))              //nolint:misspell // internal key, translated at the boundary
		return core.ObjectValue(obj)
	}
	rules := make([]core.Value, len(result.Rules))
	for i, rule := range result.Rules {
		rules[i] = ruleLineValue(rule)
	}
	obj.Set("regles", core.ListValue(rules))                            //nolint:misspell // internal key, translated at the boundary
	obj.Set("regles_a_trier", core.IntValue(int64(result.RulesToSort))) //nolint:misspell // internal key, translated at the boundary
	people := make([]core.Value, len(result.KeyPeople))
	for i, person := range result.KeyPeople {
		people[i] = keyPersonValue(person)
	}
	obj.Set("personnes_cles", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
	follows := make([]core.Value, len(result.FollowRules))
	for i, rule := range result.FollowRules {
		follows[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(rule.ID)},
			core.Field{Key: "axe", Value: core.StringValue(rule.Axis)},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "cible", Value: nullableTextValue(rule.Target)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "niveau", Value: core.StringValue(rule.Level)},  //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("regles_suivi", core.ListValue(follows)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// welcomeToHandleValue is the `a_traiter` resume object.
func welcomeToHandleValue(resume store.WelcomeToHandle, tr *core.Translator) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "immediate", Value: core.IntValue(int64(resume.Immediate))},
		core.Field{Key: "point", Value: core.IntValue(int64(resume.Point))},
		core.Field{Key: "aucune", Value: core.IntValue(int64(resume.None))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "total", Value: core.IntValue(int64(resume.Total))},
		core.Field{Key: "a_confirmer", Value: core.IntValue(int64(resume.ToConfirm))},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "a_lire", Value: core.IntValue(int64(resume.ToRead))},                    //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "informatifs", Value: core.IntValue(int64(resume.Informational))},        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "traites", Value: core.IntValue(int64(resume.Handled))},                  //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "voir", Value: core.StringValue(fmt.Sprintf("`%s to-handle`", tr.Prog))}, //nolint:misspell // internal key, translated at the boundary
	))
}

// ruleLineValue is one rule of `welcome` (`affichage`).
func ruleLineValue(rule store.RuleLine) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "id", Value: core.IntValue(rule.ID)},
		core.Field{Key: "texte", Value: core.StringValue(rule.Text)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "source", Value: core.StringValue(rule.Source)},
	)
	if rule.ToSort {
		obj.Set("a_trier", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(rule.Moments) > 0 {
		obj.Set("moments", strListValue(rule.Moments))
	}
	if len(rule.Targets) > 0 {
		targets := core.NewOrderedObject()
		axes := orderedRuleAxes(rule)
		for _, axis := range axes {
			// The store keys the axes in English; the shown value carries the internal names so the
			// boundary translation renames the keys and the enumerated conversation types alike.
			targets.Set(ruleTargetAxisInternal(axis), strListValue(rule.Targets[axis])) //nolint:misspell // internal axis name, translated at the boundary
		}
		obj.Set("cibles", core.ObjectValue(targets)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.Approval != nil {
		obj.Set("parole", core.StringValue(*rule.Approval)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.Citation != nil {
		obj.Set("citation", core.StringValue(*rule.Citation))
	}
	if rule.Rank != nil {
		obj.Set("rang", core.IntValue(*rule.Rank)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.Ticket != nil {
		obj.Set("ticket", core.StringValue(*rule.Ticket))
	}
	if rule.Category != nil {
		obj.Set("categorie", core.StringValue(*rule.Category)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.ReplacedByID != nil {
		obj.Set("remplacee_par_id", core.IntValue(*rule.ReplacedByID)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.StatedAt != nil {
		obj.Set("dite_le", core.StringValue(*rule.StatedAt)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.EndsAt != nil {
		obj.Set("fin_le", core.StringValue(*rule.EndsAt)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.WithdrawnAt != nil {
		obj.Set("retiree_le", core.StringValue(*rule.WithdrawnAt)) //nolint:misspell // internal key, translated at the boundary
	}
	if rule.History != nil && *rule.History != "" {
		obj.Set("historique", core.StringValue(*rule.History)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// keyPersonValue is one key person (`_personnes_cles`).
func keyPersonValue(person store.WelcomeKeyPerson) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "nom", Value: nullableTextValue(person.Name)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "slug", Value: nullableTextValue(person.Slug)},
		core.Field{Key: "fonction", Value: nullableTextValue(person.Function)},                    //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "organisation", Value: nullableTextValue(person.Organization)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "confiance", Value: core.StringValue(person.Trust)},                       //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossiers_ouverts", Value: core.IntValue(person.OpenCases)},               //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "a_repondre", Value: core.IntValue(person.ToReply)},                       //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "derniere_interaction", Value: nullableTextValue(person.LastInteraction)}, //nolint:misspell // internal key, translated at the boundary
	)
	if len(person.History) > 0 {
		history := core.NewOrderedObject()
		keys := make([]string, 0, len(person.History))
		for key := range person.History {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			history.Set(key, core.StringValue(person.History[key]))
		}
		obj.Set("historique", core.ObjectValue(history)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// welcomeLearningValue is the `apprentissage` block.
func welcomeLearningValue(block core.LearningProactiveBlock, short bool) core.Value {
	obj := core.NewOrderedObject()
	obj.Set("echu", core.BoolValue(block.Due))                                           //nolint:misspell // internal key, translated at the boundary
	obj.Set("dernier_entre"+"tien_paris", nullableTextValue(block.LastMaintenanceLocal)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("intervalle_jours", core.IntValue(int64(block.IntervalDays)))                //nolint:misspell // internal key, translated at the boundary
	obj.Set("nb_signaux", core.IntValue(int64(block.SignalCount)))                       //nolint:misspell // internal key, translated at the boundary
	obj.Set("nb_masques", core.IntValue(int64(block.MaskedCount)))                       //nolint:misspell // internal key, translated at the boundary
	families := core.NewOrderedObject()
	keys := make([]string, 0, len(block.ByFamily))
	for key := range block.ByFamily {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		families.Set(key, core.IntValue(int64(block.ByFamily[key])))
	}
	obj.Set("par_famille", core.ObjectValue(families)) //nolint:misspell // internal key, translated at the boundary
	if !short {
		signals := make([]core.Value, len(block.Signals))
		for i, signal := range block.Signals {
			signals[i] = learningSignalValue(signal)
		}
		obj.Set("signaux", core.ListValue(signals)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("consigne", nullableTextValue(block.Instruction)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("voir", core.StringValue(block.See))              //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// learningSignalValue is one learning signal (`cle`, `famille`, `cible`, `metriques`,
// `statut_suivi`): internal keys, stored values, translated at the boundary.
func learningSignalValue(signal core.LearningSignal) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "cle", Value: core.StringValue(signal.Key)},        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "famille", Value: core.StringValue(signal.Family)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "score", Value: core.IntValue(int64(signal.Score))},
		core.Field{Key: "titre", Value: core.StringValue(signal.Title)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "raison", Value: core.StringValue(signal.Reason)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "action", Value: core.StringValue(signal.Action)},
		core.Field{Key: "cible", Value: learningTargetValue(signal.Target)},       //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "metriques", Value: learningMetricsValue(signal.Metrics)}, //nolint:misspell // internal key, translated at the boundary
	)
	if signal.Tracking == nil {
		obj.Set("statut_suivi", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	} else {
		obj.Set("statut_suivi", core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "etat", Value: core.StringValue(signal.Tracking.State)},        //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "jusqu_a", Value: nullableTextValue(signal.Tracking.Until)},    //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "raison", Value: nullableTextValue(signal.Tracking.Reason)},    //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "emis_le", Value: nullableTextValue(signal.Tracking.IssuedAt)}, //nolint:misspell // internal key, translated at the boundary
		)))
	}
	return core.ObjectValue(obj)
}

// learningTargetValue is the `cible` of a signal: only the fields the signal carries.
func learningTargetValue(target core.LearningSignalTarget) core.Value {
	obj := core.NewOrderedObject()
	setInt := func(key string, value *int64) {
		if value != nil {
			obj.Set(key, core.IntValue(*value)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	setText := func(key string, value *string) {
		if value != nil {
			obj.Set(key, core.StringValue(*value)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	setInt("personne_id", target.PersonID)
	setText("slug", target.Slug)
	setText("nom", target.Name)
	setText("sujet_texte", target.TopicText)      //nolint:misspell // internal key, translated at the boundary
	setText("slug_suggere", target.SuggestedSlug) //nolint:misspell // internal key, translated at the boundary
	setInt("dossier_id", target.CaseID)
	setText("titre", target.Title)
	setText("etat", target.State)
	setInt("canal_id", target.ChannelID)
	setInt("sujet_id", target.TopicID)
	setText("personne_nom", target.PersonName)  //nolint:misspell // internal key, translated at the boundary
	setText("canal_titre", target.ChannelTitle) //nolint:misspell // internal key, translated at the boundary
	setText("sujet_libelle", target.TopicLabel) //nolint:misspell // internal key, translated at the boundary
	setInt("rule_id", target.RuleID)
	setInt("autre_rule_id", target.OtherRuleID)
	return core.ObjectValue(obj)
}

// learningMetricsValue is the `metriques` of a signal: only the counted fields it carries.
func learningMetricsValue(metrics core.LearningSignalMetrics) core.Value {
	obj := core.NewOrderedObject()
	setInt := func(key string, value *int) {
		if value != nil {
			obj.Set(key, core.IntValue(int64(*value))) //nolint:misspell // internal key, translated at the boundary
		}
	}
	setText := func(key string, value *string) {
		if value != nil {
			obj.Set(key, core.StringValue(*value)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	setInt("messages", metrics.Messages)
	setInt("preflights", metrics.Preflights)
	setInt("jours", metrics.Days)
	setInt("nb_faits", metrics.FactCount)
	if metrics.AssumedFacts != nil {
		obj.Set("faits_supposes", strListValue(metrics.AssumedFacts)) //nolint:misspell // internal key, translated at the boundary
	}
	setText("style_statut", metrics.StyleStatus)
	if metrics.StyleIDs != nil {
		obj.Set("style_ids", int64ListValue(metrics.StyleIDs))
	}
	setText("echeance", metrics.Deadline)
	setInt("retard_jours", metrics.LateDays)
	setInt("inactif_jours", metrics.InactiveDays)
	setInt("propositions", metrics.Proposals)
	setInt("validees_telles_quelles", metrics.ValidatedAsIs) //nolint:misspell // internal key, translated at the boundary
	setInt("corrigees", metrics.Corrected)                   //nolint:misspell // internal key, translated at the boundary
	setInt("refusees", metrics.Refused)                      //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// welcomeRoleLines is `role`: the eleven fixed lines in the owner's name, the documents
// cited by absolute path when the installation holds them, by frozen URL otherwise.
func welcomeRoleLines(owner string, native nativeRead, tr *core.Translator) []string {
	root, _ := welcomeInstallRoot()
	params := []core.Param{
		core.StringParam("nom", owner),
	}
	for _, doc := range welcomeDocPaths {
		ref := fmt.Sprintf("%s/blob/v%s/%s", core.NewsRepoURL, version, doc.rel)
		if root != "" {
			path := filepath.Join(root, filepath.FromSlash(doc.rel))
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				ref = path
			}
		}
		params = append(params, core.StringParam(doc.key, ref))
	}
	lines := make([]string, 0, 11)
	for i := 1; i <= 11; i++ {
		lines = append(lines, tr.T(fmt.Sprintf("accueil.role.%d", i), params...))
	}
	return lines
}

// welcomeInstallRoot is the installation root (the folder holding the package), found the
// way the update lock finds it: PYTHONPATH, then the executable, then the working directory.
func welcomeInstallRoot() (string, bool) {
	_, root, ok := discoveredPackageDirs()
	return root, ok
}

// welcomeComplement is `complement_local`: the installation's own lines of the role.
func welcomeComplement(native nativeRead, tr *core.Translator) ([]string, string) {
	path := strings.TrimSpace(native.conf.Opt("welcome", "extra_file"))
	if path == "" {
		return nil, ""
	}
	path = expandUser(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, tr.T("msg.services_accueil.extra_file_unreadable",
			core.StringParam("chemin", path), core.StringParam("detail", err.Error())) //nolint:misspell // message parameter names, shared with Python
	}
	lines := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) == 0 {
		return nil, ""
	}
	return append([]string{tr.T("accueil.complement")}, lines...), ""
}

// welcomeNews is the `nouveautes` block: the new-since section when the installed version is
// newer than the last welcomed one. The git titles stay a local, offline read.
func welcomeNews(result store.WelcomeResult, native nativeRead, short bool) (core.Value, bool) {
	tr := native.rt.tr
	seen := core.NormalizeVersion(result.SeenVersion)
	installed := core.NormalizeVersion(version)
	if !core.IsNewerVersion(installed, seen) {
		return core.Value{}, false
	}
	titles, hasTitles := welcomeGitTitles(seen, installed)
	if short {
		line, ok := core.NewsShortLine(tr, seen, installed, titles, hasTitles, core.NewsLineLimit)
		if !ok {
			return core.Value{}, false
		}
		return core.StringValue(line), true
	}
	return core.NewsSection(tr, seen, installed, titles, hasTitles, "", core.NewsLineLimit)
}

// welcomeGitTitles is `titres_git`: local commit subjects between the two version tags.
func welcomeGitTitles(seen, installed string) ([]string, bool) {
	root, found := welcomeInstallRoot()
	if !found {
		return nil, false
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil, false
	}
	tagA, okA := core.VersionTag(seen)
	tagB, okB := core.VersionTag(installed)
	if !okA || !okB {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "log", fmt.Sprintf("%s..%s", tagA, tagB), "--format=%s")
	cmd.Dir = root
	output, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	text := strings.TrimSuffix(string(output), "\n")
	if text == "" {
		return []string{}, true
	}
	return strings.Split(text, "\n"), true
}

// searchLineOf is `ligne_etat`: the semantic-search status line, without a network call or
// a model load. Uses the native Go ONNX installation files (zero Python venv).
func searchLineOf(native nativeRead, tr *core.Translator) string {
	settings := searchONNXSettings(native.conf)
	if len(onnx.MissingFiles(settings)) > 0 {
		return tr.T("msg.services_recherche.status_not_installed")
	}
	state, err := native.db.SearchState(context.Background(), settings.Model, native.rt.loc)
	if err != nil {
		return tr.T("msg.services_recherche.status_unreadable", core.StringParam("detail", "Exception")) //nolint:misspell // message parameter names, shared with Python
	}
	last := ""
	if state.LastBatch != nil && state.LastBatch.AtLocal != nil {
		last = tr.T("msg.services_recherche.status_last_batch", core.StringParam("when", *state.LastBatch.AtLocal))
	}
	return tr.T("msg.services_recherche.status",
		core.IntParam("indexed", int64(state.Indexed)), core.IntParam("documents", int64(state.Documents)),
		core.IntParam("pending", int64(state.Pending)), core.StringParam("model", settings.Model),
		core.StringParam("last", last))
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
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
