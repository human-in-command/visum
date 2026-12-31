package core

func HeldByPreflight(now SendMode, stored string) SendMode {
	facts, readable := ParsePreflightMode(stored)
	if !readable || facts.Send == "" {
		return now
	}
	return HeldByContext(now, SendMode{Send: facts.Send, CommitmentMandateID: facts.CommitmentMandateID})
}

func HeldByContext(seen, whole SendMode) SendMode {
	out := HeldByUnseen(seen, whole)
	if out.held && out.Send == SendNever && !out.neverDefault && whole.Send == SendNever && !whole.neverDefault {
		_, out.heldRuleID = whole.NeverCause()
	}
	if whole.Send != SendNever && whole.CommitmentMandateID != nil {
		out.CommitmentMandateID = seen.CommitmentMandateID
	}
	return out
}

func WithDeclaredTopic(mode SendMode, rules []SendRule, ctx SendContext, declared *int64, mark string) SendMode {
	if declared == nil {
		return mode
	}
	ctx.TopicID = declared
	out, _ := AnnouncedMode(mode, ResolveSendMode(rules, ctx, mark))
	return out
}

func AgendaContacts(operation string, attendees []AgendaAttendee) [][]int64 {
	if operation == CalendarReply {
		return [][]int64{AgendaModePIDs(attendees)}
	}
	var out [][]int64
	for _, a := range attendees {
		switch {
		case a.IsOwner || a.Role == "organisateur": //nolint:misspell // stored role name shared with Python
		case a.PersonID != nil:
			out = append(out, []int64{*a.PersonID})
		default:
			out = append(out, nil)
		}
	}
	return out
}
