package core

import (
	"slices"
	"strings"
)

// With an error the list must not be used.
type ResolvedInvitees struct {
	Invitees []CalendarInvitee
	Errors   []string
	Removed  []string
}

func ResolveInvitees(required, optional, owner []string, tr *Translator) ResolvedInvitees {
	out := ResolvedInvitees{Invitees: []CalendarInvitee{}, Errors: []string{}, Removed: []string{}}
	own := looseAddresses(owner)
	for _, group := range []struct {
		role      string
		addresses []string
	}{{InviteeRequired, required}, {InviteeOptional, optional}} {
		for _, raw := range group.addresses {
			address, ok := writeAddress(raw)
			if !ok {
				out.Errors = append(out.Errors, tr.T("msg.agenda.address_unreadable", StringParam("address", raw)))
				continue
			}
			if slices.Contains(own, address) {
				out.Removed = append(out.Removed, tr.T("msg.agenda.owner_removed", StringParam("address", address)))
				continue
			}
			at := slices.IndexFunc(out.Invitees, func(i CalendarInvitee) bool { return i.Address == address })
			if at < 0 {
				out.Invitees = append(out.Invitees, CalendarInvitee{Address: address, Role: group.role})
				continue
			}
			if role := out.Invitees[at].Role; role != group.role {
				out.Removed = append(out.Removed, tr.T("msg.agenda.already_invited", StringParam("address", address),
					StringParam("role", tr.Value(role))))
			}
		}
	}
	if len(out.Invitees) == 0 && len(out.Errors) == 0 {
		out.Errors = append(out.Errors, tr.M("msg.agenda.at_least_one_invitee"))
	}
	out.Invitees = SortInvitees(out.Invitees)
	return out
}

func DomainsOf(addresses []string) []string {
	domains := []string{}
	for _, address := range addresses {
		if domain, ok := writeDomain(address); ok {
			domains = append(domains, domain)
		}
	}
	slices.Sort(domains)
	return slices.Compact(domains)
}

// Warning to confirm, never a refusal; with no known domain, everyone counts as outside.
func InviteesOutside(invitees []CalendarInvitee, ownerDomains []string) []CalendarInvitee {
	domains := []string{}
	for _, domain := range ownerDomains {
		if domain = strings.TrimLeft(lowerText(strings.TrimFunc(domain, searchSpace)), "@"); domain != "" {
			domains = append(domains, domain)
		}
	}
	out := []CalendarInvitee{}
	for _, invitee := range invitees {
		if domain, ok := writeDomain(invitee.Address); !ok || !slices.Contains(domains, domain) {
			out = append(out, invitee)
		}
	}
	return out
}

// Two empty lists mean the same invitees; a changed role is a difference.
func CompareInvitees(declared, given []CalendarInvitee) (extra, missing []CalendarInvitee) {
	without := func(list, other []CalendarInvitee) []CalendarInvitee {
		out := []CalendarInvitee{}
		for _, invitee := range SortInvitees(list) {
			if !slices.Contains(other, invitee) {
				out = append(out, invitee)
			}
		}
		return out
	}
	return without(given, declared), without(declared, given)
}
