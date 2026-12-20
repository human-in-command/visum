// The pure side of the `to_know` parts that `wakeup show` reads for a conversation (ported from
// `_personnes`, `_regles` and `a_savoir` in `assistant/services_brief.py`): the card of a person, the
// excerpt of a note, and the lines saying what was cut. The readings are in the store.
//
//nolint:misspell // the internal keys of the answer are French, byte for byte with Python
package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// ToKnowPerson is the card of one person in the block.
type ToKnowPerson struct {
	ID           int64
	Name         string
	Function     string
	Organization string
	Trust        string
	Instructions []string // what the owner asked, word for word
	StatedFacts  []string // the other facts the owner said, in short
	Uncertain    []string // facts supposed or deduced, with their source
	Note         string   // the latest note, cut
	MoreNotes    string   // the line pointing at the other notes, "" when there are none
	History      []Field  // markers of facts and trust changed three times or more, in order
}

// ToKnowPersonValue is the card as the block shows it: the keys that hold nothing are left out.
func ToKnowPersonValue(p ToKnowPerson) Value {
	obj := NewOrderedObject(Field{Key: "id", Value: IntValue(p.ID)}, Field{Key: "nom", Value: StringValue(p.Name)})
	for _, kv := range []struct{ key, value string }{
		{"fonction", p.Function}, {"organisation", p.Organization}, {"confiance", p.Trust},
	} {
		if kv.value != "" {
			obj.Set(kv.key, StringValue(kv.value))
		}
	}
	setTexts := func(key string, texts []string) {
		if len(texts) > 0 {
			obj.Set(key, ListValue(requiredTexts(texts)))
		}
	}
	setTexts("consignes", p.Instructions)
	setTexts("faits_dits", p.StatedFacts)
	setTexts("faits_non_certains", p.Uncertain)
	if p.Note != "" {
		obj.Set("note", StringValue(p.Note))
	}
	if p.MoreNotes != "" {
		obj.Set("autres_notes", StringValue(p.MoreNotes))
	}
	if len(p.History) > 0 {
		obj.Set("historique", ObjectValue(NewOrderedObject(p.History...)))
	}
	return ObjectValue(obj)
}

// NoteExcerpt is a text on one line, cut at ToKnowExcerpt characters with a mark: a cut shows (`apercu`).
func NoteExcerpt(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(line) <= ToKnowExcerpt {
		return line
	}
	runes := []rune(line)
	return strings.TrimRight(string(runes[:ToKnowExcerpt-1]), " \t\n\r") + "…"
}

// UncertainFactLine is one fact the base only supposes or deduces: `attribute=value (source)`.
func UncertainFactLine(tr *Translator, attribute, value, source string) string {
	return tr.Name(CategoryValues, attribute) + "=" + value + " (" + tr.Value(source) + ")"
}

// MoreNotesLine points at the notes after the first one.
func MoreNotesLine(tr *Translator, others int, slug string) string {
	return tr.M("msg.services_brief.more_notes", IntParam("n", int64(others)), StringParam("slug", slug))
}

// MorePeopleCut says how many people the block leaves out.
func MorePeopleCut(tr *Translator, left int) string {
	return tr.T("msg.services_brief.more_people", IntParam("n", int64(left)))
}

// MoreRulesCut says how many general rules a moment leaves out.
func MoreRulesCut(tr *Translator, left int, moment string) string {
	return tr.M("msg.services_brief.more_rules", IntParam("n", int64(left)), StringParam("moment", moment))
}

// WhichSpaceCut says that nothing tells which space the conversation belongs to.
func WhichSpaceCut(tr *Translator) string { return tr.T("msg.services_brief.which_space") }

// HistoryFields orders the history markers of a person as Python does: trust first, then the facts, the
// function and the organization before the others, which follow in name order.
func HistoryFields(markers map[string]string) []Field {
	out := []Field{}
	add := func(key string) {
		if marker, ok := markers[key]; ok {
			out = append(out, Field{Key: key, Value: StringValue(marker)})
		}
	}
	add("trust")
	base := []string{"function", "organization"}
	for _, key := range base {
		add(key)
	}
	rest := []string{}
	for key := range markers {
		if key != "trust" && !containsString(base, key) {
			rest = append(rest, key)
		}
	}
	slices.Sort(rest)
	for _, key := range rest {
		add(key)
	}
	return out
}
