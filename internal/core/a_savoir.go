// The `to_know` block (ported from `assistant/noyau/a_savoir.py`): what the agent should have in
// mind before acting. Pure: the choices, the order and the cuts; the reading is done by the services.
// Seven parts, in a fixed order, an empty one left out; a cut part says so, with the command that
// gives the rest. The block keeps its internal keys; the output boundary translates them.

package core

import (
	"fmt"
	"strings"
)

// ToKnowPartsOrder is the order of the parts of the block (`PARTIES`).
var ToKnowPartsOrder = []string{
	"personnes", "regles", "general_rules_applied", "etat", "oublis", "a_verifier", "utile", //nolint:misspell // internal keys, translated at the boundary
}

// The cuts of the block (`MAX_PERSONNES` and friends).
const (
	ToKnowMaxPeople     = 5
	ToKnowMaxGeneral    = 7
	ToKnowMaxResults    = 3
	ToKnowMaxTopics     = 4
	ToKnowMaxMessages   = 3
	ToKnowExcerpt       = 160
	ToKnowExcerptShort  = 80
	ToKnowMeetingDays   = 7
	ToKnowTwoPeopleDays = 10
)

// BriefPersonKeys are what is said of the people after the first one in a brief answer.
var BriefPersonKeys = []string{"id", "nom", "fonction", "consignes"} //nolint:misspell // internal keys, translated at the boundary

// ToKnowParts carries the seven parts of a block; a part holding nothing is left out.
type ToKnowParts struct {
	People              Value
	Rules               Value
	GeneralRulesApplied Value
	State               Value
	Forgotten           Value
	ToCheck             Value
	Useful              Value
}

// truthyValue is Python truthiness for an output value: null, false, zero, empty text, empty list
// and empty object hold nothing.
func truthyValue(v Value) bool {
	switch v.Kind {
	case ValueNull:
		return false
	case ValueBool:
		return v.Bool
	case ValueString:
		return v.Text != ""
	case ValueInt:
		return v.Int != 0
	case ValueFloat:
		return v.Float != 0
	case ValueList:
		return len(v.List) > 0
	case ValueObject:
		return v.Object.Len() > 0
	default:
		return false
	}
}

// AssembleToKnow is the block: the parts that hold something, in order, then the cut lines.
func AssembleToKnow(parts ToKnowParts, cuts []string) OrderedObject {
	byKey := map[string]Value{
		"personnes":             parts.People,
		"regles":                parts.Rules,
		"general_rules_applied": parts.GeneralRulesApplied,
		"etat":                  parts.State,
		"oublis":                parts.Forgotten,
		"a_verifier":            parts.ToCheck,
		"utile":                 parts.Useful,
	}
	obj := NewOrderedObject()
	for _, key := range ToKnowPartsOrder {
		if value := byKey[key]; truthyValue(value) {
			obj.Set(key, value)
		}
	}
	kept := []string{}
	for _, cut := range cuts {
		if cut != "" {
			kept = append(kept, cut)
		}
	}
	if len(kept) > 0 {
		items := make([]Value, len(kept))
		for i, cut := range kept {
			items[i] = StringValue(cut)
		}
		obj.Set("coupes", ListValue(items)) //nolint:misspell // internal key, translated at the boundary
	}
	return obj
}

// GeneralRulesLine is the one compact line naming the general rules already applied, or false.
func GeneralRulesLine(tr *Translator, ids []int64) (string, bool) {
	if len(ids) == 0 {
		return "", false
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("#%d", id)
	}
	return tr.M("msg.a_savoir.general_rules_applied", StringParam("ids", strings.Join(parts, ", "))), true
}

// BriefPeople keeps everything about the first person, and only who the others are, with what the
// owner asked about them.
func BriefPeople(people []Value) []Value {
	out := make([]Value, len(people))
	for i, person := range people {
		if i == 0 || person.Kind != ValueObject {
			out[i] = person
			continue
		}
		obj := NewOrderedObject()
		for _, key := range BriefPersonKeys {
			if value, ok := person.Object.Get(key); ok {
				obj.Set(key, value)
			}
		}
		out[i] = ObjectValue(obj)
	}
	return out
}

// StateWithoutRepeat is the state without the words of a message shown elsewhere in the answer (or
// twice in it): a repeated message loses its excerpt and author.
func StateWithoutRepeat(state OrderedObject, shownIDs []int64) OrderedObject {
	seen := map[int64]bool{}
	for _, id := range shownIDs {
		seen[id] = true
	}
	out := NewOrderedObject()
	for _, field := range state.Fields() {
		value := field.Value
		if value.Kind == ValueObject && !strings.HasPrefix(field.Key, "proposition_") {
			if messageID, ok := value.Object.Get("message_id"); ok && messageID.Kind == ValueInt {
				id := messageID.Int
				if seen[id] {
					obj := NewOrderedObject()
					for _, inner := range value.Object.Fields() {
						if inner.Key != "extrait" && inner.Key != "auteur" { //nolint:misspell // internal keys, shared with Python
							obj.Set(inner.Key, inner.Value)
						}
					}
					value = ObjectValue(obj)
				}
				seen[id] = true
			}
		}
		out.Set(field.Key, value)
	}
	return out
}

// CutList is (the first maximum elements, how many are left out).
func CutList[T any](items []T, maximum int) ([]T, int) {
	if maximum < 0 {
		maximum = 0
	}
	if len(items) <= maximum {
		return append([]T(nil), items...), 0
	}
	return append([]T(nil), items[:maximum]...), len(items) - maximum
}

// PersonOrder puts the author of the message first, then the others, each once.
func PersonOrder(authorID *int64, ids []int64) []int64 {
	out := []int64{}
	seen := map[int64]bool{}
	if authorID != nil {
		for _, id := range ids {
			if id == *authorID {
				out = append(out, *authorID)
				seen[*authorID] = true
			}
		}
	}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ForgottenOptions carries what ForgottenNotes reads.
type ForgottenOptions struct {
	TopicAbsent  bool
	KnownTopics  []string
	MessageID    *int64
	Attachments  []int64
	TicketAbsent bool
	ToList       string
}

// ForgottenNotes is what may have been forgotten, one line each with its command: the topic first,
// then the unread files, then attachments nobody listed, then the missing ticket.
func ForgottenNotes(tr *Translator, opts ForgottenOptions) []string {
	lines := []string{}
	if opts.TopicAbsent {
		command := "`--topic SLUG`"
		if opts.MessageID != nil {
			command = tr.M("msg.a_savoir.topic_of_message", IntParam("id", *opts.MessageID))
		}
		known, rest := CutList(opts.KnownTopics, ToKnowMaxTopics)
		if len(known) > 0 {
			topics := strings.Join(known, ", ")
			if rest > 0 {
				topics += ", …"
			}
			lines = append(lines, tr.T("msg.a_savoir.no_topic_known", //nolint:misspell // message parameter names, shared with Python
				StringParam("commande", command), StringParam("sujets", topics)))
		} else {
			lines = append(lines, tr.T("msg.a_savoir.no_topic", StringParam("commande", command)))
		}
	}
	if len(opts.Attachments) > 0 {
		ids := make([]string, len(opts.Attachments))
		for i, id := range opts.Attachments {
			ids[i] = fmt.Sprintf("%d", id)
		}
		lines = append(lines, tr.M("msg.a_savoir.unread_files",
			IntParam("n", int64(len(opts.Attachments))), StringParam("ids", strings.Join(ids, ", "))))
	}
	if opts.ToList != "" {
		lines = append(lines, opts.ToList)
	}
	if opts.TicketAbsent {
		id := int64(0)
		if opts.MessageID != nil {
			id = *opts.MessageID
		}
		lines = append(lines, tr.M("msg.a_savoir.no_ticket", IntParam("id", id)))
	}
	return lines
}

// IsTicketAbsent reports whether a topic followed in a tracker has no ticket noted.
func IsTicketAbsent(hasProject bool, tickets []string) bool {
	if !hasProject {
		return false
	}
	for _, ticket := range tickets {
		if ticket != "" {
			return false
		}
	}
	return true
}

// CardMessage is one received message of the card shown to the owner: word for word.
type CardMessage struct {
	Author      string
	When        string
	Text        string
	Attachments []string
}

// MessageCard is the card: each message received, word for word, then the proposed reply.
func MessageCard(tr *Translator, messages []CardMessage, reply string) string {
	blocks := []string{}
	for _, m := range messages {
		lines := []string{tr.T("msg.a_savoir.card_received", //nolint:misspell // message parameter names, shared with Python
			StringParam("auteur", m.Author), StringParam("quand", m.When))}
		for _, line := range pythonSplitLines(m.Text) {
			lines = append(lines, strings.TrimRightFunc("> "+line, searchSpace))
		}
		if len(m.Attachments) > 0 {
			lines = append(lines, tr.T("msg.a_savoir.card_files", StringParam("noms", strings.Join(m.Attachments, ", ")))) //nolint:misspell // message parameter names, shared with Python
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	blocks = append(blocks, tr.T("msg.a_savoir.card_reply")+"\n"+reply)
	return strings.Join(blocks, "\n\n")
}

// pythonSplitLines is `str.splitlines()`: the text cut at every line boundary Python knows, none kept, and no empty
// last line for a final break.
func pythonSplitLines(text string) []string {
	lines := []string{}
	start := 0
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			lines = append(lines, string(runes[start:i]))
			start = i + 1
		case '\r':
			lines = append(lines, string(runes[start:i]))
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(runes) {
		lines = append(lines, string(runes[start:]))
	}
	return lines
}
