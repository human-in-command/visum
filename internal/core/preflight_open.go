// The opening of a pre-flight (ported from `cmd_ouvrir`, `_evaluer_qualification`, `_style`, `implication_mode`,
// `action_par_defaut`, `rendu_chat`, `rendu_groupe`, activity alerts and `phrase_reactions` of
// `assistant/services_preflight.py`, `assistant/services_chat.py` and the activity core module): which calls Go
// answers natively before any write, channel-type checks, hot-qualification gating, and the ordered JSON blocks stored
// in the pre-flight context and returned to the caller. Pure: values in, decisions and ordered values out.

package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// OpenFacts is what is known of a `preflight open` call before anything is written or queried at a remote connector.
// Action is the effective action (explicit or deduced from the channel). SourceNative says the connector needed for
// remote member reading, inline image capability checks, or on-demand calendar rereads is in Go's registry.
type OpenFacts struct {
	Action               string
	MailOperation        string
	HasInline            bool
	NeedsGroupMembers    bool
	NewChat              bool
	AgendaNeedsReread    bool
	SourceNative         bool
	MailSourceNative     bool
	ChatAccountsReadable bool
	Texts                []string
}

// OpensNatively reports whether `preflight open` is answered natively by Go (`true`) or handed to Python before any
// write (`false`). Every action (message, reaction, mail, calendar) opens natively; only calls that must query a
// connector absent from Go's registry (such as reading group members on an unguarded Microsoft 365 group chat, mail
// operations on an m365/gmail account, or on-demand calendar rereads on an m365/gmail account) hand over to Python.
func OpensNatively(f OpenFacts) bool {
	for _, text := range f.Texts {
		if !storable(text) {
			return false
		}
	}
	if f.Action == PreflightActionAgenda && f.AgendaNeedsReread && !f.SourceNative {
		return false
	}
	if f.MailOperation != "" && f.Action == PreflightActionMail && !f.MailSourceNative {
		return false
	}
	if f.HasInline && !f.SourceNative {
		return false
	}
	if f.NeedsGroupMembers && !f.SourceNative {
		return false
	}
	if f.NewChat && !f.ChatAccountsReadable {
		return false
	}
	return true
}

// DefaultPreflightAction is the default action deduced from a channel type (`action_par_defaut`).
func DefaultPreflightAction(channelType string) string {
	switch channelType {
	case ChannelMail:
		return PreflightActionMail
	case ChannelAgenda:
		return PreflightActionAgenda
	default:
		return PreflightActionMessage
	}
}

// AllowedChannelTypesForAction returns the channel types accepted by an action (`TYPE_CANAL_DE`).
func AllowedChannelTypesForAction(action string) []string {
	switch action {
	case PreflightActionMessage, PreflightActionReaction:
		return []string{ChannelTypeChat1a1, ChannelTypeGroupChat, ChannelNotes}
	case PreflightActionMail:
		return []string{ChannelMail}
	case PreflightActionAgenda:
		return []string{ChannelAgenda}
	default:
		return nil
	}
}

// IsChannelTypeAllowedForAction reports whether `channelType` is valid for `action`.
func IsChannelTypeAllowedForAction(action, channelType string) bool {
	return slices.Contains(AllowedChannelTypesForAction(action), channelType)
}

// HotQualificationEnabled reports whether just-in-time qualification blocks opening a pre-flight for this space
// (`_qualification_a_chaud_active`).
func HotQualificationEnabled(conf *INIFile, spaceSlug string) bool {
	if conf == nil {
		return false
	}
	if spaceSlug != "" {
		section := "espace." + spaceSlug //nolint:misspell // INI section prefix shared with Python
		if val, ok := conf.Value(section, "qualification_a_chaud"); ok {
			return BoolINI(val, false)
		}
	}
	return BoolINI(conf.Opt("preflight", "qualification_a_chaud"), false)
}

// PreflightModeImplication is the one-line meaning of a send mode (`implication_mode`).
func PreflightModeImplication(mode SendMode, tr *Translator) string {
	if mode.OnOwnerAgreement != "" {
		return mode.OnOwnerAgreement
	}
	switch mode.Send {
	case SendAuto:
		return tr.T("msg.services_preflight.mode_auto")
	case SendNever:
		return tr.T("msg.services_preflight.mode_never")
	default:
		return tr.T("msg.services_preflight.mode_proposal")
	}
}

// PreflightModeValue encodes the raw SendMode with Python's stored keys for the `preflight.mode` column.
func PreflightModeValue(mode SendMode) Value {
	fields := []Field{
		{Key: "envoi", Value: StringValue(mode.Send)},                             //nolint:misspell // stored key shared with Python
		{Key: "marque", Value: StringValue(mode.Mark)},                            //nolint:misspell // stored key shared with Python
		{Key: "texte_marque", Value: optString(mode.MarkedText)},                  //nolint:misspell // stored key shared with Python
		{Key: "regle_mode_id", Value: optInt64(mode.RuleID)},                      //nolint:misspell // stored key shared with Python
		{Key: "mandat_id", Value: optInt64(mode.MandateID)},                       //nolint:misspell // stored key shared with Python
		{Key: "sujet_id", Value: optInt64(mode.TopicID)},                          //nolint:misspell // stored key shared with Python
		{Key: "sans_sujet", Value: BoolValue(mode.WithoutTopic)},                  //nolint:misspell // stored key shared with Python
		{Key: "explication", Value: stringSlice(mode.Explanation)},                //nolint:misspell // stored key shared with Python
		{Key: "engagement_regle_mode_id", Value: optInt64(mode.CommitmentRuleID)}, //nolint:misspell // stored key shared with Python
		{Key: "engagement_mandat_id", Value: optInt64(mode.CommitmentMandateID)},  //nolint:misspell // stored key shared with Python
	}
	if mode.OnOwnerAgreement != "" {
		fields = append(fields, Field{Key: "sur_accord", Value: StringValue(mode.OnOwnerAgreement)}) //nolint:misspell // stored key shared with Python
	}
	return ObjectValue(NewOrderedObject(fields...))
}

// PreflightOutputModeValue renders the `mode` block for the pre-flight output and stored context (`sortie_mode`).
func PreflightOutputModeValue(mode SendMode, mandate Value, tr *Translator) Value {
	markText := NullValue()
	markRule := tr.T("msg.services_preflight.tag_rule_ninja")
	if mode.Mark == MarkMarquee {
		text := DefaultMarkText
		if mode.MarkedText != nil && *mode.MarkedText != "" {
			text = *mode.MarkedText
		}
		markText = StringValue(text)
		markRule = tr.T("msg.services_preflight.tag_rule_marked", StringParam("marque", text)) //nolint:misspell // catalogue param shared with Python
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "envoi", Value: StringValue(mode.Send)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "implication", Value: StringValue(PreflightModeImplication(mode, tr))},
		Field{Key: "marque", Value: StringValue(mode.Mark)},             //nolint:misspell // internal key, translated at the boundary
		Field{Key: "texte_marque", Value: markText},                     //nolint:misspell // internal key, translated at the boundary
		Field{Key: "marque_regle", Value: StringValue(markRule)},        //nolint:misspell // internal key, translated at the boundary
		Field{Key: "mandat", Value: mandate},                            //nolint:misspell // internal key, translated at the boundary
		Field{Key: "regle_mode", Value: optInt64(mode.RuleID)},          //nolint:misspell // internal key, translated at the boundary
		Field{Key: "explication", Value: stringSlice(mode.Explanation)}, //nolint:misspell // internal key, translated at the boundary
	))
}

// PreflightStyleValue renders one recipient's resolved writing style block (`_style`).
func PreflightStyleValue(personName string, res StyleResolution, history string, tr *Translator) Value {
	reach := res.Reach
	if reach == "" {
		reach = StyleReachNone
	}
	usageKey := "msg.services_preflight.style_none"
	switch res.Validation {
	case StyleValidationValidated:
		usageKey = "msg.services_preflight.style_valid"
	case StyleValidationProposed:
		usageKey = "msg.services_preflight.style_hypothesis"
	}
	usage := tr.T(usageKey)
	if res.Validation != StyleValidationNone {
		switch reach {
		case StyleReachDefault:
			usage = tr.T("msg.services_preflight.style_default", StringParam("nom", personName)) + usage
		case StyleReachGroup:
			usage = tr.T("msg.services_preflight.style_group", StringParam("nom", personName)) + usage
		}
	}
	lines := make([]Value, len(res.UsedLines))
	for i, id := range res.UsedLines {
		lines[i] = IntValue(id)
	}
	s := res.Style
	fields := []Field{
		{Key: "personne", Value: StringValue(personName)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "validation", Value: StringValue(res.Validation)},
		{Key: "portee", Value: StringValue(reach)},             //nolint:misspell // internal key, translated at the boundary
		{Key: "lignes", Value: ListValue(lines)},               //nolint:misspell // internal key, translated at the boundary
		{Key: "tutoiement", Value: StringValue(s.AddressForm)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "registre", Value: StringValue(s.Register)},      //nolint:misspell // internal key, translated at the boundary
		{Key: "longueur", Value: StringValue(s.Length)},        //nolint:misspell // internal key, translated at the boundary
		{Key: "emojis", Value: StringValue(s.Emojis)},
		{Key: "ouverture", Value: optString(s.Opening)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "cloture", Value: optString(s.Closing)},   //nolint:misspell // internal key, translated at the boundary
		{Key: "langue", Value: optString(s.Language)},   //nolint:misspell // internal key, translated at the boundary
		{Key: "notes", Value: optString(s.Notes)},
		{Key: "exemples", Value: stringSlice(s.Examples)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "confiance", Value: StringValue(s.Trust)},   //nolint:misspell // internal key, translated at the boundary
		{Key: "usage", Value: StringValue(usage)},
	}
	if history != "" {
		fields = append(fields, Field{Key: "historique", Value: StringValue(history)}) //nolint:misspell // internal key, translated at the boundary
	}
	return ObjectValue(NewOrderedObject(fields...))
}

// PreflightAlertsValue encodes pre-flight alerts in Python's internal field order (`code`, `gravite`, `texte`).
func PreflightAlertsValue(alerts []PreflightAlert) Value {
	items := make([]Value, len(alerts))
	for i, a := range alerts {
		items[i] = ObjectValue(NewOrderedObject(
			Field{Key: "code", Value: StringValue(a.Code)},
			Field{Key: "gravite", Value: StringValue(a.Severity)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "texte", Value: StringValue(a.Text)},       //nolint:misspell // internal key, translated at the boundary
		))
	}
	return ListValue(items)
}

// PreflightAlertsOutputValue encodes pre-flight alerts for the output: the public code and the public severity. The
// stored context keeps the internal names (PreflightAlertsValue), so a pre-flight opened before an update still confirms.
func PreflightAlertsOutputValue(alerts []PreflightAlert) Value {
	items := make([]Value, len(alerts))
	for i, a := range alerts {
		items[i] = ObjectValue(NewOrderedObject(
			Field{Key: "code", Value: StringValue(PublicAlertCode(a.Code))},
			Field{Key: "gravite", Value: StringValue(PublicAlertSeverity(a.Severity))}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "texte", Value: StringValue(a.Text)},                            //nolint:misspell // internal key, translated at the boundary
		))
	}
	return ListValue(items)
}

// PreflightContextValue is the stored context of a pre-flight for the output: its alerts carry the public code and the
// public severity. The store keeps the internal names, so nothing stored is rewritten. A context that does not decode is
// answered as false: the caller keeps it as it is stored.
func PreflightContextValue(raw json.RawMessage) (Value, bool) {
	value, err := decodeValue(raw)
	if err != nil || value.Kind != ValueObject {
		return Value{}, false
	}
	alerts, present := value.Object.Get("alertes")
	if !present || alerts.Kind != ValueList {
		return value, true
	}
	items := make([]Value, len(alerts.List))
	for i, item := range alerts.List {
		items[i] = item
		if item.Kind != ValueObject {
			continue
		}
		code, _ := item.Object.Get("code")
		severity, _ := item.Object.Get("gravite")
		items[i].Object.Set("code", StringValue(PublicAlertCode(code.Text)))
		items[i].Object.Set("gravite", StringValue(PublicAlertSeverity(severity.Text)))
	}
	value.Object.Set("alertes", ListValue(items))
	return value, true
}

// SortPreflightAlerts stably orders alerts by severity (blocking, attention, info).
func SortPreflightAlerts(alerts []PreflightAlert) []PreflightAlert {
	return sortAlerts(slices.Clone(alerts))
}

// InsertAgreementAlert places the owner-agreement alert right after all blocking alerts (`cmd_ouvrir`).
func InsertAgreementAlert(alerts []PreflightAlert, alert PreflightAlert) []PreflightAlert {
	out := make([]PreflightAlert, 0, len(alerts)+1)
	for _, a := range alerts {
		if a.Severity == AlertBlocking {
			out = append(out, a)
		}
	}
	out = append(out, alert)
	for _, a := range alerts {
		if a.Severity != AlertBlocking {
			out = append(out, a)
		}
	}
	return out
}

// ActivityPreviewValue renders an ActivityPreview with Python's internal keys (`presenter_apercu`).
func ActivityPreviewValue(preview *ActivityPreview) Value {
	if preview == nil {
		return NullValue()
	}
	items := make([]Value, len(preview.Messages))
	for i, m := range preview.Messages {
		items[i] = ObjectValue(NewOrderedObject(
			Field{Key: "id", Value: IntValue(m.ID)},
			Field{Key: "canal", Value: StringValue(m.Channel)},          //nolint:misspell // internal key, translated at the boundary
			Field{Key: "canal_id", Value: IntValue(m.ChannelID)},        //nolint:misspell // internal key, translated at the boundary
			Field{Key: "canal_type", Value: StringValue(m.ChannelType)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "quand_paris", Value: StringValue(m.WhenLocal)},  //nolint:misspell // internal key, translated at the boundary
			Field{Key: "auteur", Value: StringValue(m.Author)},          //nolint:misspell // internal key, translated at the boundary
			Field{Key: "raisons", Value: stringSlice(m.Reasons)},        //nolint:misspell // internal key, translated at the boundary
			Field{Key: "commande", Value: StringValue(m.Command)},       //nolint:misspell // internal key, translated at the boundary
			Field{Key: "extrait", Value: StringValue(m.Excerpt)},        //nolint:misspell // internal key, translated at the boundary
		))
	}
	fields := []Field{
		{Key: "messages", Value: ListValue(items)},
		{Key: "total", Value: IntValue(int64(preview.Total))},
	}
	if preview.Remaining > 0 {
		fields = append(fields, Field{Key: "reste", Value: IntValue(int64(preview.Remaining))}) //nolint:misspell // internal key, translated at the boundary
	}
	return ObjectValue(NewOrderedObject(fields...))
}

// ActivityAlertText formats the concise alert summarizing cross-channel activity.
func ActivityAlertText(preview *ActivityPreview, tr *Translator) string {
	if preview == nil || len(preview.Messages) == 0 {
		return ""
	}
	limit := min(3, len(preview.Messages))
	examples := make([]string, limit)
	for i := 0; i < limit; i++ {
		m := preview.Messages[i]
		examples[i] = fmt.Sprintf("#%d (%s, %s: `%s`)", m.ID, m.Channel, strings.Join(m.Reasons, "+"), m.Command)
	}
	return tr.M("msg.activite.recent_found", IntParam("n", int64(preview.Total)),
		StringParam("exemples", strings.Join(examples, "; "))) //nolint:misspell // catalogue param shared with Python
}

// FreshnessReportValue renders a FreshnessReport with Python's internal collection-freshness keys.
func FreshnessReportValue(report *FreshnessReport) Value {
	if report == nil {
		return NullValue()
	}
	sources := make([]Value, len(report.Sources))
	for i, s := range report.Sources {
		sources[i] = ObjectValue(NewOrderedObject(
			Field{Key: "connecteur", Value: StringValue(s.Connector)},                 //nolint:misspell // internal key, translated at the boundary
			Field{Key: "derniere_collecte_paris", Value: optString(s.LastFinishedAt)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "age_minutes", Value: optInt64(s.AgeMinutes)},
		))
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "seuil_minutes", Value: IntValue(int64(report.ThresholdMinutes))}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "sources", Value: ListValue(sources)},
		Field{Key: "avertissement", Value: StringValue(report.Warning)}, //nolint:misspell // internal key, translated at the boundary
	))
}

// QualificationRequestValue renders a QualificationRequest with Python's internal keys (`evaluer_qualification`).
func QualificationRequestValue(req *QualificationRequest) Value {
	if req == nil {
		return NullValue()
	}
	people := make([]Value, len(req.People))
	for i, p := range req.People {
		props := NewOrderedObject()
		if p.Suggestion.Role != "" {
			props.Set(QualificationFieldRole, StringValue(p.Suggestion.Role))
		}
		if p.Suggestion.Trust != "" {
			props.Set(QualificationFieldTrust, StringValue(p.Suggestion.Trust))
		}
		if p.Suggestion.Tone != "" {
			props.Set(QualificationFieldTone, StringValue(p.Suggestion.Tone))
		}
		if p.Suggestion.Clue != "" {
			props.Set("indice", StringValue(p.Suggestion.Clue)) //nolint:misspell // internal key, translated at the boundary
		}
		people[i] = ObjectValue(NewOrderedObject(
			Field{Key: "slug", Value: StringValue(p.Slug)},
			Field{Key: "personne_id", Value: optInt64(p.PersonID)},              //nolint:misspell // internal key, translated at the boundary
			Field{Key: "nom", Value: StringValue(p.Name)},                       //nolint:misspell // internal key, translated at the boundary
			Field{Key: "identifiant", Value: StringValue(p.Identifier)},         //nolint:misspell // internal key, translated at the boundary
			Field{Key: "champs_manquants", Value: stringSlice(p.MissingFields)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "propositions_pre_remplies", Value: ObjectValue(props)},  //nolint:misspell // internal key, translated at the boundary
			Field{Key: "questions", Value: stringSlice(p.Questions)},
			Field{Key: "commandes_suivantes", Value: stringSlice(p.NextCommands)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	topicVal := NullValue()
	if req.Topic != nil {
		t := req.Topic
		topicVal = ObjectValue(NewOrderedObject(
			Field{Key: "nom", Value: StringValue(t.Name)},     //nolint:misspell // internal key, translated at the boundary
			Field{Key: "espace", Value: StringValue(t.Space)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "proposition_pre_remplie", Value: ObjectValue(NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
				Field{Key: "slug", Value: StringValue(t.Slug)},
				Field{Key: "libelle", Value: StringValue(t.Name)},    //nolint:misspell // internal key, translated at the boundary
				Field{Key: "perimetre", Value: StringValue(t.Scope)}, //nolint:misspell // internal key, translated at the boundary
			))},
			Field{Key: "question", Value: StringValue(t.Question)},
		))
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "personnes_a_qualifier", Value: ListValue(people)},           //nolint:misspell // internal key, translated at the boundary
		Field{Key: "sujet_a_cadrer", Value: topicVal},                           //nolint:misspell // internal key, translated at the boundary
		Field{Key: "commandes_suivantes", Value: stringSlice(req.NextCommands)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "soupape", Value: StringValue(req.Valve)},                    //nolint:misspell // internal key, translated at the boundary
	))
}

// QualificationRefusalError turns a hot-qualification requirement into a RefusalsError carrying the structured block.
func QualificationRefusalError(req *QualificationRequest, tr *Translator) *RefusalsError {
	refusal := QualificationRefusal(req, tr)
	if refusal == nil {
		return nil
	}
	val := QualificationRequestValue(req)
	refusal.QualificationRequired = &val
	return NewRefusals(*refusal)
}

// OwnerReaction is one active reaction placed by the owner on a message (`reactions_titulaire`).
type OwnerReaction struct {
	MessageID int64
	Reaction  string
	At        string
}

// OwnerReactionsText formats the owner's reactions on a message (`phrase_reactions`).
func OwnerReactionsText(reactions []OwnerReaction, loc *time.Location, tr *Translator) string {
	parts := make([]string, len(reactions))
	for i, r := range reactions {
		when := "?"
		if r.At != "" {
			if parsed, err := ParseUTC(r.At); err == nil {
				when = LocalISO(parsed, loc)
			} else {
				when = r.At
			}
		}
		parts[i] = tr.T("msg.services_envoi.reaction_on_message",
			StringParam("reaction", r.Reaction), IntParam("id", r.MessageID),
			StringParam("heure", when)) //nolint:misspell // catalogue param shared with Python
	}
	return strings.Join(parts, ", ")
}

// MessageImagesLine formats the pasted images alert detail for a message (`ligne_images`).
func MessageImagesLine(imageIDs []int64, tr *Translator) string {
	if len(imageIDs) == 0 {
		return ""
	}
	cmds := make([]string, len(imageIDs))
	for i, id := range imageIDs {
		cmds[i] = tr.M("msg.services_etat.read_attachment_cmd", IntParam("id", id))
	}
	key := "msg.services_etat.images_many"
	if len(imageIDs) == 1 {
		key = "msg.services_etat.images_one"
	}
	return tr.T(key, IntParam("n", int64(len(imageIDs))),
		StringParam("commandes", strings.Join(cmds, ", "))) //nolint:misspell // catalogue param shared with Python
}

// KnownGroupRef is an existing group chat with the same members, reported in `groupes_connus_memes_membres`.
type KnownGroupRef struct {
	ChannelID int64
	Title     string
}

// NewChatPairRender formats the `nouveau_chat` block for a one-to-one chat (`rendu_chat`).
func NewChatPairRender(personName string, existing bool, channelID *int64, discarded []int64,
	target *ChatTarget, tr *Translator) Value {
	if existing {
		note := tr.T("msg.services_chat.pair_chat_reused")
		if len(discarded) > 0 {
			ids := make([]string, len(discarded))
			for i, id := range discarded {
				ids[i] = "#" + strconv.FormatInt(id, 10)
			}
			note += tr.T("msg.services_chat.other_pair_chats_skipped", StringParam("ids", strings.Join(ids, ", ")))
		}
		return ObjectValue(NewOrderedObject(
			Field{Key: "personne", Value: StringValue(personName)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "chat_existant", Value: BoolValue(true)},    //nolint:misspell // internal key, translated at the boundary
			Field{Key: "canal_id", Value: optInt64(channelID)},     //nolint:misspell // internal key, translated at the boundary
			Field{Key: "note", Value: StringValue(note)},
		))
	}
	var user, by, warn, refusal = NullValue(), NullValue(), NullValue(), NullValue()
	if target != nil {
		if target.User != "" {
			user = StringValue(target.User)
		}
		if target.By != "" {
			by = StringValue(target.By)
		}
		if target.Warning != "" {
			warn = StringValue(target.Warning)
		}
		if target.Refusal != "" {
			refusal = StringValue(target.Refusal)
		}
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "personne", Value: StringValue(personName)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "chat_existant", Value: BoolValue(false)},   //nolint:misspell // internal key, translated at the boundary
		Field{Key: "canal_id", Value: optInt64(channelID)},     //nolint:misspell // internal key, translated at the boundary
		Field{Key: "invite", Value: user},
		Field{Key: "par", Value: by},             //nolint:misspell // internal key, translated at the boundary
		Field{Key: "avertissement", Value: warn}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "refus", Value: refusal},      //nolint:misspell // internal key, translated at the boundary
		Field{Key: "note", Value: StringValue(tr.T("msg.services_chat.pair_chat_created_on_send"))},
	))
}

// NewChatGroupRender formats the `nouveau_chat` block for a new group chat (`rendu_groupe`).
func NewChatGroupRender(channelID *int64, title string, targets GroupTargets, existing []KnownGroupRef,
	createdChatRef string, tr *Translator) Value {
	members := make([]Value, 0, len(targets.Targets)+1)
	members = append(members, ObjectValue(NewOrderedObject(
		Field{Key: "personne", Value: StringValue("titulaire")}, //nolint:misspell // internal key and value shared with Python
		Field{Key: "invite", Value: StringValue(tr.T("msg.services_chat.me_owner_account"))},
		Field{Key: "par", Value: StringValue("jeton")}, //nolint:misspell // internal key and value shared with Python
	)))
	for _, c := range targets.Targets {
		members = append(members, ObjectValue(NewOrderedObject(
			Field{Key: "personne", Value: StringValue(c.Name)},     //nolint:misspell // internal key, translated at the boundary
			Field{Key: "personne_id", Value: IntValue(c.PersonID)}, //nolint:misspell // internal key, translated at the boundary
			Field{Key: "invite", Value: optNonEmptyString(c.User)},
			Field{Key: "par", Value: optNonEmptyString(c.By)}, //nolint:misspell // internal key, translated at the boundary
		)))
	}
	knownGroups := make([]Value, len(existing))
	for i, g := range existing {
		knownGroups[i] = ObjectValue(NewOrderedObject(
			Field{Key: "canal_id", Value: IntValue(g.ChannelID)},   //nolint:misspell // internal key, translated at the boundary
			Field{Key: "titre", Value: optNonEmptyString(g.Title)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	note := tr.T("msg.services_chat.group_created_on_send")
	if createdChatRef != "" {
		note = tr.T("msg.services_chat.group_already_created", StringParam("chat", createdChatRef))
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "discussion_a_plusieurs", Value: BoolValue(true)},              //nolint:misspell // internal key, translated at the boundary
		Field{Key: "chat_existant", Value: BoolValue(false)},                      //nolint:misspell // internal key, translated at the boundary
		Field{Key: "canal_id", Value: optInt64(channelID)},                        //nolint:misspell // internal key, translated at the boundary
		Field{Key: "titre_discussion", Value: optNonEmptyString(title)},           //nolint:misspell // internal key, translated at the boundary
		Field{Key: "membres_invites", Value: ListValue(members)},                  //nolint:misspell // internal key, translated at the boundary
		Field{Key: "avertissements", Value: stringSlice(targets.Warnings)},        //nolint:misspell // internal key, translated at the boundary
		Field{Key: "refus", Value: stringSlice(targets.Refusals)},                 //nolint:misspell // internal key, translated at the boundary
		Field{Key: "groupes_connus_memes_membres", Value: ListValue(knownGroups)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "chat_deja_cree", Value: optNonEmptyString(createdChatRef)},    //nolint:misspell // internal key, translated at the boundary
		Field{Key: "note", Value: StringValue(note)},
	))
}

// NextStepMessage is the next-step hint for a chat message or reaction pre-flight (`next_step_message`).
func NextStepMessage(reference string, tr *Translator) string {
	return tr.M("msg.services_preflight.next_step_message", StringParam("ref", reference))
}

func optString(s *string) Value {
	if s == nil {
		return NullValue()
	}
	return StringValue(*s)
}

func optNonEmptyString(s string) Value {
	if s == "" {
		return NullValue()
	}
	return StringValue(s)
}

func optInt64(n *int64) Value {
	if n == nil {
		return NullValue()
	}
	return IntValue(*n)
}

func stringSlice(items []string) Value {
	out := make([]Value, len(items))
	for i, s := range items {
		out[i] = StringValue(s)
	}
	return ListValue(out)
}
