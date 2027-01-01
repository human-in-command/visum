// A full `welcome` records the welcomed version once it is shown (welcome_news.go); `--short` is a pure read.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

func runWelcome(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "accueil" //nolint:misspell // internal command name, shared with Python
	const public = "welcome"
	parsed := parseLeaf(argv[req.index+1:], before, leafSpec{allowShort: true})
	if parsed.help {
		return writeHelp(argv, "welcome", stdout, stderr)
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
	if err := seeWakeups(context.Background(), native, parsed.globals); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	tr := native.rt.tr
	mode, refused := welcomeApprovalMode(native)
	if refused != nil {
		return writeFailure(internal, refused, native.now, native.rt.loc, tr, wantJSON, stdout, stderr)
	}
	opts, notifWarning := welcomeOptions(native, parsed.short)
	result, err := native.db.Welcome(context.Background(), opts)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	safety, err := readAutoSendSafetyState(context.Background(), native.db, native.conf, native.now)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	complement, warnings := welcomeWarnings(native, result.OnboardingWarn, notifWarning)
	data := withHealthBlock(welcomeData(result, native, mode, complement, parsed.short, safety), native, &warnings)
	data = withMarkingBlock(data, native, &warnings)
	data = withTrustPosture(data, native, safety, &warnings)
	data = rulesFirst(withOtherRules(data, native, result.Rules, &warnings))
	data = withCollectionGaps(data, core.GapsOfReadParts(native.conf, result.Gaps), native.rt.loc, nowISO(native))
	if warn := recordWelcomedVersion(native, result.SeenVersion, parsed.globals.actor, parsed.short); warn != "" {
		warnings = append(warnings, warn)
	}
	if said := tr.AdviseCommands(listedCommands(data)); said != "" {
		warnings = append(warnings, said)
	}
	return writeSuccess(internal, core.Translate(data, tr), withGateWarnings(native, warnings), native.now,
		native.rt.loc, tr, native.rt.lang, wantJSON, stdout, stderr)
}

func listedCommands(data core.Value) []string {
	var out []string
	var walk func(key string, v core.Value)
	walk = func(key string, v core.Value) {
		switch v.Kind {
		case core.ValueString:
			if slices.Contains([]string{"commandes", "confirmer", "retirer", "fix"}, key) && v.Text != "" { //nolint:misspell // internal keys
				out = append(out, v.Text)
			}
		case core.ValueList:
			for _, item := range v.List {
				walk(key, item)
			}
		case core.ValueObject:
			for _, field := range v.Object.Fields() {
				walk(field.Key, field.Value)
			}
		case core.ValueNull, core.ValueBool, core.ValueInt, core.ValueFloat:
		}
	}
	walk("", data)
	return out
}

func welcomeApprovalMode(native nativeRead) (string, *core.AppError) {
	tr := native.rt.tr
	mode := strings.ToLower(strings.TrimSpace(native.conf.Opt("approval", "verify")))
	if mode == "" {
		mode = "none"
	}
	switch mode {
	case "none", "notes", "bridge":
	default:
		return "", &core.AppError{Code: "config_invalide",
			Reason: tr.T("erreur.approval.verify_inconnu",
				core.StringParam("valeur", mode), core.StringParam("valeurs", "none | notes | bridge"))}
	}
	return mode, nil
}

func welcomeOptions(native nativeRead, short bool) (store.WelcomeOptions, string) {
	tr := native.rt.tr
	opts := store.WelcomeOptions{
		NowISO: core.ToUTCISO(native.now), Location: native.rt.loc, Translator: tr,
		Short: short, DefaultMark: native.rt.conf.Opt("general", core.KeyDefaultMark),
	}
	opts.LearningWindowDays = confIntValue(native.conf, core.SectionLearning, core.KeyWindowDays, core.LearningWindowDays)
	opts.LearningCap = confIntValue(native.conf, core.SectionLearning, core.KeyCap, core.LearningDefaultCap)
	opts.LearningIntervalDays = confIntValue(native.conf, core.SectionLearning, core.KeyIntervalDays, core.LearningMaintenanceIntervalDays)
	opts.EmbeddingModel = strings.TrimSpace(native.conf.Opt(core.SectionSearch, core.KeyModel))
	if opts.EmbeddingModel == "" {
		opts.EmbeddingModel = "multilingual-e5-small"
	}
	notifMode, notifErr := core.ConfiguredNotificationMode(native.conf, tr)
	opts.NoWakeChannel = notifErr == nil && notifMode == core.NotificationModeNone
	notifWarning := ""
	if notifErr != nil {
		notifWarning = notifErr.Error()
	}
	return opts, notifWarning
}

func welcomeWarnings(native nativeRead, onboardingWarn, notifWarning string) ([]string, []string) {
	warnings := append([]string{}, native.rt.confWarnings...)
	complement, complementWarning := welcomeComplement(native, native.rt.tr)
	for _, warning := range []string{complementWarning, onboardingWarn, notifWarning} {
		if warning != "" {
			warnings = append(warnings, warning)
		}
	}
	return complement, warnings
}

func welcomeData(result store.WelcomeResult, native nativeRead, approvalMode string, complement []string,
	short bool, safety autoSendSafetyState) core.Value {
	tr := native.rt.tr
	obj := core.NewOrderedObject()
	obj.Set("titulaire", core.StringValue(result.Owner)) //nolint:misspell // internal key, translated at the boundary
	if !short {
		obj.Set("shorter_forms", core.StringValue(tr.T("accueil.shorter_forms")))
	}
	if fresh, present := welcomeNews(result, native, short); present {
		obj.Set("nouveautes", fresh) //nolint:misspell // internal key, translated at the boundary
	}
	if review, present := welcomeReviewBlock(result, native, short); present {
		obj.Set("a_revoir", review) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Onboarding != nil {
		obj.Set("mise_en_service", onboardingValue(*result.Onboarding, native)) //nolint:misspell // internal key, translated at the boundary
	}
	role := welcomeRoleLines(result.Owner, tr)
	for i := range role {
		role[i] = tr.AdviseText(role[i])
	}
	role = append(role, complement...)
	if short {
		role = append(append([]string{}, role[:minInt(4, len(role))]...), role[minInt(11, len(role)):]...)
	}
	obj.Set("role", strListValue(role))
	obj.Set("phase", nullableTextValue(result.Phase))
	autoKey := core.AutoSwitchKey(result.AutoSuspended, result.AutoMandateInForce)
	obj.Set("interrupteur_auto", core.StringValue(tr.T(autoKey))) //nolint:misspell // internal key, translated at the boundary
	for _, field := range callerKeyFields(safety.key, native.rt.loc) {
		obj.Set(field.Key, field.Value)
	}
	if safety.caps.Active() {
		obj.Set("auto_send_caps", core.AutoSendCapsValue(safety.caps, safety.capStatus, native.rt.loc))
	}
	if safety.blockAttachments {
		obj.Set(core.SettingAutoBlockAttachments, core.BoolValue(true))
	}
	if safety.accessMode == core.AccessModeProtected {
		obj.Set(core.SettingAccessMode, core.StringValue(core.AccessModeProtected))
	}
	obj.Set("verification_accord", core.StringValue(tr.T("accueil.accord."+approvalMode))) //nolint:misspell // internal key, translated at the boundary
	obj.Set("mandats_actifs", welcomeMandatesValue(result.Mandates))                       //nolint:misspell // internal key, translated at the boundary
	appendWelcomeWakeups(&obj, result, tr)
	obj.Set("a_traiter", welcomeToHandleValue(result.ToHandle, tr)) //nolint:misspell // internal key, translated at the boundary
	if result.Duplicates > 0 {
		obj.Set("fiches_a_rapprocher", core.StringValue( //nolint:misspell // internal key, translated at the boundary
			fmt.Sprintf("%d (`%s person duplicates`)", result.Duplicates, tr.Prog)))
	}
	if result.GroupsLine != "" {
		obj.Set("groupes_a_decider", core.StringValue(result.GroupsLine)) //nolint:misspell // internal key, translated at the boundary
	}
	withFollowDefaults(&obj, result, native)
	if len(result.Paces) > 0 {
		paces := make([]core.Value, len(result.Paces))
		for i, pace := range result.Paces {
			paces[i] = paceValue(pace)
		}
		obj.Set("rythmes_reveil", core.ListValue(paces)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("styles_a_valider", core.IntValue(int64(result.StylesToValidate))) //nolint:misspell // internal key, translated at the boundary
	obj.Set("envois_incertains", welcomeUncertainValue(result.Uncertain))      //nolint:misspell // internal key, translated at the boundary
	obj.Set("recherche", core.StringValue(searchLineOf(native, tr)))
	obj.Set("apprentissage", welcomeLearningValue(result.Learning, short, tr))
	preflight := make([]core.Value, 0, 8)
	for i := 1; i <= 8; i++ {
		preflight = append(preflight, core.StringValue(tr.AdviseText(tr.T(fmt.Sprintf("accueil.preflight.%d", i)))))
	}
	obj.Set("preflight", core.ListValue(preflight))
	obj.Set("rappel_engagement", core.StringValue(tr.T("msg.preflight.commitment_reminder"))) //nolint:misspell // internal key, translated at the boundary
	appendWelcomeDetails(&obj, result, short, tr)
	return core.ObjectValue(obj)
}

func withMarkingBlock(data core.Value, native nativeRead, warnings *[]string) core.Value {
	status, err := native.db.MarkingStatus(context.Background())
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return data
	}
	if data.Kind == core.ValueObject {
		data.Object.Set("marking", core.MarkingStatusValue(status))
	}
	return data
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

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
			// The internal names, not the store's English axes, so the boundary translates keys and conversation types alike.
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

func keyPersonValue(person store.WelcomeKeyPerson) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "nom", Value: nullableTextValue(person.Name)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "slug", Value: nullableTextValue(person.Slug)},
		core.Field{Key: "fonction", Value: nullableTextValue(person.Function)},                    //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "organisation", Value: nullableTextValue(person.Organization)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "confiance", Value: shownTrustValue(person.Trust)},                        //nolint:misspell // internal key, translated at the boundary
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

func welcomeLearningValue(block core.LearningProactiveBlock, short bool, tr *core.Translator) core.Value {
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
			signals[i] = learningSignalValue(signal, tr)
		}
		obj.Set("signaux", core.ListValue(signals)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("consigne", nullableTextValue(block.Instruction)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("voir", core.StringValue(block.See))              //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

func learningSignalValue(signal core.LearningSignal, tr *core.Translator) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "cle", Value: core.StringValue(publicSignalKey(signal.Key))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "famille", Value: core.StringValue(signal.Family)},           //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "score", Value: core.IntValue(int64(signal.Score))},
		core.Field{Key: "titre", Value: core.StringValue(signal.Title)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "raison", Value: core.StringValue(signal.Reason)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "action", Value: core.StringValue(tr.AdviseText(signal.Action))},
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

// The manual the role points to is the binary's (`visum help <topic>`): an offline installation may lack
// any document or link.
func welcomeRoleLines(owner string, tr *core.Translator) []string {
	lines := make([]string, 0, 11)
	for i := 1; i <= 11; i++ {
		lines = append(lines, tr.T(fmt.Sprintf("accueil.role.%d", i), core.StringParam("nom", owner)))
	}
	lines[1] += " " + tr.T(externalTextKey)
	return lines
}

func welcomeInstallRoot() (string, bool) {
	_, root, ok := discoveredInstallDirs()
	return root, ok
}

func welcomeComplement(native nativeRead, tr *core.Translator) ([]string, string) {
	path := strings.TrimSpace(native.conf.Opt("welcome", "extra_file"))
	if path == "" {
		return nil, ""
	}
	path = expandUser(path)
	var data []byte
	detail := ""
	if filepath.IsAbs(path) {
		var err error
		data, err = os.ReadFile(path)
		if err != nil {
			detail = err.Error()
		}
	} else {
		detail = "path must be absolute"
	}
	if detail != "" {
		return nil, tr.T("msg.services_accueil.extra_file_unreadable",
			core.StringParam("chemin", path), core.StringParam("detail", detail)) //nolint:misspell // message parameter names, shared with Python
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

// No network call and no model load.
func searchLineOf(native nativeRead, tr *core.Translator) string {
	settings := searchONNXSettings(native.conf)
	if len(onnx.MissingFiles(settings)) > 0 {
		return tr.AdviseText(tr.T("msg.services_recherche.status_not_installed"))
	}
	state, err := native.db.SearchProgress(context.Background(), settings.Model, native.rt.loc)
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

func welcomeCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{{flag: "--short", dest: "short", kind: optFlag, help: "arg.court"}}}
}

// null when the key is not shown the level that is set.
func shownTrustValue(level string) core.Value {
	if level == "" {
		return core.NullValue()
	}
	return core.StringValue(level)
}
