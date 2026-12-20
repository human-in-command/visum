// The native read-only style and learning commands: `style list`, `style show`, `style to-validate`,
// `style resolve` and `learning signals` (issues #401, #446); `style import` and `style seed` live
// in write_style.go, `style validate` and `style refuse` in write_style_decide.go.
package main

import (
	"context"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// learningEmbeddingModel is the configured embedding model of a read, with the built-in default
// (`learningOptionsOf`, as the welcome and to-handle reads receive it).
func learningEmbeddingModel(native nativeRead) string {
	model := strings.TrimSpace(native.conf.Opt("recherche", "modele")) //nolint:misspell // section, key and value names, shared with Python
	if model == "" {
		return "multilingual-e5-small"
	}
	return model
}

// runStyle answers the `style` group.
func runStyle(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, styleGroupDecl())
}

func styleGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"import":      {internal: "style importer", decl: styleImportDecl(), native: styleImportVerb},                                                                     //nolint:misspell // internal command name, translated at the boundary
		"list":        {internal: "style lister", decl: commandDecl{options: styleListOptions()}, native: styleListVerb},                                                  //nolint:misspell // internal command name, translated at the boundary
		"refuse":      {internal: "style refuser", decl: styleRefuseDecl(), native: styleRefuseVerb},                                                                      //nolint:misspell // internal command name, translated at the boundary
		"resolve":     {internal: "style resoudre", decl: styleResolveDecl(), native: styleResolveVerb},                                                                   //nolint:misspell // internal command name, translated at the boundary
		"seed":        {internal: "style amorcer", decl: styleSeedDecl(), native: styleSeedVerb},                                                                          //nolint:misspell // internal command name, translated at the boundary
		"show":        {internal: "style voir", decl: commandDecl{positionals: []posDecl{{name: "id", required: true}}}, native: styleShowVerb},                           //nolint:misspell // internal command name, translated at the boundary
		"to-validate": {internal: "style a-valider", decl: commandDecl{options: []optDecl{{flag: "--limit", dest: "limite", kind: optInt}}}, native: styleToValidateVerb}, //nolint:misspell // internal command name, translated at the boundary
		"validate":    {internal: "style valider", decl: styleValidateDecl(), native: styleValidateVerb},                                                                  //nolint:misspell // internal command name, translated at the boundary
	}
	return groupDecl{object: "style", verbs: verbs, order: sortedVerbs(verbs)}
}

// styleListOptions is the option declaration of `style list`.
func styleListOptions() []optDecl {
	return []optDecl{
		{flag: "--person", dest: "personne", kind: optText}, //nolint:misspell // internal dest name
		{flag: "--status", dest: "statut", kind: optChoice, choices: []string{core.StyleStatusProposed, core.StyleStatusValidated, core.StyleStatusRefused}}, //nolint:misspell // internal dest name
		{flag: "--topic", dest: "sujet", kind: optText}, //nolint:misspell // internal dest name
		{flag: "--all", dest: "toutes", kind: optFlag},  //nolint:misspell // internal dest name
		{flag: "--limit", dest: "limite", kind: optInt}, //nolint:misspell // internal dest name
	}
}

// styleListVerb answers `style list` natively.
func styleListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, _, err := native.db.StyleList(context.Background(), store.StyleListOptions{
		All:        v.flag("toutes"),     //nolint:misspell // internal dest name
		PersonRef:  v.text("personne"),   //nolint:misspell // internal dest name
		Status:     v.choice("statut"),   //nolint:misspell // internal dest name
		TopicRef:   v.text("sujet"),      //nolint:misspell // internal dest name
		Limit:      v.limitPtr("limite"), //nolint:misspell // internal dest name
		Warn:       sink.add,
		Translator: native.rt.tr,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrPersonNotFound):
			refusal := personNotFoundRefusal(native, v.text("personne")) //nolint:misspell // internal dest name
			return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
		case errors.Is(err, store.ErrAmbiguousPerson):
			refusal := ambiguousPersonRefusal(native, v.text("personne")) //nolint:misspell // internal dest name
			return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
		case errors.Is(err, store.ErrTopicNotFound):
			reason := native.rt.tr.T("msg.services_memoire.topic_not_found",
				core.StringParam("ref", v.text("sujet"))) //nolint:misspell // internal dest name
			return failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		default:
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	values := make([]core.Value, len(result.Lines))
	for i, line := range result.Lines {
		values[i] = styleLineValue(line)
	}
	data := objectOf(
		fld("nombre", core.IntValue(int64(result.Count))), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
		fld("lignes", core.ListValue(values)),            //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// styleShowVerb answers `style show` natively.
func styleShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	raw := v.pos(0)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected",
			core.StringParam("nom", "style"), core.StringParam("valeur", raw)) //nolint:misspell // internal param name
		return failCode(native, internal, "usage", reason, wantJSON, stdout, stderr)
	}
	result, err := native.db.StyleShow(context.Background(), id, native.rt.tr)
	if err != nil {
		if errors.Is(err, store.ErrStyleNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found",
				core.StringParam("nom", "style"), core.IntParam("id", id))
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	obj := styleLineValue(result.StyleLineView).Object
	obj.Set("valide_du", core.StringValue(result.ValidFrom)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("valide_au", nullableTextValue(result.ValidTo))  //nolint:misspell // internal key, translated at the boundary
	chain := make([]core.Value, len(result.ReplacesChain))
	for i, line := range result.ReplacesChain {
		chain[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("statut", core.StringValue(line.Status)),     //nolint:misspell // internal key, translated at the boundary
			fld("en_cours", core.BoolValue(line.InProgress)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("remplace_chaine", core.ListValue(chain)) //nolint:misspell // internal key, translated at the boundary
	if result.Approval != nil {
		obj.Set("parole", styleApprovalValue(result.Approval)) //nolint:misspell // internal key, translated at the boundary
	} else if result.ApprovalID != nil {
		obj.Set("parole", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	}
	history := make([]core.Value, len(result.History))
	for i, line := range result.History {
		history[i] = objectOf(
			fld("champ", core.StringValue(line.Field)),   //nolint:misspell // internal key, translated at the boundary
			fld("avant", nullableTextValue(line.Before)), //nolint:misspell // internal key, translated at the boundary
			fld("apres", nullableTextValue(line.After)),  //nolint:misspell // internal key, translated at the boundary
			fld("par", core.StringValue(line.By)),        //nolint:misspell // internal key, translated at the boundary
			fld("le", nullableTextValue(line.At)),        //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("historique", core.ListValue(history)) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}

// styleToValidateVerb answers `style to-validate` natively.
func styleToValidateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.StyleToValidate(context.Background(), v.limitPtr("limite"), native.rt.tr) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.ToValidate))
	for i, entry := range result.ToValidate {
		ids := make([]core.Value, len(entry.IDs))
		for j, id := range entry.IDs {
			ids[j] = core.IntValue(id)
		}
		values[i] = objectOf(
			fld("personne", nullableTextValue(entry.Person)), //nolint:misspell // internal key, translated at the boundary
			fld("sujet", nullableTextValue(entry.Topic)),     //nolint:misspell // internal key, translated at the boundary
			fld("ids", core.ListValue(ids)),
			fld("texte", core.StringValue(entry.Text)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("nombre", core.IntValue(int64(result.Count))), //nolint:misspell // internal key, translated at the boundary
		fld("a_valider", core.ListValue(values)),          //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// styleResolveDecl is the native `style resolve --person REF [--channel REF] [--channel-type TYPE] [--topic SLUG]`.
func styleResolveDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--person", dest: "personne", kind: optText, required: true},                            //nolint:misspell // internal dest name
			{flag: "--channel", dest: "canal", kind: optText},                                              //nolint:misspell // internal dest name
			{flag: "--channel-type", dest: "canal_type", kind: optChoice, choices: core.StyleChannelTypes}, //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText},                                                //nolint:misspell // internal dest name
		},
	}
}

// styleResolveVerb answers `style resolve` natively (`style_resoudre`, strictly read-only).
func styleResolveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, note, err := native.db.StyleResolve(context.Background(), store.StyleResolveOptions{
		PersonRef:   v.text("personne"),     //nolint:misspell // internal dest name
		ChannelRef:  v.text("canal"),        //nolint:misspell // internal dest name
		ChannelType: v.choice("canal_type"), //nolint:misspell // internal dest name
		TopicRef:    v.text("sujet"),        //nolint:misspell // internal dest name
		Translator:  native.rt.tr,
	})
	if err != nil {
		return styleResolveFailure(native, internal, v, err, wantJSON, stdout, stderr)
	}
	var warnings []string
	if note != "" && result.Context.Person != nil {
		if shown, err := native.db.PersonShow(context.Background(), *result.Context.Person, native.rt.loc); err == nil {
			profile := shown.Profile
			warnings = append(warnings, personResolvedWarning(native, strings.TrimSpace(v.text("personne")), //nolint:misspell // internal dest name
				profile.ID, profile.Name, profile.Slug))
		}
	}
	return succeed(native, internal, styleResolveValue(result), warnings, wantJSON, stdout, stderr)
}

// styleResolveFailure maps a style-resolution refusal of the store to its catalogue refusal.
func styleResolveFailure(native nativeRead, internal string, v *leafValues, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	switch {
	case errors.Is(err, store.ErrPersonNotFound):
		refusal := personNotFoundRefusal(native, v.text("personne")) //nolint:misspell // internal dest name
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrAmbiguousPerson):
		refusal := ambiguousPersonRefusal(native, v.text("personne")) //nolint:misspell // internal dest name
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrStyleChannelNotFound):
		reason := strings.TrimPrefix(err.Error(), store.ErrStyleChannelNotFound.Error()+": ")
		return failCode(native, internal, "canal_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	case errors.Is(err, store.ErrStyleChannelAmbiguous):
		reason := strings.TrimPrefix(err.Error(), store.ErrStyleChannelAmbiguous.Error()+": ")
		return failCode(native, internal, "reference_ambigue", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	case errors.Is(err, store.ErrStyleChannelTypeMismatch):
		reason := strings.TrimPrefix(err.Error(), store.ErrStyleChannelTypeMismatch.Error()+": ")
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrTopicNotFound):
		reason := native.rt.tr.T("msg.services_memoire.topic_not_found",
			core.StringParam("ref", strings.TrimSpace(v.text("sujet")))) //nolint:misspell // internal dest name
		return failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
	default:
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
}

// styleResolveValue encodes `StyleResolveResult` using Python's internal keys and order.
func styleResolveValue(result store.StyleResolveResult) core.Value {
	used := make([]core.Value, len(result.UsedLines))
	for i, id := range result.UsedLines {
		used[i] = core.IntValue(id)
	}
	fields := []core.Field{
		fld("style", styleValuesValue(result.Style)),
		fld("lignes_utilisees", core.ListValue(used)),             //nolint:misspell // internal key, translated at the boundary
		fld("explication", stringListValue(result.Explanation)),   //nolint:misspell // internal key, translated at the boundary
		fld("validation", core.StringValue(result.Validation)),    //nolint:misspell // internal key, translated at the boundary
		fld("champs_source", styleFieldSourcesValue(result)),      //nolint:misspell // internal key, translated at the boundary
		fld("portee", core.StringValue(result.Reach)),             //nolint:misspell // internal key, translated at the boundary
		fld("contexte", styleResolveContextValue(result.Context)), //nolint:misspell // internal key, translated at the boundary
	}
	if result.Warning != nil {
		fields = append(fields, fld("avertissement", core.StringValue(*result.Warning))) //nolint:misspell // internal key, translated at the boundary
	}
	return objectOf(fields...)
}

func styleValuesValue(values core.StyleValues) core.Value {
	return objectOf(
		fld("tutoiement", core.StringValue(values.AddressForm)), //nolint:misspell // internal key, translated at the boundary
		fld("registre", core.StringValue(values.Register)),      //nolint:misspell // internal key, translated at the boundary
		fld("longueur", core.StringValue(values.Length)),        //nolint:misspell // internal key, translated at the boundary
		fld("emojis", core.StringValue(values.Emojis)),
		fld("ouverture", nullableTextValue(values.Opening)), //nolint:misspell // internal key, translated at the boundary
		fld("cloture", nullableTextValue(values.Closing)),   //nolint:misspell // internal key, translated at the boundary
		fld("langue", nullableTextValue(values.Language)),   //nolint:misspell // internal key, translated at the boundary
		fld("notes", nullableTextValue(values.Notes)),
		fld("exemples", stringListValue(values.Examples)), //nolint:misspell // internal key, translated at the boundary
		fld("confiance", core.StringValue(values.Trust)),  //nolint:misspell // internal key, translated at the boundary
	)
}

func styleFieldSourcesValue(result store.StyleResolveResult) core.Value {
	order := result.SourceFieldOrder
	if len(order) == 0 {
		order = core.StyleFields
	}
	obj := core.NewOrderedObject()
	for _, field := range order {
		if id := styleSourceFieldID(result.SourceFields, field); id != nil {
			obj.Set(field, core.IntValue(*id))
		}
	}
	return core.ObjectValue(obj)
}

func styleSourceFieldID(sources core.StyleFieldSources, field string) *int64 {
	switch field {
	case "tutoiement": //nolint:misspell // stored field name, shared with Python
		return sources.AddressForm
	case "registre": //nolint:misspell // stored field name, shared with Python
		return sources.Register
	case "longueur": //nolint:misspell // stored field name, shared with Python
		return sources.Length
	case "emojis":
		return sources.Emojis
	case "ouverture": //nolint:misspell // stored field name, shared with Python
		return sources.Opening
	case "cloture": //nolint:misspell // stored field name, shared with Python
		return sources.Closing
	case "langue": //nolint:misspell // stored field name, shared with Python
		return sources.Language
	case "notes":
		return sources.Notes
	case "exemples": //nolint:misspell // stored field name, shared with Python
		return sources.Examples
	default:
		return nil
	}
}

func styleResolveContextValue(ctx store.StyleResolveContext) core.Value {
	return objectOf(
		fld("personne", nullableTextValue(ctx.Person)),        //nolint:misspell // internal key, translated at the boundary
		fld("canal", nullableTextValue(ctx.Channel)),          //nolint:misspell // internal key, translated at the boundary
		fld("canal_type", nullableTextValue(ctx.ChannelType)), //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(ctx.Topic)),            //nolint:misspell // internal key, translated at the boundary
	)
}

// styleLineValue is one style line as shown (`resume`).
func styleLineValue(line store.StyleLineView) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("statut", core.StringValue(line.Status)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(line.Source)),
		fld("confiance", core.StringValue(line.Trust)),        //nolint:misspell // internal key, translated at the boundary
		fld("personne", nullableTextValue(line.Person)),       //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(line.Topic)),           //nolint:misspell // internal key, translated at the boundary
		fld("canal", nullableTextValue(line.Channel)),         //nolint:misspell // internal key, translated at the boundary
		fld("tutoiement", core.StringValue(line.AddressForm)), //nolint:misspell // internal key, translated at the boundary
		fld("registre", core.StringValue(line.Register)),      //nolint:misspell // internal key, translated at the boundary
		fld("longueur", core.StringValue(line.Length)),        //nolint:misspell // internal key, translated at the boundary
		fld("emojis", core.StringValue(line.Emojis)),
		fld("ouverture", nullableTextValue(line.Opening)), //nolint:misspell // internal key, translated at the boundary
		fld("cloture", nullableTextValue(line.Closing)),   //nolint:misspell // internal key, translated at the boundary
		fld("langue", nullableTextValue(line.Language)),   //nolint:misspell // internal key, translated at the boundary
		fld("notes", nullableTextValue(line.Notes)),
		fld("exemples", stringListValue(line.Examples)),    //nolint:misspell // internal key, translated at the boundary
		fld("en_cours", core.BoolValue(line.InProgress)),   //nolint:misspell // internal key, translated at the boundary
		fld("parole_id", int64PtrValue(line.ApprovalID)),   //nolint:misspell // internal key, translated at the boundary
		fld("remplace_id", int64PtrValue(line.ReplacesID)), //nolint:misspell // internal key, translated at the boundary
	)
}

// styleApprovalValue is the owner's word behind a style line, as stored.
func styleApprovalValue(line *store.StyleApprovalLine) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("canal_fil", int64PtrValue(line.ChannelThread)),      //nolint:misspell // internal key, translated at the boundary
		fld("canal_msg", int64PtrValue(line.ChannelMessage)),     //nolint:misspell // internal key, translated at the boundary
		fld("auteur", nullableTextValue(line.Author)),            //nolint:misspell // internal key, translated at the boundary
		fld("dite_le", nullableTextValue(line.StatedAt)),         //nolint:misspell // internal key, translated at the boundary
		fld("statut_verif", nullableTextValue(line.CheckStatus)), //nolint:misspell // internal key, translated at the boundary
		fld("source", nullableTextValue(line.Source)),
		fld("citation", nullableTextValue(line.Citation)),
	)
}

// runLearning answers the `learning` group.
func runLearning(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, learningGroupDecl())
}

func learningGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"ignore":    {internal: "apprentissage ignorer", decl: learningIgnoreDecl(), native: learningIgnoreVerb},          //nolint:misspell // internal command name, translated at the boundary
		"mark-done": {internal: "apprentissage marquer-fait", decl: learningMarkDoneDecl(), native: learningMarkDoneVerb}, //nolint:misspell // internal command name, translated at the boundary
		"postpone":  {internal: "apprentissage reporter", decl: learningPostponeDecl(), native: learningPostponeVerb},     //nolint:misspell // internal command name, translated at the boundary
		"reset":     {internal: "apprentissage reinitialiser", decl: learningResetDecl(), native: learningResetVerb},      //nolint:misspell // internal command name, translated at the boundary
		"signals": {
			internal: "apprentissage signaux", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--limit", dest: "limite", kind: optInt},                                     //nolint:misspell // internal dest name
				{flag: "--window", dest: "fenetre", kind: optInt},                                   //nolint:misspell // internal dest name
				{flag: "--family", dest: "famille", kind: optChoice, choices: learningFamilyValues}, //nolint:misspell // internal dest name
				{flag: "--all", dest: "tous", kind: optFlag},                                        //nolint:misspell // internal dest name
			}},
			native: learningSignalsVerb,
		},
	}
	return groupDecl{object: "learning", verbs: verbs, order: sortedVerbs(verbs)}
}

// learningFamilyValues are the internal learning signal families (`FAMILLES`).
var learningFamilyValues = []string{"confiance", "fiche", "style", "sujet", "dossier", "mandat", "rule"} //nolint:misspell // stored family values, shared with Python

// learningSignalsVerb answers `learning signals` natively.
func learningSignalsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	opts := store.LearningSignalOptions{
		NowISO:            nowISO(native),
		WindowDays:        v.limitPtr("fenetre"),                                             //nolint:misspell // internal dest name
		Limit:             v.limitPtr("limite"),                                              //nolint:misspell // internal dest name
		Family:            v.choice("famille"),                                               //nolint:misspell // internal dest name
		IncludeMasked:     v.flag("tous"),                                                    //nolint:misspell // internal dest name
		DefaultWindowDays: confIntValue(native.conf, "apprentissage", "fenetre_jours", 0),    //nolint:misspell // section and key names, shared with Python
		DefaultCap:        confIntValue(native.conf, "apprentissage", "plafond", 0),          //nolint:misspell // section and key names, shared with Python
		IntervalDays:      confIntValue(native.conf, "apprentissage", "intervalle_jours", 0), //nolint:misspell // section and key names, shared with Python
		EmbeddingModel:    learningEmbeddingModel(native),
		Location:          native.rt.loc,
		Translator:        native.rt.tr,
	}
	result, err := native.db.LearningSignals(context.Background(), opts)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	families := make([]string, 0, len(result.ByFamily))
	for family := range result.ByFamily {
		families = append(families, family)
	}
	sort.Strings(families)
	byFamily := core.NewOrderedObject()
	for _, family := range families {
		byFamily.Set(family, core.IntValue(int64(result.ByFamily[family])))
	}
	signals := make([]core.Value, len(result.Signals))
	for i, signal := range result.Signals {
		signals[i] = learningSignalValue(signal)
	}
	data := objectOf(
		fld("echu", core.BoolValue(result.Due)),                                        //nolint:misspell // internal key, translated at the boundary
		fld("dernier_entretien_paris", nullableTextValue(result.LastMaintenanceLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("intervalle_jours", core.IntValue(int64(result.IntervalDays))),             //nolint:misspell // internal key, translated at the boundary
		fld("fenetre_jours", core.IntValue(int64(result.WindowDays))),                  //nolint:misspell // internal key, translated at the boundary
		fld("plafond", core.IntValue(int64(result.Cap))),                               //nolint:misspell // internal key, translated at the boundary
		fld("total_actifs", core.IntValue(int64(result.ActiveTotal))),                  //nolint:misspell // internal key, translated at the boundary
		fld("total_masques", core.IntValue(int64(result.MaskedTotal))),                 //nolint:misspell // internal key, translated at the boundary
		fld("par_famille", core.ObjectValue(byFamily)),                                 //nolint:misspell // internal key, translated at the boundary
		fld("signaux", core.ListValue(signals)),                                        //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
