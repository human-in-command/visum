package core

import "slices"

func IsReservedTopicScope(scope string) bool {
	return scope == topicOwnerOnly || scope == topicNotToHandle
}

func TopicScopeChangeRequiresApproval(old, scope string) bool {
	return IsReservedTopicScope(old) && old != scope
}

func MessageTopicChangeRequiresApproval(scope, source string, old, topic int64) bool {
	return source == topicSourceExplicit && IsReservedTopicScope(scope) && old != topic
}

func reserveAlert(topic PreflightTopic, tr *Translator) (PreflightAlert, bool) {
	label := StringParam("libelle", topic.Label)
	if topic.Label == "" {
		label = StringParam("libelle", tr.T("msg.services_preflight.hidden_topic"))
	}
	switch topic.Perimeter {
	case topicNotToHandle:
		return PreflightAlert{alertCodeSujetNePasTraiter, AlertBlocking, tr.T("preflight.alerte_sujet_ne_pas_traiter", label)}, true
	case topicOwnerOnly:
		return PreflightAlert{alertCodeSujetTitulaireSeul, AlertBlocking, tr.T("preflight.alerte_sujet_titulaire_seul", label)}, true
	default:
		return PreflightAlert{}, false
	}
}

func WithReserveAlerts(alerts []PreflightAlert, topics []PreflightTopic, tr *Translator) []PreflightAlert {
	out := slices.Clone(alerts)
	for _, topic := range topics {
		if alert, reserved := reserveAlert(topic, tr); reserved && !slices.Contains(out, alert) {
			out = append(out, alert)
		}
	}
	return sortAlerts(out)
}

func reserveRefusals(topics []PreflightTopic, tr *Translator) []Refusal {
	refusals := []Refusal{}
	for _, alert := range WithReserveAlerts(nil, topics, tr) {
		refusals = append(refusals, Refusal{Code: codeBlockingAlertSubcoded + ":" + alert.Code,
			Rule: tr.T("regle.preflight"), Reason: alert.Text})
	}
	return refusals
}
