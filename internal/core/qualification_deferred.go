// Pure: the rows are kept by the caller.

package core

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	DeferredPerson = "personne" //nolint:misspell // stored kind shared with Python
	DeferredTopic  = "sujet"    //nolint:misspell // stored kind shared with Python
)

// Slug is empty when the base does not know the person.
type DeferredQualification struct {
	Kind       string
	PersonID   *int64
	Identifier string
	Label      string
	SpaceID    *int64
	Slug       string
	SendID     *int64
}

func DeferredContactKey(d DeferredQualification) string {
	if d.PersonID != nil {
		return "#" + strconv.FormatInt(*d.PersonID, 10)
	}
	return "=" + foldCase(d.Identifier)
}

func DeferredFromRequest(request *QualificationRequest, spaceID *int64) []DeferredQualification {
	rows := []DeferredQualification{}
	if request == nil {
		return rows
	}
	seen := map[string]bool{}
	for _, person := range request.People {
		row := DeferredQualification{Kind: DeferredPerson, PersonID: cloneInt64Ptr(person.PersonID),
			Identifier: person.Identifier, Label: person.Name, SpaceID: cloneInt64Ptr(spaceID)}
		key := DeferredContactKey(row)
		if (row.PersonID == nil && row.Identifier == "") || seen[key] {
			continue
		}
		seen[key] = true
		rows = append(rows, row)
	}
	if topic := request.Topic; topic != nil {
		if slug := firstText(topic.Slug, topic.Name); slug != "" {
			rows = append(rows, DeferredQualification{Kind: DeferredTopic, Identifier: slug, Label: topic.Name,
				SpaceID: cloneInt64Ptr(spaceID)})
		}
	}
	return rows
}

func DeferredCommands(d DeferredQualification, tr *Translator) []string {
	if d.Kind == DeferredTopic {
		return []string{topicCommand(d.Identifier, firstText(d.Label, d.Identifier), tr)}
	}
	slug := firstText(d.Slug, d.Identifier)
	return []string{trustCommand(slug, trustMedium, tr), factCommand(slug, "", tr)}
}

type OwedContact struct {
	Name       string
	Identifier string
	PersonID   *int64
	Sends      int
	Repeated   bool
}

type OwedTopic struct {
	Name       string
	Identifier string
}

// Reminder is empty in a view.
type OwedQualifications struct {
	Reminder     string
	Contacts     []OwedContact
	Topics       []OwedTopic
	NextCommands []string
}

// nil when nothing is owed. A contact without a count was owed once.
func summarizeOwed(rows []DeferredQualification, sends map[string]int, tr *Translator) *OwedQualifications {
	if len(rows) == 0 {
		return nil
	}
	owed := &OwedQualifications{Contacts: []OwedContact{}, Topics: []OwedTopic{}, NextCommands: []string{}}
	contacts, topics := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		key, name := DeferredContactKey(row), firstText(row.Label, row.Identifier)
		if row.Kind == DeferredTopic {
			if topics[key] {
				continue
			}
			topics[key] = true
			owed.Topics = append(owed.Topics, OwedTopic{Name: name, Identifier: row.Identifier})
		} else {
			if contacts[key] {
				continue
			}
			contacts[key] = true
			count, known := sends[key]
			if !known {
				count = 1
			}
			owed.Contacts = append(owed.Contacts, OwedContact{Name: name, Identifier: row.Identifier,
				PersonID: cloneInt64Ptr(row.PersonID), Sends: count, Repeated: count >= 2})
		}
		for _, command := range DeferredCommands(row, tr) {
			if !containsString(owed.NextCommands, command) {
				owed.NextCommands = append(owed.NextCommands, command)
			}
		}
	}
	return owed
}

// nil when everything was qualified in the meantime.
func QualificationReminder(rows []DeferredQualification, sends map[string]int, tr *Translator) *OwedQualifications {
	owed := summarizeOwed(rows, sends, tr)
	if owed == nil {
		return nil
	}
	quoted := []string{}
	for _, command := range owed.NextCommands {
		quoted = append(quoted, "`"+command+"`")
	}
	commands := StringParam("commandes", strings.Join(quoted, " ; ")) //nolint:misspell // catalogue parameter shared with Python
	names, repeated := []string{}, []string{}
	for _, contact := range owed.Contacts {
		names = append(names, contact.Name)
		if contact.Repeated {
			repeated = append(repeated, fmt.Sprintf("%s (%d)", contact.Name, contact.Sends))
		}
	}
	for _, topic := range owed.Topics {
		names = append(names, topic.Name)
	}
	if len(repeated) > 0 {
		owed.Reminder = tr.M("msg.qualification.reminder_repeated", commands, StringParam("noms", strings.Join(repeated, ", "))) //nolint:misspell // catalogue parameter shared with Python
	} else {
		owed.Reminder = tr.M("msg.qualification.reminder", StringParam("noms", strings.Join(names, ", ")), commands) //nolint:misspell // catalogue parameter shared with Python
	}
	return owed
}

// nil when nothing is owed; the count of a contact is its number of sends.
func SummarizeDeferred(rows []DeferredQualification, tr *Translator) *OwedQualifications {
	sendsOf := map[string]map[int64]bool{}
	for _, row := range rows {
		if row.Kind != DeferredPerson {
			continue
		}
		key := DeferredContactKey(row)
		if sendsOf[key] == nil {
			sendsOf[key] = map[int64]bool{}
		}
		var send int64
		if row.SendID != nil {
			send = *row.SendID
		}
		sendsOf[key][send] = true
	}
	counts := map[string]int{}
	for key, sends := range sendsOf {
		counts[key] = len(sends)
	}
	return summarizeOwed(rows, counts, tr)
}
