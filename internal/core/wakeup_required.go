// The `required_actions` block of `wakeup show` (ported from `_actions_requises` in
// `assistant/services_etat.py` and `assistant/noyau/actions_requises.py`): what still has to be
// done about the messages a command has just shown. Pure: the order, the omission, the line shapes
// and the choice of the messages that lack a topic. The reading is done by the store, in the
// database only, never through an external router.
//
//nolint:misspell // the internal keys of the answer are French, byte for byte with Python
package core

import (
	"strconv"
	"strings"
)

// RequiredActionKeys is the order of the keys of the block (`CLES`).
var RequiredActionKeys = []string{
	"to_qualify", "groups_to_decide", "unread_attachments", "topic_to_frame", "routing_to_qualify",
}

// RequiredPerson is an author still to qualify.
type RequiredPerson struct {
	PersonID   int64
	Slug       string
	Name       string
	Identifier string
}

// RequiredPieces is a message with attachments not read yet, or not listed yet.
type RequiredPieces struct {
	MessageID int64
	Unread    []int64
	ToList    string // the note saying the list is missing, "" when it is not
}

// RequiredTopic is a message of someone else with no topic yet, with the topics it may be about.
type RequiredTopic struct {
	MessageID int64
	Topics    []string
}

// RequiredRouting is a topic whose repository is not qualified yet.
type RequiredRouting struct {
	TopicID int64
	Slug    string
	RepoID  int64
	Repo    string
	Gaps    []string
}

// RequiredActionsInput carries what the store read; an empty list leaves its key out.
type RequiredActionsInput struct {
	People  []RequiredPerson
	Groups  []string
	Pieces  []RequiredPieces
	Topics  []RequiredTopic
	Routing []RequiredRouting
}

// TopicCandidate is what decides whether a message needs a topic.
type TopicCandidate struct {
	TopicID     *int64
	Sender      *string
	Status      string
	ChannelType string
}

// MessageNeedsTopic says whether a message of someone else, still open, is to be given a topic: not one
// the owner wrote, not an ignored or closed one, not a note to oneself.
func MessageNeedsTopic(m TopicCandidate) bool {
	if m.TopicID != nil {
		return false
	}
	if m.Sender != nil && *m.Sender != "autrui" {
		return false
	}
	if m.Status == "ignore" || m.Status == "clos" || m.ChannelType == "notes" {
		return false
	}
	return true
}

// DebtCommands are the two commands that qualify a person: a trust level, then who they are.
func DebtCommands(slug string, tr *Translator) []string {
	return []string{trustCommand(slug, trustMedium, tr), factCommand(slug, "", tr)}
}

// RepoGaps is what a repository lacks to be routable (`lacunes`), in the language of the messages. A
// pseudo-repository lacks nothing.
func RepoGaps(repoName string, machines []RoutingMachine, agents []RoutingAgent, tr *Translator) []string {
	gaps := []string{}
	if IsPseudoRepo(repoName) {
		return gaps
	}
	if len(machines) == 0 {
		gaps = append(gaps, tr.T("msg.routage.gap_no_machine"))
	} else if !anyMachinePath(machines) {
		gaps = append(gaps, tr.T("msg.routage.gap_no_path"))
	}
	if len(agents) == 0 {
		gaps = append(gaps, tr.T("msg.routage.gap_no_agent"))
	}
	return gaps
}

func anyMachinePath(machines []RoutingMachine) bool {
	for _, m := range machines {
		if m.Path != nil && *m.Path != "" {
			return true
		}
	}
	return false
}

// BuildRequiredActions assembles the block: the non-empty keys, in order. The second result is false
// when there is nothing to do.
func BuildRequiredActions(in RequiredActionsInput, tr *Translator) (OrderedObject, bool) {
	values := map[string][]Value{
		"to_qualify":         requiredPeopleValues(in.People, tr),
		"groups_to_decide":   requiredTexts(in.Groups),
		"unread_attachments": requiredPiecesValues(in.Pieces, tr),
		"topic_to_frame":     requiredTopicValues(in.Topics, tr),
		"routing_to_qualify": requiredRoutingValues(in.Routing, tr),
	}
	block := NewOrderedObject()
	for _, key := range RequiredActionKeys {
		if len(values[key]) > 0 {
			block.Set(key, ListValue(values[key]))
		}
	}
	return block, block.Len() > 0
}

func requiredTexts(texts []string) []Value {
	out := make([]Value, len(texts))
	for i, text := range texts {
		out[i] = StringValue(text)
	}
	return out
}

func requiredPeopleValues(people []RequiredPerson, tr *Translator) []Value {
	out := make([]Value, 0, len(people))
	for _, p := range people {
		out = append(out, ObjectValue(NewOrderedObject(
			Field{Key: "person_id", Value: IntValue(p.PersonID)},
			Field{Key: "slug", Value: StringValue(p.Slug)},
			Field{Key: "nom", Value: StringValue(p.Name)},
			Field{Key: "identifiant", Value: StringValue(p.Identifier)},
			Field{Key: "commandes_suivantes", Value: ListValue(requiredTexts(DebtCommands(p.Slug, tr)))},
		)))
	}
	return out
}

func requiredPiecesValues(pieces []RequiredPieces, tr *Translator) []Value {
	out := make([]Value, 0, len(pieces))
	for _, entry := range pieces {
		obj := NewOrderedObject(Field{Key: "message_id", Value: IntValue(entry.MessageID)})
		if len(entry.Unread) > 0 {
			ids := make([]Value, len(entry.Unread))
			texts := make([]string, len(entry.Unread))
			for i, id := range entry.Unread {
				ids[i] = IntValue(id)
				texts[i] = strconv.FormatInt(id, 10)
			}
			obj.Set("pieces", ListValue(ids))
			obj.Set("message", StringValue(tr.M("msg.a_savoir.unread_files",
				IntParam("n", int64(len(entry.Unread))), StringParam("ids", strings.Join(texts, ", ")))))
		}
		if entry.ToList != "" {
			obj.Set("to_list", StringValue(entry.ToList))
		}
		out = append(out, ObjectValue(obj))
	}
	return out
}

func requiredTopicValues(topics []RequiredTopic, tr *Translator) []Value {
	out := make([]Value, 0, len(topics))
	for _, entry := range topics {
		out = append(out, ObjectValue(NewOrderedObject(
			Field{Key: "message_id", Value: IntValue(entry.MessageID)},
			Field{Key: "sujets", Value: ListValue(requiredTexts(entry.Topics))},
			Field{Key: "commande", Value: StringValue(tr.M("msg.a_savoir.topic_of_message", IntParam("id", entry.MessageID)))},
		)))
	}
	return out
}

func requiredRoutingValues(routing []RequiredRouting, tr *Translator) []Value {
	out := make([]Value, 0, len(routing))
	for _, entry := range routing {
		out = append(out, ObjectValue(NewOrderedObject(
			Field{Key: "sujet_id", Value: IntValue(entry.TopicID)},
			Field{Key: "slug", Value: StringValue(entry.Slug)},
			Field{Key: "depot_id", Value: IntValue(entry.RepoID)},
			Field{Key: "depot", Value: StringValue(entry.Repo)},
			Field{Key: "manque", Value: ListValue(requiredTexts(entry.Gaps))},
			Field{Key: "commande", Value: StringValue(tr.M("msg.actions_requises.repo_qualify_command", StringParam("repo", entry.Repo)))},
		)))
	}
	return out
}
