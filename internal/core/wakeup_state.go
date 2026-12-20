// The pure side of the state and the line of upkeep of the `to_know` block of `wakeup show` (ported from
// `_etat` and `_a_verifier` in `assistant/services_brief.py`, and from `assistant/services_brouillon.py`): which
// reply overtakes a draft, the line that says so, the meetings of the state and the line that names the one
// rule signal to check. Pure: the readings are in the store.
//
//nolint:misspell // the internal keys of the answer are French, byte for byte with Python
package core

// RuleSignalKeepDays is how long a signal postponed from the block is kept aside (`JOURS_GARDER`).
const RuleSignalKeepDays = 90

// groupChannelTypes are the conversations where several people write: a reply there proves nothing about
// the draft.
var groupChannelTypes = []string{"chat_groupe", "canal_equipe"}

// ProposalReply is something sent in the conversation by the owner, or by the agent for them.
type ProposalReply struct {
	By string // the stored sender
	At string // UTC instant
}

// LatestReplyAfter is the latest of the replies written after the draft was created, or nil (`depuis`).
func LatestReplyAfter(replies []ProposalReply, createdAt string) *ProposalReply {
	var latest *ProposalReply
	for i := range replies {
		if replies[i].At > createdAt && (latest == nil || replies[i].At > latest.At) {
			latest = &replies[i]
		}
	}
	return latest
}

// ProposalOvertaken says whether an answer overtook an open draft, and the line stating the fact (`etat`). In a
// group the fact is said without a conclusion: the draft is not overtaken. No reply: nothing is said. localAt is
// the reply instant in local time, already formatted.
func ProposalOvertaken(reply *ProposalReply, channelType, localAt string, proposalID int64, tr *Translator) (bool, string) {
	if reply == nil {
		return false, ""
	}
	group := containsString(groupChannelTypes, channelType)
	key := "msg.services_brouillon.outdated"
	if group {
		key = "msg.services_brouillon.group"
	}
	return !group, tr.M(key, StringParam("par", tr.Value(reply.By)), StringParam("le", localAt), IntParam("id", proposalID))
}

// ProposalStateKey is the key under which an open draft shows in the state.
func ProposalStateKey(overtaken bool) string {
	if overtaken {
		return "proposition_depassee"
	}
	return "proposition_ouverte"
}

// StateMeeting is a meeting of the state: its id, subject and local start.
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

// MeetingStateFields are the meeting keys of the state, in order: the next meeting with these people, then the
// next one of two that a message may change. The same meeting is said once, as the one of two.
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

// ToCheckLine is the line of upkeep about a rule just shown, with its command (`_a_verifier`).
func ToCheckLine(signal LearningSignal, tr *Translator) string {
	return tr.M("msg.a_savoir.to_check", StringParam("titre", signal.Title), StringParam("raison", signal.Reason),
		StringParam("action", signal.Action), StringParam("cle", signal.Key), IntParam("jours", RuleSignalKeepDays))
}
