// Pure decision rules for validating and refusing style lines (ported from `style_valider` and
// `style_refuser` of `assistant/services_style.py`): state-conflict checks, merging `--correct`
// overrides onto a proposal (dropping stale examples unless explicitly corrected), and the explicit
// approval guardrail. Pure: no database, no clock, no I/O.

package core

import "strings"

// StyleSourceOwner and StyleTrustHigh are the stored source and default validated trust of an
// owner-decided style row, shared with Python byte for byte.
const (
	StyleSourceOwner = "dit_titulaire" //nolint:misspell // stored source value, shared with Python
	StyleTrustHigh   = "haute"         //nolint:misspell // stored trust value, shared with Python
)

// CheckStyleValidatable refuses validating a style row that is already closed or not proposed
// (`style_valider` state conflict).
func CheckStyleValidatable(line StyleLine, tr *Translator) error {
	tr = translatorOrEnglish(tr)
	if line.ValidTo == "" && line.Status == StyleStatusProposed {
		return nil
	}
	closeSuffix := ""
	if line.ValidTo != "" {
		closeSuffix = tr.T("msg.services_style.closed_suffix")
	}
	return &AppError{
		Code: codeStateConflict,
		Reason: tr.T("msg.services_style.only_proposal_validatable",
			IntParam("id", line.ID),
			StringParam("statut", line.Status), //nolint:misspell // message parameter name, shared with Python
			StringParam("close", closeSuffix)),
	}
}

// CheckStyleRefusable refuses declining a style row that is already closed or already refused
// (`style_refuser` state conflict).
func CheckStyleRefusable(line StyleLine, tr *Translator) error {
	tr = translatorOrEnglish(tr)
	if line.ValidTo == "" && line.Status != StyleStatusRefused {
		return nil
	}
	return &AppError{
		Code:   codeStateConflict,
		Reason: tr.T("msg.services_style.already_closed", IntParam("id", line.ID)),
	}
}

// StyleApplyCorrections parses `--correct` items, merges them onto an existing proposal (dropping
// existing examples unless `--correct` explicitly replaces them), validates the merged proposal,
// and returns the normalized values ready for storage. When no correction items are given, it
// returns hasCorrections=false without error.
func StyleApplyCorrections(line StyleLine, rawItems []string, tr *Translator) (bool, StyleProposalValues, error) {
	if len(rawItems) == 0 {
		return false, StyleProposalValues{}, nil
	}
	tr = translatorOrEnglish(tr)
	corr, err := ParseStyleCorrections(rawItems, tr)
	if err != nil {
		return false, StyleProposalValues{}, &AppError{Code: "usage", Reason: err.Error()}
	}
	prop := styleProposalFromLine(line)
	applyCorrectionsToProposal(&prop, corr)
	if ok, errs := ValidateStyleProposal(prop, tr); !ok {
		return false, StyleProposalValues{}, &AppError{
			Code: "usage",
			Reason: tr.T("msg.services_style.invalid_corrections",
				StringParam("erreurs", strings.Join(errs, tr.ListSeparator()))), //nolint:misspell // message parameter name, shared with Python
		}
	}
	trust := StyleTrustHigh
	if corr.Trust != nil {
		trust = *corr.Trust
	}
	prop.Trust = &trust
	return true, NormalizeStyleProposal(prop), nil
}

// RequireStyleApprovalID enforces the explicit owner-approval guardrail before any style validation
// write (`if not parole_id: raise Refus("parole_absente", ...)`).
func RequireStyleApprovalID(approvalID int64, tr *Translator) error {
	if approvalID > 0 {
		return nil
	}
	tr = translatorOrEnglish(tr)
	return NewRefusals(Refusal{
		Code:   CodeApprovalMissing,
		Reason: tr.T("refus.style.parole_absente"),
		Rule:   tr.T("regle.style_valide"),
	})
}

func styleProposalFromLine(line StyleLine) StyleProposal {
	prop := StyleProposal{Person: "x", HasPerson: true}
	if line.AddressForm != "" {
		v := line.AddressForm
		prop.AddressForm = &v
	}
	if line.Register != "" {
		v := line.Register
		prop.Register = &v
	}
	if line.Length != "" {
		v := line.Length
		prop.Length = &v
	}
	if line.Emojis != "" {
		v := line.Emojis
		prop.Emojis = &v
	}
	if line.Trust != "" {
		v := line.Trust
		prop.Trust = &v
	}
	prop.Opening = line.Opening
	prop.Closing = line.Closing
	prop.Language = line.Language
	prop.Notes = line.Notes
	return prop
}

func applyCorrectionsToProposal(prop *StyleProposal, corr StyleCorrections) {
	if corr.AddressForm != nil {
		prop.AddressForm = corr.AddressForm
	}
	if corr.Register != nil {
		prop.Register = corr.Register
	}
	if corr.Length != nil {
		prop.Length = corr.Length
	}
	if corr.Emojis != nil {
		prop.Emojis = corr.Emojis
	}
	if corr.Trust != nil {
		prop.Trust = corr.Trust
	}
	if corr.Opening != nil {
		prop.Opening = corr.Opening
	}
	if corr.Closing != nil {
		prop.Closing = corr.Closing
	}
	if corr.Language != nil {
		prop.Language = corr.Language
	}
	if corr.Notes != nil {
		prop.Notes = corr.Notes
	}
	if corr.HasExamples {
		prop.HasExamples = true
		prop.Examples = corr.Examples
		prop.ExamplesValid = true
	}
}
