// An empty key is omitted; the whole block is omitted when all four are empty.

package core

import "strings"

var MemoryPromptKeys = []string{
	"unqualified_people", "durable_facts", "unlinked_topic", "dated_follow_up",
}

// The second result is false when all four lists are empty.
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

func UnqualifiedPersonLine(tr *Translator, personID int64, name, slug string) string {
	return translatorOrEnglish(tr).Advice("msg.memory_prompts.unqualified_person",
		IntParam("id", personID), StringParam("nom", name), StringParam("slug", slug)) //nolint:misspell // catalogue parameter name, shared with Python
}

func UnqualifiedRawLine(tr *Translator, address string) string {
	return translatorOrEnglish(tr).Advice("msg.memory_prompts.unqualified_raw",
		StringParam("adresse", address)) //nolint:misspell // catalogue parameter name, shared with Python
}

func DurableFactLine(tr *Translator, personID int64, name, slug string) string {
	return translatorOrEnglish(tr).Advice("msg.memory_prompts.durable_fact",
		IntParam("id", personID), StringParam("nom", name), StringParam("slug", slug)) //nolint:misspell // catalogue parameter name, shared with Python
}

func UnlinkedTopicLine(tr *Translator, messageID int64, knownTopics []string) string {
	t := translatorOrEnglish(tr)
	if len(knownTopics) > 0 {
		return t.Advice("msg.memory_prompts.unlinked_topic_known",
			IntParam("id", messageID), StringParam("sujets", strings.Join(knownTopics, ", "))) //nolint:misspell // catalogue parameter name, shared with Python
	}
	return t.Advice("msg.memory_prompts.unlinked_topic", IntParam("id", messageID))
}

func UnlinkedTopicPreflightLine(tr *Translator) string {
	return translatorOrEnglish(tr).Advice("msg.memory_prompts.unlinked_topic_preflight")
}

func DatedFollowUpLine(tr *Translator, messageID int64, englishStatus string) string {
	return translatorOrEnglish(tr).Advice("msg.memory_prompts.dated_follow_up",
		IntParam("id", messageID), StringParam("statut", englishStatus)) //nolint:misspell // catalogue parameter name, shared with Python
}
