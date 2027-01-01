package core

import "time"

const ownerAnswerFloor = 8 * time.Second

func answeredAtOnce(confirmedAt, now string) bool {
	confirmed, err := ParseUTC(confirmedAt)
	if err != nil {
		return false
	}
	at, err := ParseUTC(now)
	if err != nil {
		return false
	}
	elapsed := at.Sub(confirmed)
	return elapsed >= 0 && elapsed < ownerAnswerFloor
}

func CheckAnswerAwaited(confirmedAt, now string, tr *Translator) error {
	if !answeredAtOnce(confirmedAt, now) {
		return nil
	}
	fix := tr.T("refus.parole.non_attendue_fix")
	return NewRefusals(Refusal{Code: CodeAnswerNotAwaited, Rule: tr.T("regle.parole_liaison"),
		Reason: tr.T("refus.parole.non_attendue"), Fix: &fix})
}
