// The two states of a seal before a write (#914). A full seal refuses every write. A seal of the reading only lets a
// new message or mail leave, on the owner's approval of its text and never on a mandate; a reply, a forward, a
// reaction and a calendar write stay refused.

package core

// TargetSeal is what the seals of the persons a write reaches allow. The zero value is no seal.
type TargetSeal int

// The seals of a target, from none to the strictest.
const (
	SealNone TargetSeal = iota
	SealReading
	SealFull
)

// SealOf is the seal a person row holds: its `scelle_le` and `scelle_ecriture`. Pure.
func SealOf(sealedAt string, writingAllowed bool) TargetSeal {
	switch {
	case !IsPersonSealed(sealedAt):
		return SealNone
	case writingAllowed:
		return SealReading
	}
	return SealFull
}

// MergedSealDate answers the `scelle_le` a kept person takes over when both merged persons are sealed: the later
// one, since what was written before it stays hidden. False when the kept date already stands. Pure.
func MergedSealDate(kept, absorbed string) (string, bool) {
	keptAt, keptErr := ParseUTC(kept)
	absorbedAt, absorbedErr := ParseUTC(absorbed)
	if keptErr != nil || absorbedErr != nil || !absorbedAt.After(keptAt) {
		return "", false
	}
	return absorbed, true
}

// SealedUnlinkRefusal refuses unlinking an identifier of a sealed person: the seal would no longer cover it. Pure.
func SealedUnlinkRefusal(identityID, personID int64, tr *Translator) Refusal {
	refusal := sealedPersonRefusal(tr)
	refusal.Reason = tr.T("msg.identites.sealed_unlink", IntParam("id", identityID), IntParam("person", personID))
	return refusal
}

// SealStateName is how `person show` names the seal of a sealed person. Pure.
func SealStateName(writingAllowed bool) string {
	if writingAllowed {
		return "reading"
	}
	return "full"
}

// SealedWriteRefusals are the refusals the seal alone gives a write: newText says it is a new message or mail, and
// neither a reply, a forward, a reaction nor a calendar write. Pure.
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

// SealedSendMode is the send mode under a seal of the target: the automatic way becomes the proposal one, so that no
// mandate sends to a person sealed for reading. Pure.
func SealedSendMode(mode SendMode, seal TargetSeal) SendMode {
	if seal != SealNone && mode.Send == SendAuto {
		mode.Send = SendProposal
	}
	return mode
}
