package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

type PreflightDeclaration struct {
	Channel    string
	Recipients []string
	Topic      string
	TopicKnown bool
	Commitment string
	Action     string
	MessageID  *int64

	InvitesNobody bool
}

func ValidatePreflightDeclaration(d PreflightDeclaration, tr *Translator) (errors, warnings []string) {
	errors, warnings = []string{}, []string{}
	blank := func(text string) bool { return strings.TrimFunc(text, searchSpace) == "" }
	if blank(d.Channel) {
		errors = append(errors, tr.T("preflight.valider_canal"))
	}
	if !d.InvitesNobody && !slices.ContainsFunc(d.Recipients, func(r string) bool { return !blank(r) }) {
		errors = append(errors, tr.T("preflight.valider_destinataire"))
	}
	if blank(d.Topic) {
		errors = append(errors, tr.T("preflight.valider_sujet"))
	} else if !d.TopicKnown {
		warnings = append(warnings, tr.T("preflight.valider_sujet_libre", StringParam("sujet", strings.TrimFunc(d.Topic, searchSpace))))
	}
	if d.Commitment != CommitmentYes && d.Commitment != CommitmentNo {
		errors = append(errors, tr.T("preflight.valider_engagement"))
	}
	if !slices.Contains(PreflightActions, d.Action) {
		errors = append(errors, tr.T("preflight.valider_action", StringParam("action", d.Action),
			StringParam("actions", strings.Join(PreflightActions, "|"))))
	}
	if d.Action == PreflightActionReaction && (d.MessageID == nil || *d.MessageID == 0) {
		errors = append(errors, tr.T("preflight.valider_reaction_message"))
	}
	return errors, warnings
}

const (
	maxStatedFacts     = 8
	maxStatedFactRunes = 300
)

var (
	instructionAttributes = []string{"consigne", "regles_assistant"}
	shownFactAttributes   = []string{"fonction", "organisation", "style_tutoiement", "style_ton", "style_moment"}
)

type RecipientFact struct {
	Attribute string
	Value     string
	Source    string
}

// The instructions are kept word for word, never cut.
type StatedFacts struct {
	Instructions []string
	Facts        []string
}

// bound is in characters; a cut is marked.
func cutLine(text string, bound int) string {
	line := CleanSearchText(text)
	if utf8.RuneCountInString(line) <= bound {
		return line
	}
	return strings.TrimRightFunc(searchRunesPrefix(line, bound-1), searchSpace) + "…"
}

// The owner is no recipient: nothing is recalled for them.
func StatedFactsOf(facts []RecipientFact, isOwner bool, slug string, tr *Translator) StatedFacts {
	out := StatedFacts{}
	if isOwner {
		return out
	}
	for _, fact := range facts {
		switch {
		case fact.Source != AgendaDecisionOwnerSource || strings.TrimFunc(fact.Value, searchSpace) == "":
		case slices.Contains(instructionAttributes, fact.Attribute):
			out.Instructions = append(out.Instructions, fact.Value)
		case !slices.Contains(shownFactAttributes, fact.Attribute):
			out.Facts = append(out.Facts, tr.Name(CategoryValues, fact.Attribute)+": "+cutLine(fact.Value, maxStatedFactRunes))
		}
	}
	if total := len(out.Facts); total > maxStatedFacts {
		if slug == "" {
			slug = "SLUG"
		}
		out.Facts = append(slices.Clone(out.Facts[:maxStatedFacts]),
			tr.M("msg.preflight.more_stated_facts", IntParam("total", int64(total)), StringParam("slug", slug)))
	}
	return out
}

type PreflightConfirmation struct {
	Reference         string
	State             string
	ExpiresAt         string
	Action            string
	Commitment        string
	Send              string
	MailOperation     string
	CommitmentMandate bool
	Alerts            []PreflightAlert
	Now               string // UTC ISO
}

// An agreement still awaited does not stop the confirmation: the use of the pre-flight checks it.
func EvaluatePreflightConfirmation(c PreflightConfirmation, tr *Translator) []Refusal {
	rule := tr.T("regle.preflight")
	state := PreflightStateAt(c.State, c.ExpiresAt, c.Now)
	if state != PreflightStateOpen && state != PreflightStateConfirmed {
		code := CodePreflightNotConfirmed
		switch state {
		case PreflightStateExpired:
			code = CodePreflightExpired
		case PreflightStateConsumed:
			code = CodePreflightAlreadyUsed
		default:
		}
		return []Refusal{{Code: code, Rule: rule, Reason: tr.T("refus.preflight.non_confirmable",
			StringParam("ref", c.Reference), StringParam("etat", tr.Value(state)))}}
	}
	blocking := []Refusal{}
	for _, alert := range c.Alerts {
		if alert.Blocks() {
			blocking = append(blocking, Refusal{Code: codeBlockingAlertSubcoded + ":" + alert.Code, Rule: rule, Reason: alert.Text})
		}
	}
	if len(blocking) > 0 {
		return blocking
	}
	if c.Commitment != CommitmentNo && !MayAwaitAgreement(c.Action, c.Send, c.MailOperation) {
		return CommitmentRefusals(CommitmentCheck{Action: c.Action, Commitment: c.Commitment, Mandate: c.CommitmentMandate,
			Send: c.Send, MailOperation: c.MailOperation}, tr)
	}
	return []Refusal{}
}
