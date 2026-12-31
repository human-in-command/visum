//nolint:misspell // the internal keys of the answer are French, byte for byte with Python
package core

const RuleSignalKeepDays = 90

// A reply in a group proves nothing about the draft: several people write there.
var groupChannelTypes = []string{"chat_groupe", "canal_equipe"}

type ProposalReply struct {
	By string
	At string // UTC instant
}

// nil when no reply came after the draft was created.
func LatestReplyAfter(replies []ProposalReply, createdAt string) *ProposalReply {
	var latest *ProposalReply
	for i := range replies {
		if replies[i].At > createdAt && (latest == nil || replies[i].At > latest.At) {
			latest = &replies[i]
		}
	}
	return latest
}

func GroupChannel(channelType string) bool { return containsString(groupChannelTypes, channelType) }

// No reply: nothing is said. In a group the draft is never overtaken.
// localAt is the reply instant, already in local time.
func ProposalOvertaken(reply *ProposalReply, channelType, localAt string, proposalID, creator int64, by KeyCaller,
	tr *Translator) (bool, string) {
	if reply == nil {
		return false, ""
	}
	group := GroupChannel(channelType)
	return !group, OutdatedDraftLine(OutdatedDraft{ID: proposalID, Creator: creator, Group: group,
		By: tr.Value(reply.By), At: localAt}, by, tr)
}

func ProposalStateKey(overtaken bool) string {
	if overtaken {
		return "proposition_depassee"
	}
	return "proposition_ouverte"
}

type StateMeeting struct {
	ID      int64
	Subject *string
	At      *string
}

func (m StateMeeting) fields() []Field {
	subject, at := NullValue(), NullValue()
	if m.Subject != nil {
		subject = StringValue(*m.Subject)
	}
	if m.At != nil {
		at = StringValue(*m.At)
	}
	return []Field{{Key: "id", Value: IntValue(m.ID)}, {Key: "sujet", Value: subject}, {Key: "le", Value: at}}
}

func MeetingStateFields(next, ofTwo *StateMeeting, tr *Translator) []Field {
	out := []Field{}
	if next != nil && (ofTwo == nil || ofTwo.ID != next.ID) {
		out = append(out, Field{Key: "prochain_rendez_vous", Value: ObjectValue(NewOrderedObject(next.fields()...))})
	}
	if ofTwo != nil {
		fields := append(ofTwo.fields(), Field{Key: "suite", Value: StringValue(tr.M("msg.services_brief.one_to_one", IntParam("id", ofTwo.ID)))})
		out = append(out, Field{Key: "rendez_vous_a_deux", Value: ObjectValue(NewOrderedObject(fields...))})
	}
	return out
}

func ToCheckLine(signal LearningSignal, tr *Translator) string {
	return tr.M("msg.a_savoir.to_check", StringParam("titre", signal.Title), StringParam("raison", signal.Reason),
		StringParam("action", signal.Action), StringParam("cle", signal.Key), IntParam("jours", RuleSignalKeepDays))
}
