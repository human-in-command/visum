// Pure; nothing is settled here. Doubt asks: an empty trust, an empty fact, or a trust still to qualify counts as unknown.

package core

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	QualificationFieldRole  = "lien_role" //nolint:misspell // field name shared with Python
	QualificationFieldTrust = "confiance" //nolint:misspell // field name shared with Python
	QualificationFieldTone  = "ton"       //nolint:misspell // field name shared with Python

	QualifyLaterOption = "--qualify-later"

	trustToQualify        = "a_qualifier" //nolint:misspell // stored trust value shared with Python
	trustMedium           = "moyenne"     //nolint:misspell // stored trust value shared with Python
	trustHigh             = "haute"       //nolint:misspell // stored trust value shared with Python
	linkFamily            = "famille"     //nolint:misspell // suggested value shared with Python
	toneInformal          = "tutoiement"  //nolint:misspell // suggested value shared with Python
	toneFormal            = "vouvoiement" //nolint:misspell // suggested value shared with Python
	spaceCategoryPersonal = "perso"       //nolint:misspell // stored space category shared with Python
	unknownPersonSlug     = "inconnu"     //nolint:misspell // fallback slug shared with Python
	unknownTopicSlug      = "sujet"       //nolint:misspell // fallback slug shared with Python
	unknownSpaceSlug      = "defaut"      //nolint:misspell // fallback slug shared with Python
	topicSlugChars        = 40
)

var publicMailDomains = wordSet(
	"gmail.com googlemail.com outlook.com outlook.fr hotmail.com hotmail.fr live.com live.fr yahoo.com yahoo.fr",
	"icloud.com me.com proton.me protonmail.com orange.fr wanadoo.fr free.fr sfr.fr laposte.net gmx.com",
)

var roleAttributes = []string{"lien_titulaire", "role", "fonction", "relation", "organisation"} //nolint:misspell // stored attributes shared with Python

var ignoredNatures = []string{natureMachine, "liste"} //nolint:misspell // stored natures shared with Python

var (
	nameWordPattern  = regexp.MustCompile(`[A-Za-zÀ-ÖØ-öø-ÿ]{3,}`)
	topicSlugPattern = regexp.MustCompile(`[^a-z0-9]+`)
)

// An empty value is no fact.
type QualificationFact struct {
	Attribute string
	Value     string
}

type PersonCard struct {
	ID              *int64
	Slug            string
	Name            string
	Address         string
	Addresses       []string
	IsOwner         bool
	Nature          string
	Trust           string
	Function        string
	Organization    string
	Facts           []QualificationFact
	StyleValidation string
}

type QualificationContext struct {
	OwnerAddresses []string
	InternalDomain string // "" to read it from the owner's addresses
	OwnerName      string
	SpaceCategory  string
	SpaceSlug      string
	DefaultTopic   bool
}

// "" suggests nothing.
type QualificationSuggestion struct {
	Role  string
	Trust string
	Tone  string
	Clue  string
}

type PersonToQualify struct {
	Slug          string
	PersonID      *int64
	Name          string
	Identifier    string
	MissingFields []string
	Suggestion    QualificationSuggestion
	Questions     []string
	NextCommands  []string
}

type TopicToFrame struct {
	Name     string
	Space    string
	Slug     string
	Scope    string
	Question string
}

type QualificationRequest struct {
	People       []PersonToQualify
	Topic        *TopicToFrame
	NextCommands []string
	Valve        string
}

type DeclaredTopic struct {
	ToFrame  bool
	FreeText string
}

// "" for a single word.
func familyName(name string) string {
	words := nameWordPattern.FindAllString(name, -1)
	if len(words) < 2 {
		return ""
	}
	return foldCase(words[len(words)-1])
}

// "" when it has none.
func mailDomain(address string) string {
	lower := lowerText(strings.TrimFunc(address, searchSpace))
	at := strings.LastIndex(lower, "@")
	if at < 0 {
		return ""
	}
	return lower[at+1:]
}

func roleKnown(card PersonCard) bool {
	if card.Function != "" || card.Organization != "" {
		return true
	}
	for _, fact := range card.Facts {
		if fact.Value != "" && containsString(roleAttributes, fact.Attribute) {
			return true
		}
	}
	return false
}

// The trust still to qualify does not count as set.
func trustKnown(card PersonCard) bool {
	trust := lowerText(strings.TrimFunc(card.Trust, searchSpace))
	return trust != "" && trust != trustToQualify
}

// The owner, a machine and a mailing list never need one.
func IsPersonQualified(card PersonCard) bool {
	if card.IsOwner || containsString(ignoredNatures, card.Nature) {
		return true
	}
	return trustKnown(card) && roleKnown(card)
}

func internalDomain(ctx QualificationContext) string {
	if domain := lowerText(strings.TrimFunc(ctx.InternalDomain, searchSpace)); domain != "" {
		return domain
	}
	for _, address := range ctx.OwnerAddresses {
		if domain := mailDomain(address); domain != "" && !publicMailDomains[domain] {
			return domain
		}
	}
	return ""
}

func suggestQualification(name, identifier string, ctx QualificationContext, tr *Translator) QualificationSuggestion {
	family, domain := familyName(name), mailDomain(identifier)
	switch {
	case family != "" && family == familyName(ctx.OwnerName):
		return QualificationSuggestion{Role: linkFamily, Trust: trustHigh, Tone: toneInformal,
			Clue: tr.T("msg.qualification.same_last_name")}
	case domain != "" && domain == internalDomain(ctx):
		return QualificationSuggestion{Role: tr.T("msg.qualification.colleague", StringParam("domaine", domain)), //nolint:misspell // catalogue parameter shared with Python
			Trust: trustMedium, Clue: tr.T("msg.qualification.internal_domain", StringParam("domaine", domain))} //nolint:misspell // catalogue parameter shared with Python
	case domain != "" && !publicMailDomains[domain]:
		return QualificationSuggestion{Role: tr.T("msg.qualification.external_contact", StringParam("domaine", domain)), //nolint:misspell // catalogue parameter shared with Python
			Trust: trustMedium, Tone: toneFormal, Clue: tr.T("msg.qualification.external_domain", StringParam("domaine", domain))} //nolint:misspell // catalogue parameter shared with Python
	case ctx.SpaceCategory == spaceCategoryPersonal:
		return QualificationSuggestion{Role: tr.T("msg.qualification.personal_contact"), Trust: trustMedium,
			Tone: toneInformal, Clue: tr.T("msg.qualification.personal_space")}
	}
	return QualificationSuggestion{Trust: trustMedium}
}

func firstText(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}
	return ""
}

// nil when the reader is qualified.
func QualifyPerson(card PersonCard, ctx QualificationContext, tr *Translator) *PersonToQualify {
	if IsPersonQualified(card) {
		return nil
	}
	id := ""
	if card.ID != nil && *card.ID != 0 {
		id = strconv.FormatInt(*card.ID, 10)
	}
	slug := firstText(card.Slug, id, card.Address, unknownPersonSlug)
	name := firstText(card.Name, card.Address, slug)
	identifier := card.Address
	if identifier == "" && len(card.Addresses) > 0 {
		identifier = card.Addresses[0]
	}
	identifier = firstText(identifier, slug)

	suggested := suggestQualification(name, identifier, ctx, tr)
	kept := QualificationSuggestion{Clue: suggested.Clue}
	missing, deduced := []string{}, []string{}
	ask := func(field, value string, into *string) {
		missing = append(missing, field)
		*into = value
		if value != "" {
			deduced = append(deduced, deducedWords(field, value, tr))
		}
	}
	if !roleKnown(card) {
		ask(QualificationFieldRole, suggested.Role, &kept.Role)
	}
	if !trustKnown(card) {
		ask(QualificationFieldTrust, suggested.Trust, &kept.Trust)
	}
	if card.StyleValidation != StyleValidationValidated {
		ask(QualificationFieldTone, suggested.Tone, &kept.Tone)
	}

	question := tr.T("msg.qualification.who_question", StringParam("nom", name), StringParam("identifiant", identifier)) //nolint:misspell // catalogue parameters shared with Python
	if len(deduced) > 0 {
		question = tr.T("msg.qualification.confirm_question", StringParam("nom", name), StringParam("identifiant", identifier), //nolint:misspell // catalogue parameters shared with Python
			StringParam("deduit", strings.Join(deduced, ", "))) //nolint:misspell // catalogue parameter shared with Python
	}
	commands := []string{}
	if containsString(missing, QualificationFieldTrust) {
		commands = append(commands, trustCommand(slug, kept.Trust, tr))
	}
	if containsString(missing, QualificationFieldRole) {
		role := kept.Role
		if tr.Language() == LangEnglish {
			role = PublicQualificationWord(role)
		}
		commands = append(commands, factCommand(slug, role, tr))
	}
	return &PersonToQualify{Slug: slug, PersonID: cloneInt64Ptr(card.ID), Name: name, Identifier: identifier,
		MissingFields: missing, Suggestion: kept, Questions: []string{question}, NextCommands: commands}
}

func deducedWords(field, value string, tr *Translator) string {
	if tr.Language() != LangEnglish {
		return field + "=" + value
	}
	if value == toneFormal || value == toneInformal || value == linkFamily {
		value = PublicQualificationWord(value)
	}
	return PublicQualificationWord(field) + "=" + tr.Name(CategoryValues, value)
}

func trustCommand(slug, level string, tr *Translator) string {
	return tr.M("msg.qualification.cmd_trust", StringParam("slug", slug), StringParam("niveau", tr.Name(CategoryValues, level))) //nolint:misspell // catalogue parameter shared with Python
}

// A placeholder stands in when no role is suggested.
func factCommand(slug, role string, tr *Translator) string {
	if role == "" {
		role = tr.T("msg.qualification.role_placeholder")
	}
	return tr.M("msg.qualification.cmd_fact", StringParam("slug", slug), StringParam("valeur", role)) //nolint:misspell // catalogue parameter shared with Python
}

func topicCommand(slug, caption string, tr *Translator) string {
	return tr.M("msg.qualification.cmd_topic_add", StringParam("slug", slug), StringParam("libelle", caption)) //nolint:misspell // catalogue parameter shared with Python
}

// nil when there is nothing to frame.
func frameTopic(topic DeclaredTopic, ctx QualificationContext, tr *Translator) *TopicToFrame {
	caption := strings.TrimFunc(topic.FreeText, searchSpace)
	if ctx.DefaultTopic || !topic.ToFrame || caption == "" {
		return nil
	}
	slug := searchRunesPrefix(strings.Trim(topicSlugPattern.ReplaceAllLiteralString(foldCase(caption), "-"), "-"), topicSlugChars)
	space := firstText(ctx.SpaceSlug, unknownSpaceSlug)
	return &TopicToFrame{Name: caption, Space: space, Slug: firstText(slug, unknownTopicSlug), Scope: "assistant",
		Question: tr.T("msg.qualification.frame_topic_question", StringParam("libelle", caption), StringParam("espace", space))} //nolint:misspell // catalogue parameters shared with Python
}

// nil when every reader is qualified and the topic is framed.
func EvaluateQualification(readers []PersonCard, topic DeclaredTopic, ctx QualificationContext, tr *Translator) *QualificationRequest {
	request := &QualificationRequest{People: []PersonToQualify{}, NextCommands: []string{}, Valve: QualifyLaterOption}
	for _, card := range readers {
		if person := QualifyPerson(card, ctx, tr); person != nil {
			request.People = append(request.People, *person)
			request.NextCommands = append(request.NextCommands, person.NextCommands...)
		}
	}
	if request.Topic = frameTopic(topic, ctx, tr); request.Topic != nil {
		request.NextCommands = append(request.NextCommands, topicCommand(request.Topic.Slug, request.Topic.Name, tr))
	}
	if len(request.People) == 0 && request.Topic == nil {
		return nil
	}
	return request
}

// nil for no request, the only way through.
func QualificationRefusal(request *QualificationRequest, tr *Translator) *Refusal {
	if request == nil {
		return nil
	}
	what := []string{}
	if n := len(request.People); n > 0 {
		what = append(what, tr.T("msg.services_preflight.n_contacts", IntParam("n", int64(n))))
	}
	if request.Topic != nil {
		what = append(what, tr.T("msg.services_preflight.new_topic"))
	}
	return &Refusal{Code: CodeQualificationRequired,
		Reason: tr.T("msg.services_preflight.qualification_required", StringParam("quoi", strings.Join(what, " + "))), //nolint:misspell // catalogue parameter shared with Python
		Rule:   tr.T("msg.services_preflight.rule_qualification")}
}
