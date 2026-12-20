// Memory prompts (ported from `assistant/noyau/memory_prompts.py`): the trailing block of
// `wakeup close` and of a send. Pure: the order, the omission, and the line shapes. Four keys, in
// fixed order: people still to qualify, durable facts or notes still missing since the start of the
// exchange, messages still without a topic, and waiting messages still without a dated follow-up.
// An empty key is omitted; when everything is empty the block itself is omitted.

package core

import "strings"

// MemoryPromptKeys is the canonical key order of `memory_prompts` (`CLES`).
var MemoryPromptKeys = []string{
	"unqualified_people", "durable_facts", "unlinked_topic", "dated_follow_up",
}

// AssembleMemoryPrompts builds the `memory_prompts` block with non-empty keys in MemoryPromptKeys
// order. The second result is false when all four lists are empty.
func AssembleMemoryPrompts(unqualifiedPeople, durableFacts, unlinkedTopic, datedFollowUp []string) (OrderedObject, bool) {
	values := map[string][]string{
		"unqualified_people": unqualifiedPeople,
		"durable_facts":      durableFacts,
		"unlinked_topic":     unlinkedTopic,
		"dated_follow_up":    datedFollowUp,
	}
	obj := NewOrderedObject()
	for _, key := range MemoryPromptKeys {
		items := values[key]
		if len(items) == 0 {
			continue
		}
		list := make([]Value, len(items))
		for i, item := range items {
			list[i] = StringValue(item)
		}
		obj.Set(key, ListValue(list))
	}
	if obj.Len() == 0 {
		return OrderedObject{}, false
	}
	return obj, true
}

// UnqualifiedPersonLine formats one person still to qualify (`ligne_non_qualifiee`).
func UnqualifiedPersonLine(tr *Translator, personID int64, name, slug string) string {
	return translatorOrEnglish(tr).M("msg.memory_prompts.unqualified_person",
		IntParam("id", personID), StringParam("nom", name), StringParam("slug", slug)) //nolint:misspell // catalogue parameter name, shared with Python
}

// UnqualifiedRawLine formats one raw address with no person record yet (`ligne_non_qualifiee_brute`).
func UnqualifiedRawLine(tr *Translator, address string) string {
	return translatorOrEnglish(tr).M("msg.memory_prompts.unqualified_raw",
		StringParam("adresse", address)) //nolint:misspell // catalogue parameter name, shared with Python
}

// DurableFactLine formats one person with no durable fact or note since the exchange started
// (`ligne_fait_durable`).
func DurableFactLine(tr *Translator, personID int64, name, slug string) string {
	return translatorOrEnglish(tr).M("msg.memory_prompts.durable_fact",
		IntParam("id", personID), StringParam("nom", name), StringParam("slug", slug)) //nolint:misspell // catalogue parameter name, shared with Python
}

// UnlinkedTopicLine formats one message without a topic, naming known topics when present
// (`ligne_sujet_manquant`).
func UnlinkedTopicLine(tr *Translator, messageID int64, knownTopics []string) string {
	t := translatorOrEnglish(tr)
	if len(knownTopics) > 0 {
		return t.M("msg.memory_prompts.unlinked_topic_known",
			IntParam("id", messageID), StringParam("sujets", strings.Join(knownTopics, ", "))) //nolint:misspell // catalogue parameter name, shared with Python
	}
	return t.M("msg.memory_prompts.unlinked_topic", IntParam("id", messageID))
}

// UnlinkedTopicPreflightLine formats a send whose pre-flight declared no topic (`ligne_sujet_preflight`).
func UnlinkedTopicPreflightLine(tr *Translator) string {
	return translatorOrEnglish(tr).M("msg.memory_prompts.unlinked_topic_preflight")
}

// DatedFollowUpLine formats one waiting message without a dated follow-up (`ligne_relance`).
func DatedFollowUpLine(tr *Translator, messageID int64, englishStatus string) string {
	return translatorOrEnglish(tr).M("msg.memory_prompts.dated_follow_up",
		IntParam("id", messageID), StringParam("statut", englishStatus)) //nolint:misspell // catalogue parameter name, shared with Python
}
