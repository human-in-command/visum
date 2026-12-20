// The opening and the confirmation of a pre-flight (ported from `valider_declaration`, `faits_dits` and the confirmation
// checks of `assistant/noyau/preflight.py` and `assistant/services_preflight.py`): what a declaration must say, what the
// owner said of a recipient, and what stops a confirmation. Pure: values in, sentences and refusals out.

package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// PreflightDeclaration is what a pre-flight declares at its opening. TopicKnown says the topic is in the database; a
// free one is accepted, and told.
type PreflightDeclaration struct {
	Channel    string
	Recipients []string
	Topic      string
	TopicKnown bool
	Commitment string
	Action     string
	MessageID  *int64
}

// ValidatePreflightDeclaration is the errors and the warnings of a declaration (`valider_declaration`).
func ValidatePreflightDeclaration(d PreflightDeclaration, tr *Translator) (errors, warnings []string) {
	errors, warnings = []string{}, []string{}
	blank := func(text string) bool { return strings.TrimFunc(text, searchSpace) == "" }
	if blank(d.Channel) {
		errors = append(errors, tr.T("preflight.valider_canal"))
	}
	if !slices.ContainsFunc(d.Recipients, func(r string) bool { return !blank(r) }) {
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

// The bounds of the facts recalled before a text is written.
const (
	maxStatedFacts     = 8
	maxStatedFactRunes = 300
)

// The attributes of an instruction, recalled word for word, and the ones a pre-flight shows elsewhere.
var (
	instructionAttributes = []string{"consigne", "regles_assistant"}
	shownFactAttributes   = []string{"fonction", "organisation", "style_tutoiement", "style_ton", "style_moment"}
)

// RecipientFact is one current fact on a person.
type RecipientFact struct {
	Attribute string
	Value     string
	Source    string
}

// StatedFacts is what the owner said of a recipient: the instructions, word for word and never cut, and the other facts
// in short.
type StatedFacts struct {
	Instructions []string
	Facts        []string
}

// cutLine is a text on one line, cut at bound characters with a mark: a cut shows.
func cutLine(text string, bound int) string {
	line := CleanSearchText(text)
	if utf8.RuneCountInString(line) <= bound {
		return line
	}
	return strings.TrimRightFunc(searchRunesPrefix(line, bound-1), searchSpace) + "…"
}

// StatedFactsOf recalls what the owner said of a recipient (`faits_dits`). Past the bound, a last line tells the total
// and the command that reads them all. The owner is no recipient: nothing.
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

// PreflightConfirmation is a pre-flight about to be confirmed. Alerts are the ones found at its opening. Send is the
// send mode then; CommitmentMandate says an active mandate allows commitments in this context.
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

// EvaluatePreflightConfirmation answers why a pre-flight may not be confirmed, in the order Python raises it
// (`cmd_confirmer`): it is over, else a blocking alert stands (one refusal for each, its code the subcode), else its
// text commits the owner and nothing may ever let it go. The first stage that refuses is the only one told. An
// agreement still awaited does not stop the confirmation: the use of the pre-flight checks it. A pre-flight confirmed
// once may be confirmed again.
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
			StringParam("ref", c.Reference), StringParam("etat", state))}}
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
		return CommitmentRefusals(CommitmentCheck{Commitment: c.Commitment, Mandate: c.CommitmentMandate,
			Send: c.Send, MailOperation: c.MailOperation}, tr)
	}
	return []Refusal{}
}
