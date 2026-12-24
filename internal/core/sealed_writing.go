// The two seal states before a write (#914). A full seal refuses every write. A reading-only seal lets only
// a new message or mail leave, on the owner's approval of its text and never on a mandate; replies, forwards,
// reactions and calendar writes stay refused.

package core

// The zero value is no seal.
type TargetSeal int

const (
	SealNone TargetSeal = iota
	SealReading
	SealFull
)

func SealOf(sealedAt string, writingAllowed bool) TargetSeal {
	switch {
	case !IsPersonSealed(sealedAt):
		return SealNone
	case writingAllowed:
		return SealReading
	}
	return SealFull
}

// The later seal date, since what was written before it stays hidden. False when the kept date already stands.
func MergedSealDate(kept, absorbed string) (string, bool) {
	keptAt, keptErr := ParseUTC(kept)
	absorbedAt, absorbedErr := ParseUTC(absorbed)
	if keptErr != nil || absorbedErr != nil || !absorbedAt.After(keptAt) {
		return "", false
	}
	return absorbed, true
}

// The seal would no longer cover the identifier once unlinked.
func SealedUnlinkRefusal(identityID, personID int64, tr *Translator) Refusal {
	refusal := sealedPersonRefusal(tr)
	refusal.Reason = tr.T("msg.identites.sealed_unlink", IntParam("id", identityID), IntParam("person", personID))
	return refusal
}

func SealStateName(writingAllowed bool) string {
	if writingAllowed {
		return "reading"
	}
	return "full"
}

func SealedWriteRefusals(seal TargetSeal, newText bool, tr *Translator) []Refusal {
	switch {
	case seal == SealNone || (seal == SealReading && newText):
		return []Refusal{}
	case seal == SealReading:
		refusal := sealedPersonRefusal(tr)
		refusal.Reason = tr.T("regles.sealed_new_text_only")
		return []Refusal{refusal}
	}
	return []Refusal{sealedPersonRefusal(tr)}
}

// Under a seal the automatic send becomes a proposal, so no mandate sends to a person sealed for reading.
func SealedSendMode(mode SendMode, seal TargetSeal) SendMode {
	if seal != SealNone && mode.Send == SendAuto {
		mode.Send = SendProposal
	}
	return mode
}
