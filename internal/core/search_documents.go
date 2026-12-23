// The documents the search indexes (ported from `document` and the `doc_*` builders, the indexing plan and
// the latest proposal versions of `assistant/noyau/recherche.py`): the head text that earns its own vector,
// the whole body the passages are cut from, the hash that says whether a text changed, and the source hash
// that says whether its passages must be made again. Pure: the rows a document is built from are passed
// in as values, no database is read here.

package core

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// SearchTypes are the searchable object tables, in the reference order (`TYPES`): internal table names
// shared with Python, translated at the command boundary.
var SearchTypes = []string{"message", "personne", "sujet", "dossier", "rule", "note", "evenement", "journal", "proposition"} //nolint:misspell // internal table names, shared with Python

// SearchQueryTypes are the tables a query may ask for (`TYPES_REQUETE` of the reference).
var SearchQueryTypes = SearchTypes

// IndexedDocument is one searchable object built for the index (`document`): Table and ID name the object,
// Text is its head, Hash the identity of the head, Title what stands before each passage, Body the whole
// text the passages are cut from, and Source the identity of the body as the passages were made from it.
type IndexedDocument struct {
	Table  string `json:"table"`
	ID     int64  `json:"id"`
	Text   string `json:"text"`
	Hash   string `json:"hash"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Source string `json:"source"`
}

// capSearchText cleans a text and cuts it at limit code points, as the section caps of a person document
// do (`_cap`).
func capSearchText(text string, limit int) string {
	cleaned := CleanSearchText(text)
	if countSearchRunes(cleaned) <= limit {
		return cleaned
	}
	return strings.TrimRightFunc(searchRunesPrefix(cleaned, limit), func(r rune) bool { return r == ' ' })
}

// NewIndexedDocument builds one document from its pieces (`document`): the head is the cleaned pieces
// joined and truncated at maxChars; false when the head holds fewer than MinUsefulSearchChars useful
// characters, so nothing is indexed.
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

// indexedHead is the head of a document; false when it holds too little to be indexed.
func indexedHead(pieces []string, maxChars int) (string, bool) {
	kept := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if cleaned := CleanSearchText(piece); cleaned != "" {
			kept = append(kept, cleaned)
		}
	}
	text := TruncateSearchText(strings.Join(kept, " "), maxChars)
	return text, UsefulSearchChars(text) >= MinUsefulSearchChars
}

// MessageHead is the head of a message document alone, for a count that reads no passage.
func MessageHead(subject, bodyText string) (string, bool) {
	return indexedHead(messageHeadPieces(subject, StripBanner(bodyText)), MaxSearchChars)
}

// messageHeadPieces are what the head of a message is made of, body already without its banner.
func messageHeadPieces(subject, body string) []string {
	return []string{subject, searchRunesPrefix(body, 3*MaxSearchChars)}
}

// MessageDocument builds the document of a message (`doc_message`): subject and the beginning of the body
// as the head, the whole cleaned body with its banner removed as the source of the passages. The sender
// never enters the text: it lives in the result metadata.
func MessageDocument(id int64, subject, bodyText string) (IndexedDocument, bool) {
	body := StripBanner(bodyText)
	return NewIndexedDocument("message", id, messageHeadPieces(subject, body), MaxSearchChars, subject, body)
}

// TopicDocument builds the document of a topic (`doc_sujet`).
func TopicDocument(id int64, label, keywords string) (IndexedDocument, bool) {
	return NewIndexedDocument("sujet", id, []string{label, keywords}, MaxSearchChars, "", "")
}

// CaseDocument builds the document of a case (`doc_dossier`).
func CaseDocument(id int64, title, topicLabel string) (IndexedDocument, bool) {
	return NewIndexedDocument("dossier", id, []string{title, topicLabel}, MaxSearchChars, "", "")
}

// RuleDocument builds the document of a rule (`doc_rule`): its text is both head and body.
func RuleDocument(id int64, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("rule", id, []string{text}, MaxSearchChars, "", text)
}

// NoteDocument builds the document of a note (`doc_note`).
func NoteDocument(id int64, piece, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("note", id, []string{piece, text}, MaxSearchChars, piece, text)
}

// LogDocument builds the document of a log entry (`doc_journal`).
func LogDocument(id int64, title, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("journal", id, []string{title, text}, MaxSearchChars, title, text)
}

// ProposalDocument builds the document of a proposal (`doc_proposition`): what was proposed to whom.
func ProposalDocument(id int64, recipients, text string) (IndexedDocument, bool) {
	return NewIndexedDocument("proposition", id, []string{recipients, text}, MaxSearchChars, recipients, text)
}

// EventDocument builds the document of an event (`doc_evenement`).
func EventDocument(id int64, subject, organizerName string) (IndexedDocument, bool) {
	return NewIndexedDocument("evenement", id, []string{subject, organizerName}, MaxSearchChars, "", "")
}

// relationGloss is the natural-language gloss of a relation type, outgoing first (`GLOSE_RELATION`): the
// French the indexed text carries, shared with Python.
var relationGloss = map[string][2]string{ //nolint:misspell // relation words in the indexed text, shared with Python
	"parent_de":  {"parent (père, mère, famille) de", "enfant (famille) de"}, //nolint:misspell // relation words, shared with Python
	"manager_de": {"manager de", "managé par"},                               //nolint:misspell // relation words, shared with Python
}

// RelationText is a relation in natural language (`texte_relation`): outgoing reads the person as the
// subject of the type, incoming the other way.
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

// PersonFact is one current fact of a person: its attribute and its value, as stored.
type PersonFact struct {
	Attribute string
	Value     string
}

// PersonSubject is one topic of a person for its document (`texte_sujet_personne`): either its ready text,
// or a label with an optional slug and role.
type PersonSubject struct {
	Text  string
	Label string
	Slug  string
	Role  string
}

// PersonDocumentInput holds everything the document of a person is built from (`doc_personne`): identity,
// current facts, topics, notes, relations, groups, open cases and the trust level.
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

// personFactOrder is the priority of the fact attributes in a person document (`ORDRE_FAITS`): the ones
// that say how to speak to the person first, the rest after, in their given order.
var personFactOrder = []string{"relation", "resume", "contexte", "role", "consigne", "regles_assistant", "ton", "style_ton", "style_tutoiement"} //nolint:misspell // stored attribute names, shared with Python

// personIdentityFacts are the facts that belong to the identity section, not to the facts.
var personIdentityFacts = map[string]bool{ //nolint:misspell // stored attribute names, shared with Python
	"fonction": true, "organisation": true, "entite": true, "lien_titulaire": true, //nolint:misspell // stored attribute names, shared with Python
}

// The section caps of a person document, in code points (`CAP_SECTION`): a talkative section does not
// chase the following ones out; the end of the text is cut at the document limit.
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

// personSubjectText renders one topic of a person (`texte_sujet_personne`).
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

// personSection is one labeled section of a person document (`_liste`): cleaned items capped, joined,
// under their label and the section cap; "" when nothing stands.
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

// PersonDocument builds the one document of a person (`doc_personne`): identity first (name, kind, aliases,
// link to the owner, function, organization, entity), then every current fact, its topics with their role,
// its current notes, its relations with the other name, its groups, its open cases, and the trust level.
// Every section is capped and the whole head bounded, so the least important stands last; any change
// changes the text, therefore the hash.
func PersonDocument(input PersonDocumentInput) (IndexedDocument, bool) {
	facts := make([]PersonFact, 0, len(input.Facts))
	first := map[string]string{}
	for _, fact := range input.Facts {
		if fact.Value == "" || CleanSearchText(fact.Value) == "" {
			continue
		}
		facts = append(facts, fact)
		if _, seen := first[fact.Attribute]; !seen {
			first[fact.Attribute] = fact.Value
		}
	}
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
	rest := make([]PersonFact, 0, len(facts))
	for _, fact := range facts {
		if !personIdentityFacts[fact.Attribute] {
			rest = append(rest, fact)
		}
	}
	orderOf := func(attribute string) int {
		for i, known := range personFactOrder {
			if known == attribute {
				return i
			}
		}
		return len(personFactOrder)
	}
	sort.SliceStable(rest, func(i, j int) bool {
		return orderOf(rest[i].Attribute) < orderOf(rest[j].Attribute)
	})
	cleanJoin := func(parts []string) string {
		kept := make([]string, 0, len(parts))
		for _, part := range parts {
			if cleaned := CleanSearchText(part); cleaned != "" {
				kept = append(kept, cleaned)
			}
		}
		return strings.Join(kept, " · ")
	}
	factLines := make([]string, len(rest))
	for i, fact := range rest {
		factLines[i] = strings.ReplaceAll(fact.Attribute, "_", " ") + " : " + fact.Value
	}
	subjectTexts := make([]string, len(input.Subjects))
	for i, subject := range input.Subjects {
		subjectTexts[i] = personSubjectText(subject)
	}
	confidence := ""
	if input.Confidence != "" {
		confidence = "confiance " + input.Confidence //nolint:misspell // word of the indexed text, shared with Python
	}
	sections := []string{
		capSearchText(cleanJoin(identity), personIdentityCap) + ".",
		personSection("faits", factLines, personFactsCap),        //nolint:misspell // word of the indexed text, shared with Python
		personSection("sujets", subjectTexts, personSubjectsCap), //nolint:misspell // word of the indexed text, shared with Python
		personSection("notes", input.Notes, personNotesCap),
		personSection("relations", input.Relations, personRelationsCap),
		personSection("groupes", input.Groups, personGroupsCap),        //nolint:misspell // word of the indexed text, shared with Python
		personSection("dossiers ouverts", input.Cases, personCasesCap), //nolint:misspell // words of the indexed text, shared with Python
		confidence,
	}
	longParts := []string{cleanJoin(identity)}
	longParts = append(longParts, factLines...)
	longParts = append(longParts, input.Relations...)
	longParts = append(longParts, subjectTexts...)
	longs := make([]string, 0, len(longParts))
	for _, part := range longParts {
		if part != "" {
			longs = append(longs, part)
		}
	}
	return NewIndexedDocument("personne", input.ID, sections, MaxPersonDocumentChars,
		input.Name, strings.Join(longs, "\n\n"))
}

// PassageTexts is the passages of a document that deserve a vector of their own, in order (`passages_de`):
// none when the head says it all.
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

// PassageText is what the model reads of a passage (`texte_passage`): its title in front.
func PassageText(title, passage string) string {
	if title != "" {
		return title + ". " + passage
	}
	return passage
}

// FullDocumentText is the whole text of a document (`texte_entier`): title and body joined, the head when
// the document carries no body.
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

// ProposalVersion is one version of a proposal as the latest-versions rule reads it (`dernieres_versions`).
type ProposalVersion struct {
	ID        int64
	ChannelID int64
	MessageID *int64
	Text      string
	Sent      bool
}

// sameProposalWords reports whether two word sets hold at least half of their union in common
// (`_memes_mots`).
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

// LatestProposalVersions is the proposals to search, in order (`dernieres_versions`): only one version of
// a same text, the one sent, or else the last; one made after the sending is a new text. Two are versions
// of one another in the same conversation when they answer the same message or share at least half of
// their words.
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

// IndexingState is the decision for one document against its indexed hash (`decision_indexation`).
type IndexingState string

// The indexing decisions.
const (
	IndexingNew       IndexingState = "new"
	IndexingModified  IndexingState = "modified"
	IndexingUnchanged IndexingState = "unchanged"
)

// IndexingDecision answers new (nothing indexed), modified (a different hash) or unchanged.
func IndexingDecision(existingHash string, hasExisting bool, newHash string) IndexingState {
	if !hasExisting {
		return IndexingNew
	}
	if existingHash == newHash {
		return IndexingUnchanged
	}
	return IndexingModified
}

// IndexingCounts tallies the decisions of a plan.
type IndexingCounts struct {
	New       int
	Modified  int
	Unchanged int
}

// IndexingPlan plans an indexing pass (`plan_indexation`): documents in priority order, existing hashes
// by key. It answers the new and modified documents (the modified first, order kept), the tallies, and
// the orphan keys: indexed objects that no longer exist or are no longer indexable, sorted.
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

// ChunkSlice cuts a slice into batches of size, the last one shorter (`decouper_lots`); a size below 1
// counts as 1.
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

// RemainingBudget is the seconds still usable of a budget, never negative (`budget_restant`); a nil limit
// is unbounded.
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

// PassBudget is the budget of one collection pass (`budget_passe`): the cap, a quarter of it outside the
// window (what is new at night is found at night), always bounded by the time remaining to the pass.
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
