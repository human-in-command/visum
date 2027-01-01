package core

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidatePreflightDeclaration(t *testing.T) {
	tr := mustTranslator(t, "en")
	good := PreflightDeclaration{Channel: "5", Recipients: []string{"Ida"}, Topic: "budget", TopicKnown: true, Commitment: CommitmentNo, Action: PreflightActionMessage}
	for _, c := range []struct {
		name             string
		change           func(*PreflightDeclaration)
		errors, warnings int
	}{
		{"complete", func(*PreflightDeclaration) {}, 0, 0},
		{"free topic", func(d *PreflightDeclaration) { d.TopicKnown = false }, 0, 1},
		{"reaction to a message", func(d *PreflightDeclaration) { d.Action, d.MessageID = PreflightActionReaction, ptr(int64(7)) }, 0, 0},
		{"no channel", func(d *PreflightDeclaration) { d.Channel = " \x1c" }, 1, 0},
		{"no recipient", func(d *PreflightDeclaration) { d.Recipients = nil }, 1, 0},
		{"blank recipients", func(d *PreflightDeclaration) { d.Recipients = []string{"", " "} }, 1, 0},
		{"a block invites nobody", func(d *PreflightDeclaration) { d.Recipients, d.InvitesNobody = nil, true }, 0, 0},
		{"a block with a recipient", func(d *PreflightDeclaration) { d.InvitesNobody = true }, 0, 0},
		{"no topic", func(d *PreflightDeclaration) { d.Topic, d.TopicKnown = " ", false }, 1, 0},
		{"no commitment", func(d *PreflightDeclaration) { d.Commitment = "" }, 1, 0},
		{"commitment in English", func(d *PreflightDeclaration) { d.Commitment = "yes" }, 1, 0},
		{"action nobody knows", func(d *PreflightDeclaration) { d.Action = "call" }, 1, 0},
		{"reaction to nothing", func(d *PreflightDeclaration) { d.Action = PreflightActionReaction }, 1, 0},
		{"nothing at all", func(d *PreflightDeclaration) { *d = PreflightDeclaration{} }, 5, 0},
	} {
		d := good
		c.change(&d)
		errors, warnings := ValidatePreflightDeclaration(d, tr)
		if len(errors) != c.errors || len(warnings) != c.warnings {
			t.Errorf("%s: errors %q, warnings %q", c.name, errors, warnings)
		}
		for _, text := range append(errors, warnings...) {
			checkSentence(t, c.name, text)
		}
	}
}

func TestBlockIsJudgedOnNoPerson(t *testing.T) {
	if pids := AgendaModePIDs(nil); len(pids) != 0 {
		t.Errorf("a block names people for its mode: %v", pids)
	}
	if contacts := AgendaContacts(CalendarCreate, nil); len(contacts) != 0 {
		t.Errorf("a block names contacts: %v", contacts)
	}
	if recipients := AgendaDefaultRecipients(nil, nil); len(recipients) != 0 {
		t.Errorf("a block without an owner record has recipients: %v", recipients)
	}
	if recipients := AgendaDefaultRecipients(nil, []int64{7}); !slices.Equal(recipients, []string{"7"}) {
		t.Errorf("the owner record is no longer the recipient of a block: %v", recipients)
	}
}

func TestStatedFactsOf(t *testing.T) {
	tr := mustTranslator(t, "en")
	stated := func(attribute, value string) RecipientFact {
		return RecipientFact{Attribute: attribute, Value: value, Source: AgendaDecisionOwnerSource}
	}
	facts := []RecipientFact{stated("consigne", " Be brief "), stated("fonction", "x"), stated("lien_titulaire", "old  friend"),
		stated("note", " \x1c"), {Attribute: "entite", Value: "y", Source: "suppose"}}
	got := StatedFactsOf(facts, false, "ida", tr)
	if !slices.Equal(got.Instructions, []string{" Be brief "}) || !slices.Equal(got.Facts, []string{"owner_link: old friend"}) {
		t.Errorf("stated facts: %+v", got)
	}
	if got := StatedFactsOf(facts, true, "ida", tr); got.Instructions != nil || got.Facts != nil {
		t.Errorf("the owner is told facts on themselves: %+v", got)
	}
	many := make([]RecipientFact, maxStatedFacts+1)
	for i := range many {
		many[i] = stated("note", strings.Repeat("\u00e9", 400))
	}
	if got := StatedFactsOf(many[:maxStatedFacts], false, "", tr); len(got.Facts) != maxStatedFacts {
		t.Errorf("%d facts told, want %d", len(got.Facts), maxStatedFacts)
	}
	got = StatedFactsOf(many, false, "", tr)
	if len(got.Facts) != maxStatedFacts+1 || got.Facts[maxStatedFacts] != "… 9 stated facts in all, the rest not shown: visum person show SLUG" {
		t.Errorf("the facts left out are not told: %q", got.Facts[len(got.Facts)-1])
	}
	if n := utf8.RuneCountInString(strings.TrimPrefix(got.Facts[0], "note: ")); n != maxStatedFactRunes || !strings.HasSuffix(got.Facts[0], "…") {
		t.Errorf("a long fact is cut at %d characters: %q", n, got.Facts[0])
	}
	if long := StatedFactsOf([]RecipientFact{stated("consigne", strings.Repeat("a", 4000))}, false, "", tr); len(long.Instructions[0]) != 4000 {
		t.Error("an instruction was cut")
	}
}

func TestEvaluatePreflightConfirmation(t *testing.T) {
	blocking := PreflightAlert{Code: "mode_jamais", Severity: AlertBlocking, Text: "blocked"}
	good := PreflightConfirmation{Reference: "PF-12", State: PreflightStateOpen, ExpiresAt: "2026-10-16T10:20:00Z", Action: PreflightActionMessage,
		Commitment: CommitmentNo, Send: SendProposal, Now: preflightNow}
	for _, c := range []struct {
		name   string
		change func(*PreflightConfirmation)
		want   []string
	}{
		{"open", func(*PreflightConfirmation) {}, nil},
		{"confirmed again", func(c *PreflightConfirmation) { c.State = PreflightStateConfirmed }, nil},
		{"with a warning", func(c *PreflightConfirmation) {
			c.Alerts = []PreflightAlert{{Code: "x", Severity: AlertAttention, Text: "read"}, {Code: "y", Severity: AlertInfo, Text: "read"}}
		}, nil},
		{"committing, agreement awaited", func(c *PreflightConfirmation) { c.Commitment = CommitmentYes }, nil},
		{"committing reaction, under a mandate", func(c *PreflightConfirmation) {
			c.Commitment, c.Action, c.CommitmentMandate = CommitmentYes, PreflightActionReaction, true
		}, nil},
		{"over", func(c *PreflightConfirmation) { c.Now = "2026-10-16T10:20:00Z" }, []string{CodePreflightExpired}},
		{"used", func(c *PreflightConfirmation) { c.State = PreflightStateConsumed }, []string{CodePreflightAlreadyUsed}},
		{"cancelled", func(c *PreflightConfirmation) { c.State = PreflightStateCancelled }, []string{CodePreflightNotConfirmed}},
		{"no state", func(c *PreflightConfirmation) { c.State = "" }, []string{CodePreflightNotConfirmed}},
		{"blocking alert", func(c *PreflightConfirmation) { c.Alerts = []PreflightAlert{blocking} }, []string{codeBlockingAlertSubcoded + ":mode_jamais"}},
		{"two blocking alerts", func(c *PreflightConfirmation) {
			c.Alerts = []PreflightAlert{blocking, {Code: "y", Severity: AlertAttention, Text: "read"}, {Code: "z", Severity: AlertBlocking, Text: "again"}}
		}, []string{codeBlockingAlertSubcoded + ":mode_jamais", codeBlockingAlertSubcoded + ":z"}},
		{"severity nobody knows", func(c *PreflightConfirmation) {
			c.Alerts = []PreflightAlert{{Code: "z", Severity: "high", Text: "odd"}}
		}, []string{codeBlockingAlertSubcoded + ":z"}},
		{"committing, mode never", func(c *PreflightConfirmation) { c.Commitment, c.Send = CommitmentYes, SendNever }, []string{CodeCommitmentWithoutMandate}},
		{"committing calendar write", func(c *PreflightConfirmation) { c.Commitment, c.Action = CommitmentYes, PreflightActionAgenda }, []string{CodeCommitmentWithoutMandate}},
		{"committing reaction", func(c *PreflightConfirmation) { c.Commitment, c.Action = CommitmentYes, PreflightActionReaction }, []string{CodeCommitmentWithoutMandate}},
		{"committing mail of no operation", func(c *PreflightConfirmation) { c.Commitment, c.Action = CommitmentYes, PreflightActionMail }, []string{CodeCommitmentWithoutMandate}},
		{"nothing filled in", func(c *PreflightConfirmation) { *c = PreflightConfirmation{} }, []string{CodePreflightNotConfirmed}},
		{"over and blocked and committing", func(c *PreflightConfirmation) {
			c.Now, c.Alerts, c.Commitment, c.Send = "2026-10-16T10:20:00Z", []PreflightAlert{blocking}, CommitmentYes, SendNever
		}, []string{CodePreflightExpired}},
		{"blocked and committing", func(c *PreflightConfirmation) {
			c.Alerts, c.Commitment, c.Send = []PreflightAlert{blocking}, CommitmentYes, SendNever
		}, []string{codeBlockingAlertSubcoded + ":mode_jamais"}},
	} {
		confirmation := good
		c.change(&confirmation)
		got := EvaluatePreflightConfirmation(confirmation, mustTranslator(t, "en"))
		if codes := refusalCodes(got); !slices.Equal(codes, c.want) {
			t.Errorf("%s: refusals %q, want %q", c.name, codes, c.want)
		}
		for _, r := range got {
			base, _ := SplitCode(r.Code)
			if _, known := Lookup(base); !known || r.Rule == "" {
				t.Errorf("%s: %q is no public code of the catalogue, or names no rule", c.name, r.Code)
			}
			checkSentence(t, c.name, r.Reason)
		}
	}
}

func alertNames(alerts []PreflightAlert) []string {
	names := []string{}
	for _, a := range alerts {
		names = append(names, a.Code+" "+a.Severity)
	}
	return names
}

func TestPreflightAlerts(t *testing.T) {
	tr := mustTranslator(t, "en")
	quiet := PreflightContext{Mode: SendMode{Send: SendAuto}, Action: PreflightActionMessage}
	person := func(p PreflightPerson) func(*PreflightContext) {
		return func(c *PreflightContext) { c.People = []PreflightPerson{p} }
	}
	for _, c := range []struct {
		name      string
		change    func(*PreflightContext)
		want      []string
		questions int
	}{
		{"nothing to tell", func(*PreflightContext) {}, nil, 0},
		{"mode never", func(c *PreflightContext) { c.Mode.Send = SendNever }, []string{"mode_jamais bloquant"}, 0},
		{"proposal", func(c *PreflightContext) { c.Mode.Send = SendProposal }, []string{"validation_requise attention"}, 0},
		{"mode nobody knows", func(c *PreflightContext) { c.Mode.Send = "" }, []string{"mode_inconnu bloquant"}, 0},
		{"kill switch", func(c *PreflightContext) { c.AutoSuspended = true }, []string{"auto_suspendu attention"}, 0},
		{"topic not to handle", func(c *PreflightContext) { c.Topic = &PreflightTopic{Perimeter: topicNotToHandle} }, []string{"sujet_ne_pas_traiter bloquant"}, 0},
		{"topic of the owner", func(c *PreflightContext) { c.Topic = &PreflightTopic{Perimeter: topicOwnerOnly} }, []string{"sujet_titulaire_seul bloquant"}, 0},
		{"topic of a project agent", func(c *PreflightContext) { c.Topic = &PreflightTopic{Perimeter: topicProjectAgent} }, []string{"sujet_agent_de_projet attention"}, 0},
		{"topic of the agent", func(c *PreflightContext) { c.Topic, c.FreeTopic = &PreflightTopic{Perimeter: "assistant"}, "x" }, nil, 0},
		{"free topic", func(c *PreflightContext) { c.FreeTopic = "party" }, []string{"sujet_a_cadrer info"}, 1},
		{"mail to somebody else", func(c *PreflightContext) {
			c.Action, c.People = PreflightActionMail, []PreflightPerson{{Name: "Ida", Trust: "sure"}}
		}, []string{"mail_hors_titulaire bloquant"}, 0},
		{"mail to the owner", func(c *PreflightContext) {
			c.Action, c.People = PreflightActionMail, []PreflightPerson{{Name: "Me", IsOwner: true}}
		}, nil, 0},
		{"case never followed up", func(c *PreflightContext) { c.Cases = []PreflightCase{{ID: 3, State: "ouvert", NeverFollowUp: true}} }, []string{"dossier_ne_jamais_relancer attention"}, 0},
		{"the same, closed", func(c *PreflightContext) {
			c.Cases = []PreflightCase{{State: "clos", NeverFollowUp: true}, {State: "abandonne", NeverFollowUp: true}, {State: "ouvert"}} //nolint:misspell // test data in the words the code stores
		}, nil, 0},
		{"one recipient too many", func(c *PreflightContext) { c.ExtraRecipients = []string{"Eve"} }, []string{"destinataires_incoherents bloquant"}, 0},
		{"one recipient missing", func(c *PreflightContext) { c.MissingRecipients = []string{"Lou"} }, []string{"destinataires_incoherents bloquant"}, 0},
		{"trust nobody qualified", person(PreflightPerson{Name: "Ida"}), []string{"confiance_a_qualifier attention"}, 1},
		{"trust to qualify", person(PreflightPerson{Name: "Ida", Trust: "a_qualifier"}), []string{"confiance_a_qualifier attention"}, 1},
		{"uncertain facts", person(PreflightPerson{Name: "Ida", Trust: "sure", UncertainFacts: []string{"a", "b", "c", "d", "e", "f", "g"}}), []string{"faits_non_certains info"}, 0},
		{"style not validated", person(PreflightPerson{Name: "Ida", Trust: "sure", StyleValidation: styleNotValidated}), []string{"style_non_valide attention"}, 1},
		{"style unknown", person(PreflightPerson{Name: "Ida", Trust: "sure", StyleValidation: styleUnknown}), []string{"style_inconnu attention"}, 1},
		{"guarded channel", func(c *PreflightContext) { c.GuardTypes = []string{"membres_exacts"} }, []string{"canal_a_garde info"}, 0},
		{"notes", func(c *PreflightContext) { c.ChannelType = ChannelNotes }, []string{"marque_imposee_notes info"}, 0},
		{"the blocking ones first", func(c *PreflightContext) {
			c.ChannelType, c.AutoSuspended, c.ExtraRecipients, c.Mode.Send = ChannelNotes, true, []string{"Eve"}, SendProposal
		}, []string{"destinataires_incoherents bloquant", "validation_requise attention", "auto_suspendu attention", "marque_imposee_notes info"}, 0},
	} {
		context := quiet
		c.change(&context)
		alerts, questions := PreflightAlerts(context, tr)
		if got := alertNames(alerts); !slices.Equal(got, c.want) || len(questions) != c.questions {
			t.Errorf("%s: alerts %q, questions %q", c.name, got, questions)
		}
		for _, a := range alerts {
			checkSentence(t, c.name, a.Text)
		}
		for _, q := range questions {
			checkSentence(t, c.name, q)
		}
	}
	alerts, _ := PreflightAlerts(PreflightContext{Mode: SendMode{Send: SendProposal, OnOwnerAgreement: "on their word"}}, tr)
	if len(alerts) != 1 || alerts[0].Text != "on their word" {
		t.Errorf("the words of the rule are not told: %+v", alerts)
	}
}
