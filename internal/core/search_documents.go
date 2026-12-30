package core

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Internal table names shared with Python: translated at the command boundary.
var SearchTypes = []string{"message", "personne", "sujet", "dossier", "rule", "note", "evenement", "journal", "proposition"} //nolint:misspell // internal table names, shared with Python

var SearchQueryTypes = SearchTypes

type IndexedDocument struct {
	Table  string `json:"table"`
	ID     int64  `json:"id"`
	Text   string `json:"text"`
	Hash   string `json:"hash"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Source string `json:"source"`
}

func capSearchText(text string, limit int) string {
	cleaned := CleanSearchText(text)
	if countSearchRunes(cleaned) <= limit {
		return cleaned
	}
	return strings.TrimRightFunc(searchRunesPrefix(cleaned, limit), func(r rune) bool { return r == ' ' })
}

// False when the head is too short to index: nothing is indexed.
func NewIndexedDocument(table string, id int64, pieces []string, maxChars int, title, body string) (IndexedDocument, bool) {
	text, ok := indexedHead(pieces, maxChars)
	if !ok {
		return IndexedDocument{}, false
	}
	cleanTitle := CleanSearchText(title)
	return IndexedDocument{
		Table:  table,
		ID:     id,
		Text:   text,
		Hash:   HashSearchText(text),
		Title:  cleanTitle,
		Body:   body,
		Source: HashSearchText(fmt.Sprintf("%d\n%s\n%s", PassageVersion, cleanTitle, body)),
	}, true
}

func indexedHead(pieces []string, maxChars int) (string, bool) {
	kept := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if cleaned := CleanSearchText(piece); cleaned != "" {
			kept = append(kept, cleaned)
		}
	}
	text := truncateCleanText(strings.Join(kept, " "), maxChars)
	return text, UsefulSearchChars(text) >= MinUsefulSearchChars
}

func MessageHead(subject, bodyText string) (string, bool) {
	return indexedHead(messageHeadPieces(subject, StripBanner(bodyText)), MaxSearchChars)
}

func messageHeadPieces(subject, body string) []string {
	return []string{subject, searchRunesPrefix(body, 3*MaxSearchChars)}
}

// The sender never enters the text (privacy): it lives in the result metadata.
func MessageDocument(id int64, subject, bodyText string) (IndexedDocument, bool) {
	body := StripBanner(bodyText)
	return NewIndexedDocument("message", id, messageHeadPieces(subject, body), MaxSearchChars, subject, body)
}

func TopicDocument(id int64, label, keywords string) (IndexedDocument, bool) {
	return NewIndexedDocument("sujet", id, []string{label, keywords}, MaxSearchChars, "", "")
}

func CaseDocument(id int64, title, topicLabel string) (IndexedDocument, bool) {
	return NewIndexedDocument("dossier", id, []string{title, topicLabel}, MaxSearchChars, "", "")
}

func RuleDocument(id int64, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("rule", id, []string{text}, MaxSearchChars, "", text)
}

func NoteDocument(id int64, piece, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("note", id, []string{piece, text}, MaxSearchChars, piece, text)
}

func LogDocument(id int64, title, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("journal", id, []string{title, text}, MaxSearchChars, title, text)
}

func ProposalDocument(id int64, recipients, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("proposition", id, []string{recipients, text}, MaxSearchChars, recipients, text)
}

func EventDocument(id int64, subject, organizerName string) (IndexedDocument, bool) {
	return NewIndexedDocument("evenement", id, []string{subject, organizerName}, MaxSearchChars, "", "")
}

var relationGloss = map[string][2]string{ //nolint:misspell // relation words in the indexed text, shared with Python
	"parent_de":  {"parent (père, mère, famille) de", "enfant (famille) de"}, //nolint:misspell // relation words, shared with Python
	"manager_de": {"manager de", "managé par"},                               //nolint:misspell // relation words, shared with Python
}

func RelationText(relationType, otherName string, outgoing bool) string {
	label := strings.ReplaceAll(relationType, "_", " ")
	if gloss, ok := relationGloss[relationType]; ok {
		if outgoing {
			label = gloss[0]
		} else {
			label = gloss[1]
		}
	}
	return label + " " + otherName
}

type PersonFact struct {
	Attribute string
	Value     string
}

type PersonSubject struct {
	Text  string
	Label string
	Slug  string
	Role  string
}

type PersonDocumentInput struct {
	ID           int64
	Name         string
	Nature       string
	Aliases      []string
	Function     string
	Organisation string
	Facts        []PersonFact
	Subjects     []PersonSubject
	Notes        []string
	Relations    []string
	Groups       []string
	Cases        []string
	Confidence   string
}

var personFactOrder = []string{"relation", "resume", "contexte", "role", "consigne", "regles_assistant", "ton", "style_ton", "style_tutoiement"} //nolint:misspell // stored attribute names, shared with Python

var personIdentityFacts = map[string]bool{ //nolint:misspell // stored attribute names, shared with Python
	"fonction": true, "organisation": true, "entite": true, "lien_titulaire": true, //nolint:misspell // stored attribute names, shared with Python
}

// Section caps, in code points.
const (
	personIdentityCap    = 420
	personFactsCap       = 820
	personSubjectsCap    = 300
	personNotesCap       = 300
	personRelationsCap   = 260
	personGroupsCap      = 100
	personCasesCap       = 200
	personSectionItemCap = 300
)

func personSubjectText(subject PersonSubject) string {
	if subject.Text != "" {
		return subject.Text
	}
	base := subject.Label
	if base == "" {
		base = subject.Slug
	}
	if subject.Slug != "" && subject.Label != "" {
		base += " [" + subject.Slug + "]"
	}
	if subject.Role != "" {
		base += ", rôle " + subject.Role //nolint:misspell // word of the indexed text, shared with Python
	}
	return base
}

// "" when no item stands.
func personSection(label string, items []string, capChars int) string {
	kept := make([]string, 0, len(items))
	for _, item := range items {
		if cleaned := CleanSearchText(item); cleaned != "" {
			kept = append(kept, capSearchText(cleaned, personSectionItemCap))
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return capSearchText(label+" : "+strings.Join(kept, " ; ")+".", capChars)
}

func PersonDocument(input PersonDocumentInput) (IndexedDocument, bool) {
	facts, first := usablePersonFacts(input.Facts)
	identity := personCleanJoin(personIdentity(input, first))
	rest := orderedPersonFacts(facts)
	factLines := make([]string, len(rest))
	for i, fact := range rest {
		factLines[i] = strings.ReplaceAll(fact.Attribute, "_", " ") + " : " + fact.Value
	}
	subjectTexts := make([]string, len(input.Subjects))
	for i, subject := range input.Subjects {
		subjectTexts[i] = personSubjectText(subject)
	}
	sections := personSections(input, identity, factLines, subjectTexts)
	body := personBody(identity, factLines, input.Relations, subjectTexts)
	return NewIndexedDocument("personne", input.ID, sections, MaxPersonDocumentChars,
		input.Name, body)
}

func usablePersonFacts(all []PersonFact) ([]PersonFact, map[string]string) {
	facts := make([]PersonFact, 0, len(all))
	first := map[string]string{}
	for _, fact := range all {
		if fact.Value == "" || CleanSearchText(fact.Value) == "" {
			continue
		}
		facts = append(facts, fact)
		if _, seen := first[fact.Attribute]; !seen {
			first[fact.Attribute] = fact.Value
		}
	}
	return facts, first
}

func personIdentity(input PersonDocumentInput, first map[string]string) []string {
	identity := []string{input.Name}
	if input.Nature != "" && input.Nature != "humain" { //nolint:misspell // stored kind value, shared with Python
		identity = append(identity, "nature "+input.Nature)
	}
	aliases := make([]string, 0, len(input.Aliases))
	for _, alias := range input.Aliases {
		if alias != "" && alias != input.Name {
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) > 0 {
		identity = append(identity, "alias : "+strings.Join(aliases, ", "))
	}
	if first["lien_titulaire"] != "" { //nolint:misspell // stored attribute name, shared with Python
		identity = append(identity, first["lien_titulaire"])
	}
	function := input.Function
	if function == "" {
		function = first["fonction"] //nolint:misspell // stored attribute name, shared with Python
	}
	organization := input.Organisation
	if organization == "" {
		organization = first["organisation"] //nolint:misspell // stored attribute name, shared with Python
	}
	identity = append(identity, function, organization)
	if first["entite"] != "" { //nolint:misspell // stored attribute name, shared with Python
		identity = append(identity, "entité "+first["entite"]) //nolint:misspell // word of the indexed text, shared with Python
	}
	return identity
}

func personFactRank(attribute string) int {
	for i, known := range personFactOrder {
		if known == attribute {
			return i
		}
	}
	return len(personFactOrder)
}

func orderedPersonFacts(facts []PersonFact) []PersonFact {
	rest := make([]PersonFact, 0, len(facts))
	for _, fact := range facts {
		if !personIdentityFacts[fact.Attribute] {
			rest = append(rest, fact)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool {
		return personFactRank(rest[i].Attribute) < personFactRank(rest[j].Attribute)
	})
	return rest
}

func personCleanJoin(parts []string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if cleaned := CleanSearchText(part); cleaned != "" {
			kept = append(kept, cleaned)
		}
	}
	return strings.Join(kept, " · ")
}

func personSections(input PersonDocumentInput, identity string, factLines, subjectTexts []string) []string {
	confidence := ""
	if input.Confidence != "" {
		confidence = "confiance " + input.Confidence //nolint:misspell // word of the indexed text, shared with Python
	}
	return []string{
		capSearchText(identity, personIdentityCap) + ".",
		personSection("faits", factLines, personFactsCap),        //nolint:misspell // word of the indexed text, shared with Python
		personSection("sujets", subjectTexts, personSubjectsCap), //nolint:misspell // word of the indexed text, shared with Python
		personSection("notes", input.Notes, personNotesCap),
		personSection("relations", input.Relations, personRelationsCap),
		personSection("groupes", input.Groups, personGroupsCap),        //nolint:misspell // word of the indexed text, shared with Python
		personSection("dossiers ouverts", input.Cases, personCasesCap), //nolint:misspell // words of the indexed text, shared with Python
		confidence,
	}
}

func personBody(identity string, factLines, relations, subjectTexts []string) string {
	longParts := []string{identity}
	longParts = append(longParts, factLines...)
	longParts = append(longParts, relations...)
	longParts = append(longParts, subjectTexts...)
	longs := make([]string, 0, len(longParts))
	for _, part := range longParts {
		if part != "" {
			longs = append(longs, part)
		}
	}
	return strings.Join(longs, "\n\n")
}

// Empty when the head says it all.
func PassageTexts(doc IndexedDocument) []string {
	if doc.Body == "" {
		return []string{}
	}
	passages := SplitPassages(doc.Body)
	if len(passages) < 2 && countSearchRunes(CleanSearchText(doc.Body)) <= MaxSearchChars {
		return []string{}
	}
	out := []string{}
	for _, passage := range passages {
		if UsefulSearchChars(passage) >= MinUsefulSearchChars {
			out = append(out, passage)
		}
	}
	return out
}

func PassageText(title, passage string) string {
	if title != "" {
		return title + ". " + passage
	}
	return passage
}

func FullDocumentText(doc IndexedDocument) string {
	parts := make([]string, 0, 2)
	if doc.Title != "" {
		parts = append(parts, doc.Title)
	}
	if doc.Body != "" {
		parts = append(parts, doc.Body)
	}
	if len(parts) == 0 {
		return doc.Text
	}
	return strings.Join(parts, " ")
}

type ProposalVersion struct {
	ID        int64
	ChannelID int64
	MessageID *int64
	Text      string
	Sent      bool
}

func sameProposalWords(a, b map[string]bool) bool {
	union := len(a)
	common := 0
	for word := range a {
		if b[word] {
			common++
		} else {
			union++
		}
	}
	for word := range b {
		if _, seen := a[word]; !seen {
			union++
		}
	}
	return union > 0 && 2*common >= union
}

func LatestProposalVersions(proposals []ProposalVersion) []ProposalVersion {
	sorted := append([]ProposalVersion(nil), proposals...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	type group struct {
		kept  ProposalVersion
		words map[string]bool
	}
	groups := []group{}
	for _, proposal := range sorted {
		words := map[string]bool{}
		for _, token := range searchWordTokens(strings.ToLower(proposal.Text)) {
			words[token] = true
		}
		replaced := false
		for gi := len(groups) - 1; gi >= 0; gi-- {
			current := groups[gi].kept
			if !current.Sent && current.ChannelID == proposal.ChannelID &&
				((proposal.MessageID != nil && current.MessageID != nil && *proposal.MessageID == *current.MessageID) ||
					sameProposalWords(words, groups[gi].words)) {
				groups[gi] = group{kept: proposal, words: words}
				replaced = true
				break
			}
		}
		if !replaced {
			groups = append(groups, group{kept: proposal, words: words})
		}
	}
	out := make([]ProposalVersion, len(groups))
	for i, held := range groups {
		out[i] = held.kept
	}
	return out
}

type IndexingState string

const (
	IndexingNew       IndexingState = "new"
	IndexingModified  IndexingState = "modified"
	IndexingUnchanged IndexingState = "unchanged"
)

func IndexingDecision(existingHash string, hasExisting bool, newHash string) IndexingState {
	if !hasExisting {
		return IndexingNew
	}
	if existingHash == newHash {
		return IndexingUnchanged
	}
	return IndexingModified
}

type IndexingCounts struct {
	New       int
	Modified  int
	Unchanged int
}

func IndexingPlan(documents []IndexedDocument, existing map[SearchKey]string) ([]IndexedDocument, IndexingCounts, []SearchKey) {
	modified := []IndexedDocument{}
	fresh := []IndexedDocument{}
	var counts IndexingCounts
	seen := map[SearchKey]bool{}
	for _, doc := range documents {
		key := SearchKey{Table: doc.Table, ID: doc.ID}
		seen[key] = true
		existingHash, has := existing[key]
		switch IndexingDecision(existingHash, has, doc.Hash) {
		case IndexingNew:
			counts.New++
			fresh = append(fresh, doc)
		case IndexingModified:
			counts.Modified++
			modified = append(modified, doc)
		case IndexingUnchanged:
			counts.Unchanged++
		}
	}
	orphans := []SearchKey{}
	for key := range existing {
		if !seen[key] {
			orphans = append(orphans, key)
		}
	}
	sort.Slice(orphans, func(i, j int) bool {
		if orphans[i].Table != orphans[j].Table {
			return orphans[i].Table < orphans[j].Table
		}
		return orphans[i].ID < orphans[j].ID
	})
	return append(modified, fresh...), counts, orphans
}

// A size below 1 counts as 1.
func ChunkSlice[T any](items []T, size int) [][]T {
	if size < 1 {
		size = 1
	}
	out := [][]T{}
	for i := 0; i < len(items); i += size {
		end := i + size
		if end > len(items) {
			end = len(items)
		}
		out = append(out, items[i:end])
	}
	return out
}

// Seconds still usable; a nil limit is unbounded.
func RemainingBudget(limitSeconds *float64, elapsedSeconds float64) float64 {
	if limitSeconds == nil {
		return math.Inf(1)
	}
	remaining := *limitSeconds - elapsedSeconds
	if remaining < 0 {
		return 0
	}
	return remaining
}

func PassBudget(inWindow bool, capSeconds, remainingSeconds float64) float64 {
	base := capSeconds
	if !inWindow {
		base = capSeconds / 4
	}
	budget := base
	if remainingSeconds < budget {
		budget = remainingSeconds
	}
	if budget < 0 {
		return 0
	}
	return budget
}
