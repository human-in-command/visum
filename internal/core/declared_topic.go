// A send obeys the topic recorded on the message, and only one set with `message qualify --topic` drives the matrix.

package core

import (
	"slices"
	"strconv"
)

const topicSourceExplicit = "explicite"

type UnconfirmedTopic struct {
	ID        int64
	Slug      string
	Label     string
	Perimeter string
}

type UndrivenTopic struct {
	MessageID int64
	Slug      string
}

// Only a topic set explicitly on the message counts: an inherited or unknown-origin topic does not.
func DeclaredTopicDrives(declaredID int64, messageTopicID *int64, messageTopicSource string) bool {
	return messageTopicID != nil && *messageTopicID == declaredID && messageTopicSource == topicSourceExplicit
}

func TopicNumber(ref string) (int64, bool) {
	n, err := strconv.ParseUint(ref, 10, 63)
	if err != nil || n == 0 {
		return 0, false
	}
	return int64(n), true
}

func QualifyTopicCommand(tr *Translator, messageID int64, slug string) string {
	if slug == "" {
		slug = "SLUG"
	}
	return tr.T("preflight.qualify_topic_command", StringParam("id", strconv.FormatInt(messageID, 10)),
		StringParam("sujet", slug))
}

func (t UnconfirmedTopic) shownLabel(tr *Translator) string {
	if t.Label == "" {
		return tr.T("msg.services_preflight.hidden_topic")
	}
	return t.Label
}

func MissingTopicRefusal(messageID int64, unconfirmed *UnconfirmedTopic, tr *Translator) Refusal {
	message := IntParam("message", messageID)
	reason, slug := tr.T("msg.services_preflight.message_without_topic", message), ""
	if unconfirmed != nil {
		slug = unconfirmed.Slug
		reason = tr.T("msg.services_preflight.message_topic_unconfirmed", message,
			StringParam("libelle", unconfirmed.shownLabel(tr)))
	}
	fix := QualifyTopicCommand(tr, messageID, slug)
	if unconfirmed != nil && slug == "" {
		fix = tr.T("preflight.ask_owner_to_confirm_topic", StringParam("commande", fix))
	}
	return Refusal{Code: CodeTopicMissing, Rule: tr.T("regle.preflight"), Reason: reason, Fix: &fix}
}

func WithUnconfirmedTopicAlert(alerts []PreflightAlert, messageID int64, unconfirmed *UnconfirmedTopic,
	declared *int64, tr *Translator) []PreflightAlert {
	if unconfirmed == nil || !IsReservedTopicScope(unconfirmed.Perimeter) ||
		(declared != nil && *declared == unconfirmed.ID) {
		return alerts
	}
	confirm := "preflight.run_to_confirm_topic"
	if unconfirmed.Slug == "" {
		confirm = "preflight.ask_owner_to_confirm_topic"
	}
	text := tr.T("preflight.alert_unconfirmed_reserved_topic", StringParam("libelle", unconfirmed.shownLabel(tr)),
		StringParam("confirmation", tr.T(confirm,
			StringParam("commande", QualifyTopicCommand(tr, messageID, unconfirmed.Slug)))))
	return sortAlerts(append(slices.Clone(alerts),
		PreflightAlert{Code: alertCodeUnconfirmedReservedTopic, Severity: AlertAttention, Text: text}))
}

func QualifyTopicFix(tr *Translator, messageID int64, slug string) string {
	return tr.T("regles.proposition_absente_fix_sujet", StringParam("commande", QualifyTopicCommand(tr, messageID, slug)))
}

// The stricter of the two modes, so that a "never" on either is told. A commitment needs a mandate on both sides; the mark stays the send's.
func AnnouncedMode(obeyed, asked SendMode) (out SendMode, declared bool) {
	out = obeyed
	if declared = sendRank(asked.Send) < sendRank(obeyed.Send); declared {
		out = asked
		out.Mark, out.MarkedText = obeyed.Mark, obeyed.MarkedText
	}
	if obeyed.CommitmentMandateID == nil || asked.CommitmentMandateID == nil {
		out.CommitmentMandateID = nil
	}
	return out, declared
}
