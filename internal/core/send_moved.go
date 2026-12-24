//nolint:misspell // the internal keys are French, translated at the boundary
package core

import "time"

func EarlierInstant(first, second string) string {
	a, errA := ParseUTC(first)
	b, errB := ParseUTC(second)
	if errA != nil || errB != nil || !b.Before(a) {
		return first
	}
	return second
}

// The instants are compared as text, not parsed.
func SendMovedSince(proposalCreatedAt *string, preflightCreatedAt string) string {
	if proposalCreatedAt != nil && *proposalCreatedAt < preflightCreatedAt {
		return *proposalCreatedAt
	}
	return preflightCreatedAt
}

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
