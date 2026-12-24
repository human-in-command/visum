// The alerts of a pre-flight (ported from `assembler_alertes` of `assistant/noyau/preflight.py`): what the code knows
// that the one who writes must read first, and the questions to put to the owner. Deterministic and pure: the context
// in, the alerts out, the blocking ones first.

package core

import (
	"slices"
	"strings"
)

// The severities of an alert, as stored. A blocking one stops the confirmation of the pre-flight.
const (
	AlertBlocking  = "bloquant"
	AlertAttention = "attention"
	AlertInfo      = "info"
)

// PreflightAlert is one alert of a pre-flight.
type PreflightAlert struct {
	Code     string
	Severity string
	Text     string
}

// Blocks reports whether an alert stops the confirmation. A severity nobody knows does.
func (a PreflightAlert) Blocks() bool { return a.Severity != AlertAttention && a.Severity != AlertInfo }

// alertRank orders the alerts, the blocking ones first.
func alertRank(a PreflightAlert) int {
	switch a.Severity {
	case AlertInfo:
		return 2
	case AlertAttention:
		return 1
	default:
		return 0
	}
}

// sortAlerts orders alerts by severity, keeping the order of their appearance.
func sortAlerts(alerts []PreflightAlert) []PreflightAlert {
	slices.SortStableFunc(alerts, func(a, b PreflightAlert) int { return alertRank(a) - alertRank(b) })
	return alerts
}

// The perimeters of a topic that change what may be written, as stored.
const (
	topicNotToHandle  = "ne_pas_traiter"
	topicOwnerOnly    = "titulaire_seul"
	topicProjectAgent = "agent_de_projet"
)

// The states of a writing style, as the pre-flight reads them.
const (
	styleNotValidated = "non_validee"
	styleUnknown      = "aucun"
)

// PreflightTopic is the known topic of a pre-flight.
type PreflightTopic struct {
	Label     string
	Perimeter string
}

// PreflightPerson is one person a pre-flight writes to. Trust is "" when nobody qualified it. UncertainFacts are the
// names of the facts that are assumed or inferred.
type PreflightPerson struct {
	Name            string
	IsOwner         bool
	Trust           string
	TrustHidden     bool // a level is set that the reader is not shown (#930): nothing to ask
	StyleValidation string
	UncertainFacts  []string
}

// PreflightCase is an open case of the conversation.
type PreflightCase struct {
	ID            int64
	Title         string
	State         string
	NeverFollowUp bool
}

// PreflightContext is everything the alerts read. ExtraRecipients and MissingRecipients are the gaps between the
// declared recipients and the real ones.
type PreflightContext struct {
	Mode              SendMode
	AutoSuspended     bool
	Topic             *PreflightTopic
	UndrivenTopic     *UndrivenTopic // the declared topic the send of the message will not obey, nil when it does
	FreeTopic         string
	Action            string
	ChannelType       string
	People            []PreflightPerson
	Cases             []PreflightCase
	ExtraRecipients   []string
	MissingRecipients []string
	GuardTypes        []string
}

// alertList gathers alerts and questions.
type alertList struct {
	alerts    []PreflightAlert
	questions []string
}

func (l *alertList) add(code, severity, text string) {
	l.alerts = append(l.alerts, PreflightAlert{Code: code, Severity: severity, Text: text})
}

func (l *alertList) ask(text string) { l.questions = append(l.questions, text) }

// PreflightAlerts is the alerts of a pre-flight and the questions to put to the owner (`assembler_alertes`).
func PreflightAlerts(c PreflightContext, tr *Translator) ([]PreflightAlert, []string) {
	list := &alertList{alerts: []PreflightAlert{}, questions: []string{}}
	modeAlerts(list, c, tr)
	topicAlerts(list, c, tr)
	if c.Action == PreflightActionMail {
		others := []string{}
		for _, person := range c.People {
			if !person.IsOwner {
				others = append(others, person.Name)
			}
		}
		if len(others) > 0 {
			list.add(alertCodeMailHorsTitulaire, AlertBlocking, tr.T("preflight.alerte_mail_hors_titulaire",
				StringParam("autres", strings.Join(others, ", "))))
		}
	}
	for _, item := range c.Cases {
		if item.NeverFollowUp && item.State != "clos" && item.State != "abandonne" { //nolint:misspell // name shared with Python
			list.add(alertCodeDossierNeJamaisRelancer, AlertAttention, tr.T("preflight.alerte_dossier_ne_jamais_relancer",
				IntParam("id", item.ID), StringParam("titre", item.Title)))
		}
	}
	if len(c.ExtraRecipients) > 0 || len(c.MissingRecipients) > 0 {
		names := func(list []string) string {
			if len(list) == 0 {
				return "-"
			}
			return strings.Join(list, ", ")
		}
		list.add(alertCodeDestinatairesIncoherents, AlertBlocking, tr.T("preflight.alerte_destinataires_incoherents",
			StringParam("en_trop", names(c.ExtraRecipients)), StringParam("manquants", names(c.MissingRecipients))))
	}
	for _, person := range c.People {
		personAlerts(list, person, tr)
	}
	if slices.Contains(c.GuardTypes, "terme_interdit") || slices.Contains(c.GuardTypes, "membres_exacts") {
		list.add(alertCodeCanalAGarde, AlertInfo, tr.T("preflight.alerte_canal_a_garde"))
	}
	if c.ChannelType == ChannelNotes {
		list.add(alertCodeMarqueImposeeNotes, AlertInfo, tr.T("preflight.alerte_marque_imposee_notes"))
	}
	return sortAlerts(list.alerts), list.questions
}

// modeAlerts tells what the send mode asks for. A mode nobody knows blocks, as it does at the send.
func modeAlerts(list *alertList, c PreflightContext, tr *Translator) {
	switch c.Mode.Send {
	case SendNever:
		list.add(alertCodeModeJamais, AlertBlocking, tr.T("preflight.alerte_mode_jamais"))
	case SendProposal:
		text := c.Mode.OnOwnerAgreement
		if text == "" {
			text = tr.T("preflight.alerte_validation_requise")
			if c.ChannelType == ChannelMail {
				text = tr.T("preflight.alerte_validation_requise_mail")
			}
		}
		list.add(alertCodeValidationRequise, AlertAttention, text)
	case SendAuto:
	default:
		list.add(alertCodeModeInconnu, AlertBlocking, unknownModeRefusal(tr, c.Mode.Send, "").Reason)
	}
	if c.AutoSuspended {
		list.add(alertCodeAutoSuspendu, AlertAttention, tr.T("preflight.alerte_auto_suspendu"))
	}
}

// topicAlerts tells what the perimeter of the topic allows, or that the topic is not known yet.
func topicAlerts(list *alertList, c PreflightContext, tr *Translator) {
	if c.Topic == nil {
		if c.FreeTopic != "" {
			topic := StringParam("sujet", c.FreeTopic)
			list.add(alertCodeSujetACadrer, AlertInfo, tr.T("preflight.alerte_sujet_a_cadrer", topic))
			list.ask(tr.T("preflight.demander_sujet", topic))
		}
		return
	}
	label := StringParam("libelle", c.Topic.Label)
	switch c.Topic.Perimeter {
	case topicNotToHandle:
		list.add(alertCodeSujetNePasTraiter, AlertBlocking, tr.T("preflight.alerte_sujet_ne_pas_traiter", label))
	case topicOwnerOnly:
		list.add(alertCodeSujetTitulaireSeul, AlertBlocking, tr.T("preflight.alerte_sujet_titulaire_seul", label))
	case topicProjectAgent:
		list.add(alertCodeSujetAgentDeProjet, AlertAttention, tr.T("preflight.alerte_sujet_agent_de_projet", label))
	default:
	}
	if u := c.UndrivenTopic; u != nil {
		list.add(alertCodeDeclaredTopicNotQualified, AlertAttention, tr.T("preflight.alert_declared_topic_not_qualified",
			label, StringParam("commande", QualifyTopicCommand(tr, u.MessageID, u.Slug))))
	}
}

// personAlerts tells what is not established about a recipient: the trust, the facts, the writing style.
func personAlerts(list *alertList, person PreflightPerson, tr *Translator) {
	if person.IsOwner {
		return
	}
	name := StringParam("nom", person.Name)
	if !person.TrustHidden && (person.Trust == "" || person.Trust == "a_qualifier") {
		list.add(alertCodeConfianceAQualifier, AlertAttention, tr.T("preflight.alerte_confiance_a_qualifier", name))
		list.ask(tr.T("preflight.demander_confiance", name))
	}
	if n := len(person.UncertainFacts); n > 0 {
		list.add(alertCodeFaitsNonCertains, AlertInfo, tr.T("preflight.alerte_faits_non_certains", name, IntParam("n", int64(n)),
			StringParam("faits", strings.Join(person.UncertainFacts[:min(n, 6)], ", "))))
	}
	switch person.StyleValidation {
	case styleNotValidated:
		list.add(alertCodeStyleNonValide, AlertAttention, tr.T("preflight.alerte_style_non_valide", name))
		list.ask(tr.T("preflight.demander_style_valider", name))
	case styleUnknown:
		list.add(alertCodeStyleInconnu, AlertAttention, tr.T("preflight.alerte_style_inconnu", name))
		list.ask(tr.T("preflight.demander_style_inconnu", name))
	default:
	}
}
