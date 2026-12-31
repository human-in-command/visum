// A pre-flight, a proposal and a send belong to the client key that created them (#796): no other key uses them.

package core

import (
	"regexp"
	"slices"
	"strconv"
)

const CodeCreatedByAnotherKey = "created_by_another_key"

const (
	OwnedPreflight = "preflight"
	OwnedProposal  = "proposition"
)

// The zero value is a call without a key.
type KeyCaller struct {
	ID   int64
	Role string
}

func (c KeyCaller) Unrestricted() bool {
	return c.ID == 0 || c.Role == RoleOwner || c.Role == RoleAdmin
}

// The zero value is a row without a creating key.
type RowCreator struct {
	KeyID int64
	Label string
}

// Creator 0 means no key created the row.
func MayUseRow(creator int64, by KeyCaller) bool { return by.Unrestricted() || creator == by.ID }

// Never another key's proposal; an entry no key wrote is rewritten as before.
func MayRewriteEntry(creator int64, by KeyCaller) bool { return creator == 0 || MayUseRow(creator, by) }

type OutdatedDraft struct {
	ID      int64
	Creator int64
	Group   bool
	By      string
	At      string
}

func MayDropDraft(creator int64, by KeyCaller) bool {
	return by.Unrestricted() || (RoleAllows(by.Role, ClassDraft) && MayUseRow(creator, by))
}

func OutdatedDraftLine(d OutdatedDraft, by KeyCaller, tr *Translator) string {
	key := "msg.services_brouillon.outdated"
	if d.Group {
		key = "msg.services_brouillon.group"
	}
	params := []Param{StringParam("par", d.By), StringParam("le", d.At), IntParam("id", d.ID)}
	if MayDropDraft(d.Creator, by) {
		return tr.M(key, params...)
	}
	who := "msg.services_brouillon.drop_by_owner"
	if d.Creator != 0 && d.Creator != by.ID {
		who = "msg.services_brouillon.drop_by_owner_or_creator"
	}
	return tr.M(key+"_kept", append(params, StringParam("qui", tr.T(who)))...)
}

type Designation struct {
	Table string
	ID    int64
}

// Only these written references count; a text is never read beyond them.
var designationPatterns = []struct {
	table   string
	pattern *regexp.Regexp
}{
	{OwnedPreflight, regexp.MustCompile(`(?i)\b(?:PF|pre[- ]?flights?|pr[ée][- ]?vols?)` + designationNumber)},
	{OwnedProposal, regexp.MustCompile(`(?i)\bpropos(?:al|ition)s?` + designationNumber)},
}

const (
	designationMarks  = "[\\s\\x{00a0}\\x{202f}\\-\\x{2010}-\\x{2013}:#=()\\[\\]*_`]*"
	designationNumber = designationMarks + `(?:number|num[ée]ro|n[ro]\.?|n[°º.])?` + designationMarks + `(\d+)\b`
)

func DesignatedRows(texts ...string) []Designation {
	var out []Designation
	for _, p := range designationPatterns {
		for _, text := range texts {
			for _, match := range p.pattern.FindAllStringSubmatch(text, -1) {
				id, err := strconv.ParseInt(match[1], 10, 64)
				if d := (Designation{Table: p.table, ID: id}); err == nil && !slices.Contains(out, d) {
					out = append(out, d)
				}
			}
		}
	}
	return out
}

func OwnershipRefusal(row Designation, creator RowCreator, cited bool, tr *Translator) Refusal {
	ref := tr.T("msg.client_key.row_proposal", IntParam("id", row.ID))
	if row.Table == OwnedPreflight {
		ref = tr.T("msg.client_key.row_preflight", StringParam("ref", PreflightReference(row.ID)))
	}
	reason, fix := "msg.client_key.row_of_another", "msg.client_key.row_of_another_fix"
	if creator.KeyID == 0 {
		reason, fix = "msg.client_key.row_without_creator", "msg.client_key.row_without_creator_fix"
	}
	params := []Param{StringParam("row", ref), StringParam("label", creator.Label)}
	text := tr.T(reason, params...)
	if cited {
		text = tr.T("msg.client_key.row_cited", StringParam("reason", text))
	}
	remedy := tr.T(fix, params...)
	return Refusal{Code: CodeCreatedByAnotherKey, Reason: text, Fix: &remedy}
}

// A role alone does not pass: a caller with a reach, owner included, is sent to a key without one.
func DecisionRefusal(row Designation, creator RowCreator, limited bool, tr *Translator) Refusal {
	refusal := OwnershipRefusal(row, creator, false, tr)
	if !limited {
		return refusal
	}
	fix := tr.T("msg.client_key.row_of_another_fix_reach", StringParam("label", creator.Label))
	if creator.KeyID == 0 {
		refusal.Reason = tr.T("msg.client_key.row_without_creator_reach",
			StringParam("row", tr.T("msg.client_key.row_proposal", IntParam("id", row.ID))))
		fix = tr.T("msg.client_key.row_without_creator_fix_reach")
	}
	refusal.Fix = &fix
	return refusal
}

// A row the key's reach does not show is answered as missing, never as refused.
func UseRefusal(row Designation, creator RowCreator, found, shown, cited bool, by KeyCaller, step ApprovalStep,
	tr *Translator) error {
	switch {
	case by.Unrestricted():
		return nil
	case !shown && cited:
		return ScopedApprovalRefusal(step, tr)
	case !shown || !found || MayUseRow(creator.KeyID, by):
		return nil
	}
	return NewRefusals(OwnershipRefusal(row, creator, cited, tr))
}
