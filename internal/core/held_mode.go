package core

func HeldByPreflight(now SendMode, stored string) SendMode {
	facts, readable := ParsePreflightMode(stored)
	if !readable || facts.Send == "" {
		return now
	}
	return HeldByUnseen(now, SendMode{Send: facts.Send, CommitmentMandateID: facts.CommitmentMandateID})
}

func AgendaContacts(operation string, attendees []AgendaAttendee) [][]int64 {
	if operation == CalendarReply {
		return nil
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
