// A pre-flight, a proposal and a send belong to the client key that created them (#796): another key does not use
// them, and an approval that names one of them serves no other key. Pure: the creator and the caller arrive with the
// call.

package core

import (
	"regexp"
	"slices"
	"strconv"
)

// CodeCreatedByAnotherKey refuses a key the use of a row another key created, or that no key created.
const CodeCreatedByAnotherKey = "created_by_another_key"

// The tables whose rows have a creating key that is checked at their use.
const (
	OwnedPreflight = "preflight"
	OwnedProposal  = "proposition"
)

// KeyCaller is the client key that authenticated a call; the zero value is a call without one.
type KeyCaller struct {
	ID   int64
	Role string
}

// Unrestricted says the call governs: no key, or one of the `owner` or `admin` role. It uses any row, and acts under
// the mandates that name no key (key_scope.go).
func (c KeyCaller) Unrestricted() bool {
	return c.ID == 0 || c.Role == RoleOwner || c.Role == RoleAdmin
}

// RowCreator is the key that created a row, with its label; the zero value is a row without a creating key.
type RowCreator struct {
	KeyID int64
	Label string
}

// MayUseRow says whether by may use a row created by the key creator (0: none).
func MayUseRow(creator int64, by KeyCaller) bool { return by.Unrestricted() || creator == by.ID }

// MayRewriteEntry says whether by may rewrite the open note entry of a message into its own proposal: never another
// key's. An entry no key wrote holds nobody's proposal and is rewritten as before.
func MayRewriteEntry(creator int64, by KeyCaller) bool { return creator == 0 || MayUseRow(creator, by) }

// Designation is one pre-flight or proposal a text names.
type Designation struct {
	Table string
	ID    int64
}

// The written references, and nothing else: the word (PF, pre-flight, pré-vol; proposal, proposition), then its number,
// with marks between them and one of the ways to write "number". A text is never interpreted beyond these.
var designationPatterns = []struct {
	table   string
	pattern *regexp.Regexp
}{
	{OwnedPreflight, regexp.MustCompile(`(?i)\b(?:PF|pre[- ]?flights?|pr[ée][- ]?vols?)` + designationNumber)},
	{OwnedProposal, regexp.MustCompile(`(?i)\bpropos(?:al|ition)s?` + designationNumber)},
}

const (
	// designationMarks are what stands between the word and its number: blanks (the no-break ones included), short dashes,
	// a colon, `#`, `=`, brackets and Markdown marks. A comma or a full stop starts something else.
	designationMarks  = "[\\s\\x{00a0}\\x{202f}\\-\\x{2010}-\\x{2013}:#=()\\[\\]*_`]*"
	designationNumber = designationMarks + `(?:number|num[ée]ro|n[ro]\.?|n[°º.])?` + designationMarks + `(\d+)\b`
)

// DesignatedRows are the pre-flights and proposals the texts name, each once, pre-flights first.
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

// OwnershipRefusal is the refusal of a row the caller may not use; cited says an approval named it.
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

// DecisionRefusal is OwnershipRefusal for the answer to a proposal. A caller with a reach, an `owner` one included,
// is sent to a key without a reach: a role alone would not do.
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

// UseRefusal answers the use of a row, nil when it is allowed or left to the verb. found says the row is there; shown,
// that the reach of the key shows it, always true without a reach. A row a reach does not show is not told from a
// missing one: a target of the command is left to the verb, which answers it as not found, and an approval that names
// it gets the one refusal of an approval cited under a reach.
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
