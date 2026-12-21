// What a send does of its conversation read again (ported from `relire_discussion` and `controle_bouge` of
// `assistant/services_preflight.py` as `cmd_envoyer` calls them): the instant the source is read from, the earlier of
// the opening and of the message an automatic send answers, and the messages a dry run reports (`presenter_nouveaux`,
// `presenter_bouge`).

//nolint:misspell // the internal keys are French, translated at the boundary
package core

import "time"

// EarlierInstant is the earlier of two instants (`min(..., key=temps.analyser)`); the first wins a tie and an instant
// that does not read.
func EarlierInstant(first, second string) string {
	a, errA := ParseUTC(first)
	b, errB := ParseUTC(second)
	if errA != nil || errB != nil || !b.Before(a) {
		return first
	}
	return second
}

// SendMovedSince is the instant a send reads its conversation from: the creation of the proposal when it comes before
// the opening of the pre-flight, else the opening (`min(prop["cree_le"], ligne_pf["cree_le"])`, compared as text).
func SendMovedSince(proposalCreatedAt *string, preflightCreatedAt string) string {
	if proposalCreatedAt != nil && *proposalCreatedAt < preflightCreatedAt {
		return *proposalCreatedAt
	}
	return preflightCreatedAt
}

// shownValue is one message shown, with the extra fields of a message of another conversation before its text.
func shownValue(m ShownMessage, local *ActivityCandidate) Value {
	obj := NewOrderedObject()
	if local != nil {
		var channelID int64
		if local.ChannelID != nil {
			channelID = *local.ChannelID
		}
		reasons := make([]Value, len(m.Reasons))
		for i, r := range m.Reasons {
			reasons[i] = StringValue(r)
		}
		obj.Set("id", IntValue(local.ID))
		obj.Set("ref_message", StringValue(m.Ref))
		obj.Set("canal", StringValue(m.Channel))
		obj.Set("canal_id", IntValue(channelID))
		obj.Set("canal_type", StringValue(local.ChannelType))
		obj.Set("quand_paris", StringValue(m.At))
		obj.Set("auteur", StringValue(m.Author))
		obj.Set("raisons", ListValue(reasons))
		obj.Set("commande", StringValue(m.Command))
	} else {
		obj.Set("ref_message", StringValue(m.Ref))
		obj.Set("quand_paris", StringValue(m.At))
		obj.Set("auteur", StringValue(m.Author))
	}
	obj.Set("texte", StringValue(m.Text))
	obj.Set("tronque", BoolValue(m.Truncated))
	return ObjectValue(obj)
}

// SendMovedReport is what a dry run reports of the conversation read again (`bouge["nouveaux"]`): the new messages of
// the conversation, those of other conversations, then the owner's (the ones written after the message answered when
// there are any).
func SendMovedReport(remote []RereadMessage, local []ActivityCandidate, owner []RereadMessage, loc *time.Location,
	tr *Translator) []Value {
	out := []Value{}
	for _, m := range ShowMessages(remote, loc, tr) {
		out = append(out, shownValue(m, nil))
	}
	for i, m := range ShowMessages(RereadFromActivity(local, tr.Prog), loc, tr) {
		out = append(out, shownValue(m, &local[i]))
	}
	for _, m := range ShowMessages(owner, loc, tr) {
		out = append(out, shownValue(m, nil))
	}
	return out
}
