package core

import (
	"reflect"
	"strings"
	"testing"
)

// companyContext is the context of an owner whose organization owns the domain company.test.
var companyContext = QualificationContext{InternalDomain: "company.test", OwnerName: "Ida Holm"}

// unknownReader is a reader the base only knows by name and address.
func unknownReader(change func(*PersonCard)) PersonCard {
	card := PersonCard{ID: ptr(int64(10)), Slug: "noor-essai", Name: "Noor Essai", Addresses: []string{"noor@partner.test"}, Nature: "humain"}
	if change != nil {
		change(&card)
	}
	return card
}

// knownReader is a reader whose trust and role are both known.
func knownReader(change func(*PersonCard)) PersonCard {
	return unknownReader(func(card *PersonCard) {
		card.Trust, card.Facts = trustMedium, []QualificationFact{{Attribute: "role", Value: "lawyer"}}
		if change != nil {
			change(card)
		}
	})
}

// TestIsPersonQualified covers the two things a reader needs, and every way one of them does not count.
func TestIsPersonQualified(t *testing.T) {
	for _, c := range []struct {
		name string
		card PersonCard
		want bool
	}{
		{"trust and role", knownReader(nil), true},
		{"high trust", knownReader(func(p *PersonCard) { p.Trust = " HAUTE " }), true},
		{"role from the function", knownReader(func(p *PersonCard) { p.Facts, p.Function = nil, "lawyer" }), true},
		{"role from the organization", knownReader(func(p *PersonCard) { p.Facts, p.Organization = nil, "Partner" }), true},
		{"the owner", unknownReader(func(p *PersonCard) { p.IsOwner = true }), true},
		{"a machine", unknownReader(func(p *PersonCard) { p.Nature = natureMachine }), true},
		{"a mailing list", unknownReader(func(p *PersonCard) { p.Nature = "liste" }), true}, //nolint:misspell // stored nature shared with Python
		{"nothing", PersonCard{}, false},
		{"known by name alone", unknownReader(nil), false},
		{"no trust", knownReader(func(p *PersonCard) { p.Trust = "" }), false},
		{"blank trust", knownReader(func(p *PersonCard) { p.Trust = " \t" }), false},
		{"trust still to set", knownReader(func(p *PersonCard) { p.Trust = trustToQualify }), false},
		{"trust still to set, another case", knownReader(func(p *PersonCard) { p.Trust = " A_Qualifier " }), false},
		{"no role", knownReader(func(p *PersonCard) { p.Facts = nil }), false},
		{"another fact", knownReader(func(p *PersonCard) { p.Facts[0].Attribute = "birthday" }), false},
		{"empty role", knownReader(func(p *PersonCard) { p.Facts[0].Value = "" }), false},
		{"nature in another case", unknownReader(func(p *PersonCard) { p.Nature = "Machine" }), false},
	} {
		if got := IsPersonQualified(c.card); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if asked := QualifyPerson(c.card, companyContext, mustTranslator(t, "en")); (asked == nil) != c.want {
			t.Errorf("%s: asked %+v", c.name, asked)
		}
	}
	for _, attribute := range roleAttributes {
		if !IsPersonQualified(knownReader(func(p *PersonCard) { p.Facts[0].Attribute = attribute })) {
			t.Errorf("the fact %q says who someone is", attribute)
		}
	}
}

// TestQualifyPerson compares what is asked with the Python module, clue by clue.
func TestQualifyPerson(t *testing.T) {
	allFields := []string{QualificationFieldRole, QualificationFieldTrust, QualificationFieldTone}
	const trust = `visum person trust noor-essai --level medium --reason "…"`
	expectedFact := func(valeur string) string {
		return `visum person fact noor-essai --attribute owner_link --value "` + valeur + `" --source observed`
	}
	for _, c := range []struct {
		name     string
		card     PersonCard
		ctx      QualificationContext
		missing  []string
		want     QualificationSuggestion
		question string
		commands []string
	}{
		{"external domain", unknownReader(nil), companyContext, allFields,
			QualificationSuggestion{Role: "external contact (partner.test)", Trust: trustMedium, Tone: toneFormal, Clue: "external domain (partner.test)"},
			"Confirm the qualification of Noor Essai (noor@partner.test) — deduced: lien_role=external contact (partner.test), confiance=moyenne, ton=vouvoiement?", //nolint:misspell // field names shared with Python
			[]string{trust, expectedFact("external contact (partner.test)")}},
		{"internal domain", unknownReader(func(p *PersonCard) { p.Addresses = []string{"noor@Company.test"} }), companyContext, allFields,
			QualificationSuggestion{Role: "colleague (company.test)", Trust: trustMedium, Clue: "internal domain (company.test)"},
			"Confirm the qualification of Noor Essai (noor@Company.test) — deduced: lien_role=colleague (company.test), confiance=moyenne?", //nolint:misspell // field names shared with Python
			[]string{trust, expectedFact("colleague (company.test)")}},
		{"internal domain read from the owner's addresses", unknownReader(func(p *PersonCard) { p.Address = "noor@company.test" }),
			QualificationContext{OwnerAddresses: []string{"no address", "ida@gmail.com", "Ida@Company.test"}}, allFields,
			QualificationSuggestion{Role: "colleague (company.test)", Trust: trustMedium, Clue: "internal domain (company.test)"},
			"Confirm the qualification of Noor Essai (noor@company.test) — deduced: lien_role=colleague (company.test), confiance=moyenne?", //nolint:misspell // field names shared with Python
			[]string{trust, expectedFact("colleague (company.test)")}},
		{"same last name", unknownReader(func(p *PersonCard) { p.Name, p.Addresses = "Leo HOLM", []string{"leo@gmail.com"} }), companyContext, allFields,
			QualificationSuggestion{Role: linkFamily, Trust: trustHigh, Tone: toneInformal, Clue: "same last name as the owner"},
			"Confirm the qualification of Leo HOLM (leo@gmail.com) — deduced: lien_role=famille, confiance=haute, ton=tutoiement?", //nolint:misspell // field names shared with Python
			[]string{`visum person trust noor-essai --level high --reason "…"`, expectedFact(linkFamily)}},
		{"personal space", unknownReader(func(p *PersonCard) { p.Addresses = []string{"noor@gmail.com"} }), QualificationContext{SpaceCategory: spaceCategoryPersonal}, allFields,
			QualificationSuggestion{Role: "close / personal contact", Trust: trustMedium, Tone: toneInformal, Clue: "personal space"},
			"Confirm the qualification of Noor Essai (noor@gmail.com) — deduced: lien_role=close / personal contact, confiance=moyenne, ton=tutoiement?", //nolint:misspell // field names shared with Python
			[]string{trust, expectedFact("close / personal contact")}},
		{"no clue", unknownReader(func(p *PersonCard) { p.Addresses = []string{"noor@gmail.com"} }), companyContext, allFields,
			QualificationSuggestion{Trust: trustMedium}, "Confirm the qualification of Noor Essai (noor@gmail.com) — deduced: confiance=moyenne?", //nolint:misspell // field names shared with Python
			[]string{trust, expectedFact("<role or link>")}},
		{"trust known, nothing to suggest", unknownReader(func(p *PersonCard) { p.Addresses, p.Trust = []string{"noor@gmail.com"}, trustHigh }), companyContext,
			[]string{QualificationFieldRole, QualificationFieldTone}, QualificationSuggestion{},
			"Who is Noor Essai (noor@gmail.com): link/role, trust level and expected tone?", []string{expectedFact("<role or link>")}},
		{"role and tone known", unknownReader(func(p *PersonCard) { p.Function, p.StyleValidation = "lawyer", StyleValidationValidated }), companyContext,
			[]string{QualificationFieldTrust}, QualificationSuggestion{Trust: trustMedium, Clue: "external domain (partner.test)"},
			"Confirm the qualification of Noor Essai (noor@partner.test) — deduced: confiance=moyenne?", []string{trust}}, //nolint:misspell // field names shared with Python
	} {
		got := QualifyPerson(c.card, c.ctx, mustTranslator(t, "en"))
		if got == nil {
			t.Errorf("%s: nothing asked", c.name)
			continue
		}
		if !reflect.DeepEqual(got.MissingFields, c.missing) || got.Suggestion != c.want {
			t.Errorf("%s: missing %q, suggested %+v", c.name, got.MissingFields, got.Suggestion)
		}
		if !reflect.DeepEqual(got.Questions, []string{c.question}) || !reflect.DeepEqual(got.NextCommands, c.commands) {
			t.Errorf("%s: questions %q, commands %q", c.name, got.Questions, got.NextCommands)
		}
	}
}

// TestQualifyPersonNames checks how a reader is named when the base knows little.
func TestQualifyPersonNames(t *testing.T) {
	for _, c := range []struct {
		card                   PersonCard
		slug, name, identifier string
	}{
		{PersonCard{}, unknownPersonSlug, unknownPersonSlug, unknownPersonSlug},
		{PersonCard{ID: ptr(int64(7))}, "7", "7", "7"},
		{PersonCard{ID: ptr(int64(0))}, unknownPersonSlug, unknownPersonSlug, unknownPersonSlug},
		{PersonCard{Address: "a@partner.test"}, "a@partner.test", "a@partner.test", "a@partner.test"},
		{PersonCard{ID: ptr(int64(7)), Address: "a@partner.test", Addresses: []string{"b@partner.test"}}, "7", "a@partner.test", "a@partner.test"},
		{PersonCard{Slug: "noor", Addresses: []string{"b@partner.test"}}, "noor", "noor", "b@partner.test"},
	} {
		got := QualifyPerson(c.card, companyContext, mustTranslator(t, "en"))
		if got == nil || got.Slug != c.slug || got.Name != c.name || got.Identifier != c.identifier {
			t.Errorf("QualifyPerson(%+v) = %+v, want %q, %q, %q", c.card, got, c.slug, c.name, c.identifier)
		}
	}
}

// TestEvaluateQualification covers the gate: closed for one unknown reader or one topic to frame, open otherwise.
func TestEvaluateQualification(t *testing.T) {
	tr := mustTranslator(t, "en")
	ctx := companyContext
	ctx.SpaceSlug = "work"
	newTopic := DeclaredTopic{ToFrame: true, FreeText: "  New plan: Q4 / é  "}
	request := EvaluateQualification([]PersonCard{knownReader(nil), unknownReader(nil)}, newTopic, ctx, tr)
	if request == nil || len(request.People) != 1 || request.People[0].Slug != "noor-essai" || request.Valve != QualifyLaterOption {
		t.Fatalf("request = %+v", request)
	}
	want := TopicToFrame{Name: "New plan: Q4 / é", Space: "work", Slug: "new-plan-q4", Scope: "assistant", Question: `Frame the new topic "New plan: Q4 / é" (space work)?`}
	if request.Topic == nil || *request.Topic != want {
		t.Errorf("topic = %+v, want %+v", request.Topic, want)
	}
	if n := len(request.NextCommands); n != 3 || request.NextCommands[2] != `visum topic set new-plan-q4 --caption "New plan: Q4 / é"` {
		t.Errorf("commands = %q", request.NextCommands)
	}
	byDefault := ctx
	byDefault.DefaultTopic = true
	for _, c := range []struct {
		name           string
		readers        []PersonCard
		topic          DeclaredTopic
		ctx            QualificationContext
		people, topics int
	}{
		{"everything known", []PersonCard{knownReader(nil)}, DeclaredTopic{}, ctx, 0, 0},
		{"nobody, no topic", nil, DeclaredTopic{}, ctx, 0, 0},
		{"blank topic", nil, DeclaredTopic{ToFrame: true, FreeText: " \n"}, ctx, 0, 0},
		{"framed topic", nil, DeclaredTopic{FreeText: "New plan"}, ctx, 0, 0},
		{"topic by default", nil, newTopic, byDefault, 0, 0},
		{"topic alone", []PersonCard{knownReader(nil)}, newTopic, ctx, 0, 1},
		{"one unknown among known readers", []PersonCard{knownReader(nil), unknownReader(nil), knownReader(nil)}, DeclaredTopic{}, ctx, 1, 0},
		{"topic by default, unknown reader", []PersonCard{unknownReader(nil)}, newTopic, byDefault, 1, 0},
		{"two unknown readers", []PersonCard{unknownReader(nil), {}}, newTopic, ctx, 2, 1},
	} {
		request := EvaluateQualification(c.readers, c.topic, c.ctx, tr)
		refusal := QualificationRefusal(request, tr)
		if c.people+c.topics == 0 {
			if request != nil || refusal != nil {
				t.Errorf("%s: %+v, %+v, want the gate open", c.name, request, refusal)
			}
			continue
		}
		if request == nil || len(request.People) != c.people || (request.Topic != nil) != (c.topics == 1) {
			t.Errorf("%s: %+v", c.name, request)
			continue
		}
		if refusal == nil || refusal.Code != CodeQualificationRequired || ExitCode(refusal.Code) != 3 || refusal.Rule == "" {
			t.Errorf("%s: refusal %+v", c.name, refusal)
			continue
		}
		if strings.Contains(refusal.Reason, "contact(s)") != (c.people > 0) || strings.Contains(refusal.Reason, "new topic") != (c.topics > 0) {
			t.Errorf("%s: reason %q", c.name, refusal.Reason)
		}
	}
}

func TestTopicSlug(t *testing.T) {
	for text, want := range map[string]string{
		"***":      unknownTopicSlug,
		"Straße 5": "strasse-5",
		"A very long topic name that goes on and on and on for ever": "a-very-long-topic-name-that-goes-on-and-",
	} {
		topic := frameTopic(DeclaredTopic{ToFrame: true, FreeText: text}, QualificationContext{}, mustTranslator(t, "en"))
		if topic == nil || topic.Slug != want || topic.Space != unknownSpaceSlug {
			t.Errorf("topic %q = %+v, want the slug %q", text, topic, want)
		}
	}
}
