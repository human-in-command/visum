//nolint:misspell // the internal keys of the answer are French, byte for byte with Python
package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

type ToKnowPerson struct {
	ID           int64
	Name         string
	Function     string
	Organization string
	Trust        string
	Instructions []string
	StatedFacts  []string
	Uncertain    []string
	Note         string
	NoteAuthor   string
	MoreNotes    string // the line pointing at the other notes, "" when there are none
	History      []Field
}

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
		obj.Set("note_auteur", StringValue(p.NoteAuthor))
	}
	if p.MoreNotes != "" {
		obj.Set("autres_notes", StringValue(p.MoreNotes))
	}
	if len(p.History) > 0 {
		obj.Set("historique", ObjectValue(NewOrderedObject(p.History...)))
	}
	return ObjectValue(obj)
}

// Cut at ToKnowExcerpt characters, with a mark when cut.
func NoteExcerpt(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(line) <= ToKnowExcerpt {
		return line
	}
	runes := []rune(line)
	return strings.TrimRight(string(runes[:ToKnowExcerpt-1]), " \t\n\r") + "…"
}

func UncertainFactLine(tr *Translator, attribute, value, source string) string {
	return tr.Name(CategoryValues, attribute) + "=" + value + " (" + tr.Value(source) + ")"
}

func MoreNotesLine(tr *Translator, others int, slug string) string {
	return tr.M("msg.services_brief.more_notes", IntParam("n", int64(others)), StringParam("slug", slug))
}

func MorePeopleCut(tr *Translator, left int) string {
	return tr.T("msg.services_brief.more_people", IntParam("n", int64(left)))
}

func MoreRulesCut(tr *Translator, left int, moment string) string {
	return tr.M("msg.services_brief.more_rules", IntParam("n", int64(left)), StringParam("moment", moment))
}

func WhichSpaceCut(tr *Translator) string { return tr.T("msg.services_brief.which_space") }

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
