package core

import (
	"slices"
	"strings"
)

// A blocking severity stops the confirmation.
const (
	AlertBlocking  = "bloquant"
	AlertAttention = "attention"
	AlertInfo      = "info"
)

type PreflightAlert struct {
	Code     string
	Severity string
	Text     string
}

// An unknown severity blocks too.
func (a PreflightAlert) Blocks() bool { return a.Severity != AlertAttention && a.Severity != AlertInfo }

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

func sortAlerts(alerts []PreflightAlert) []PreflightAlert {
	slices.SortStableFunc(alerts, func(a, b PreflightAlert) int { return alertRank(a) - alertRank(b) })
	return alerts
}

const (
	topicNotToHandle  = "ne_pas_traiter"
	topicOwnerOnly    = "titulaire_seul"
	topicProjectAgent = "agent_de_projet"
)

const (
	styleNotValidated = "non_validee"
	styleUnknown      = "aucun"
)

type PreflightTopic struct {
	Label     string
	Perimeter string
}

// Trust is "" when nobody qualified it.
type PreflightPerson struct {
	Name            string
	IsOwner         bool
	Trust           string
	TrustHidden     bool // a level is set that the reader is not shown (#930): nothing to ask
	StyleValidation string
	UncertainFacts  []string
}

type PreflightCase struct {
	ID            int64
	Title         string
	State         string
	NeverFollowUp bool
}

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

type alertList struct {
	alerts    []PreflightAlert
	questions []string
}

func (l *alertList) add(code, severity, text string) {
	l.alerts = append(l.alerts, PreflightAlert{Code: code, Severity: severity, Text: text})
}

func (l *alertList) ask(text string) { l.questions = append(l.questions, text) }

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

// A mode nobody knows blocks, as it does at the send.
func modeAlerts(list *alertList, c PreflightContext, tr *Translator) {
	switch c.Mode.Send {
	case SendNever:
		list.add(alertCodeModeJamais, AlertBlocking, tr.T("preflight.alerte_mode_jamais"))
	case SendProposal:
		text := c.Mode.OnOwnerAgreement
		if text == "" {
			text = tr.T("preflight.alerte_validation_requise")
			switch {
			case c.Action == PreflightActionReaction:
				text = tr.T("preflight.alerte_validation_requise_approval")
			case c.ChannelType == ChannelMail:
				text = tr.T("preflight.alerte_validation_requise_mail")
			}
		}
		if c.Action == PreflightActionAgenda {
			text = agendaShowAndWait(c.Mode, tr)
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

func agendaShowAndWait(mode SendMode, tr *Translator) string {
	text := tr.T("preflight.agenda_show_and_wait")
	if mode.OnOwnerAgreement != "" {
		return mode.OnOwnerAgreement + "; " + text
	}
	return text
}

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
	if alert, reserved := reserveAlert(*c.Topic, tr); reserved {
		list.alerts = append(list.alerts, alert)
	} else if c.Topic.Perimeter == topicProjectAgent {
		list.add(alertCodeSujetAgentDeProjet, AlertAttention, tr.T("preflight.alerte_sujet_agent_de_projet", label))
	}
	if u := c.UndrivenTopic; u != nil {
		list.add(alertCodeDeclaredTopicNotQualified, AlertAttention, tr.T("preflight.alert_declared_topic_not_qualified",
			label, StringParam("commande", QualifyTopicCommand(tr, u.MessageID, u.Slug))))
	}
}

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
