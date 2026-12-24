// Recipients of an outgoing mail: always declared, never taken from the original mail or the blocklist. Pure.
// An address that leaves is read more strictly than a displayed one: well formed, valid UTF-8,
// with no Unicode space nor control character.

package core

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func writeAddress(address string) (string, bool) {
	normalized := lowerText(strings.TrimFunc(address, searchSpace))
	if !utf8.ValidString(address) || strings.ContainsFunc(normalized, func(r rune) bool {
		return searchSpace(r) || unicode.IsControl(r)
	}) {
		return "", false
	}
	if strings.HasSuffix(normalized, ".") || !mailAddressPattern.MatchString(normalized) {
		return "", false
	}
	return normalized, true
}

func writeDomain(address string) (string, bool) {
	normalized, ok := writeAddress(address)
	if !ok {
		return "", false
	}
	return normalized[strings.LastIndexByte(normalized, '@')+1:], true
}

func writeAddresses(addresses []string) (readable []string, unreadable string, ok bool) {
	readable = []string{}
	for _, raw := range addresses {
		address, valid := writeAddress(raw)
		if !valid {
			return nil, raw, false
		}
		if !slices.Contains(readable, address) {
			readable = append(readable, address)
		}
	}
	return readable, "", true
}

func looseAddresses(addresses []string) []string {
	out := []string{}
	for _, address := range addresses {
		if key := lowerText(strings.TrimFunc(address, searchSpace)); key != "" {
			out = append(out, key)
		}
	}
	return out
}

type OriginalMail struct {
	ID         int64
	AuthorMail string
	FromOwner  bool
	Subject    string
}

// Original is nil for a new mail.
type MailDraftRecipients struct {
	Operation string
	Original  *OriginalMail
	Declared  MailRecipients
	Owner     []string
}

// With an error the lists must not be used.
type ResolvedRecipients struct {
	MailRecipients
	Errors  []string
	Removed []string
}

// Never the original's other recipients nor an inherited blind copy: no leak.
func ResolveMailRecipients(draft MailDraftRecipients, tr *Translator) ResolvedRecipients {
	out := ResolvedRecipients{Errors: []string{}, Removed: []string{}}
	fail := func(reason string) ResolvedRecipients {
		return ResolvedRecipients{Errors: []string{reason}, Removed: []string{}}
	}
	if !slices.Contains(MailOperations, draft.Operation) {
		return fail(tr.T("msg.mail.unknown_operation", StringParam("operation", PythonRepr(draft.Operation))))
	}
	lists := [3][]string{}
	for i, declared := range [][]string{draft.Declared.To, draft.Declared.Cc, draft.Declared.Bcc} {
		list, unreadable, ok := writeAddresses(declared)
		if !ok {
			return fail(tr.T("msg.mail.unreadable_address", StringParam("adresse", PythonRepr(unreadable))))
		}
		lists[i] = list
	}
	to, owner := lists[0], looseAddresses(draft.Owner)
	if draft.Operation == MailReply && len(to) == 0 {
		sender, readable := "", false
		if draft.Original != nil && !draft.Original.FromOwner {
			sender, readable = writeAddress(draft.Original.AuthorMail)
		}
		if !readable || slices.Contains(owner, sender) {
			out.Errors = append(out.Errors, tr.T("msg.mail.reply_without_to"))
		} else {
			to = []string{sender}
		}
	}
	if len(to) == 0 && len(out.Errors) == 0 {
		out.Errors = append(out.Errors, tr.T("msg.mail.to_required"))
	}
	keep := func(list, visible []string, ownerKey, visibleKey string) []string {
		kept := []string{}
		for _, address := range list {
			param := StringParam("adresse", address)
			switch {
			case slices.Contains(owner, address):
				out.Removed = append(out.Removed, tr.T(ownerKey, param))
			case slices.Contains(visible, address):
				out.Removed = append(out.Removed, tr.T(visibleKey, param))
			default:
				kept = append(kept, address)
			}
		}
		return kept
	}
	out.To = to
	out.Cc = keep(lists[1], to, "msg.mail.owner_removed_from_cc", "msg.mail.already_in_to")
	out.Bcc = keep(lists[2], slices.Concat(to, out.Cc), "msg.mail.owner_removed_from_bcc", "msg.mail.already_visible")
	return out
}

func writeBlocklist(patterns []string) []string {
	out := []string{}
	for _, pattern := range patterns {
		for _, part := range strings.FieldsFunc(lowerText(pattern), func(r rune) bool {
			return r == ',' || r == ';' || searchSpace(r)
		}) {
			domain := strings.TrimLeft(part, "@")
			if domain == "" {
				continue
			}
			if strings.Contains(domain, "@") || domain == part {
				out = append(out, domain)
				continue
			}
			out = append(out, "@"+domain)
		}
	}
	return out
}

func BlocklistRefusals(recipients MailRecipients, patterns []string, tr *Translator) []Refusal {
	refusals := []Refusal{}
	recipients = MailRecipients{To: looseAddresses(recipients.To), Cc: looseAddresses(recipients.Cc), Bcc: looseAddresses(recipients.Bcc)}
	for _, hit := range BlocklistHits(recipients, writeBlocklist(patterns)) {
		refusals = append(refusals, Refusal{Code: CodeRecipientForbidden, RuleFirst: true, Rule: tr.T("msg.mail.rule_blocklist"),
			Reason: tr.T("msg.mail.blocklisted", StringParam("adresse", hit.Address), StringParam("motif", hit.Pattern))})
	}
	return refusals
}

func ForbiddenRecipients(recipients MailRecipients, patterns []string) []string {
	out := []string{}
	for _, hit := range BlocklistHits(recipients, writeBlocklist(patterns)) {
		out = append(out, hit.Address)
	}
	return out
}

type RecipientGap struct {
	Role    string
	Extra   []string
	Missing []string
}

// An unreadable address is kept as written, so it can only count as one too many.
func comparedAddresses(addresses []string) []string {
	out := []string{}
	for _, address := range addresses {
		key, ok := writeAddress(address)
		if !ok {
			key = lowerText(strings.TrimFunc(address, searchSpace))
		}
		out = append(out, key)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// A blind copy nobody declared is one too many.
func CompareMailRecipients(declared, actual MailRecipients) []RecipientGap {
	gaps := []RecipientGap{}
	without := func(list, other []string) []string {
		out := []string{}
		for _, address := range list {
			if !slices.Contains(other, address) {
				out = append(out, address)
			}
		}
		return out
	}
	for _, role := range []struct {
		name             string
		declared, actual []string
	}{{"to", declared.To, actual.To}, {"cc", declared.Cc, actual.Cc}, {"bcc", declared.Bcc, actual.Bcc}} {
		want, got := comparedAddresses(role.declared), comparedAddresses(role.actual)
		if !slices.Equal(want, got) {
			gaps = append(gaps, RecipientGap{Role: role.name, Extra: without(got, want), Missing: without(want, got)})
		}
	}
	return gaps
}

func DescribeRecipientGap(declared, actual MailRecipients, tr *Translator) string {
	list := func(addresses []string) string {
		if len(addresses) == 0 {
			return "-"
		}
		sorted := slices.Clone(addresses)
		slices.Sort(sorted)
		return strings.Join(sorted, ",")
	}
	lists := func(r MailRecipients) string {
		return "to=" + list(r.To) + " cc=" + list(r.Cc) + " bcc=" + list(r.Bcc)
	}
	return tr.T("msg.mail.declared_vs_draft", StringParam("declares", lists(declared)), StringParam("brouillon", lists(actual)))
}
