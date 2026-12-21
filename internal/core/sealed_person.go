// Sealed persons: a person whose `scelle_le` column is set may not be read, stored, or sent to, whatever the
// mandates or the owner's approval. This file holds the pure predicate on the stored value and the refusal builder
// every outbound guardrail (chat, mail, reaction, first contact) reuses: the seal is checked in code, not in
// prompts, and refuses deterministically.

package core

import "strings"

// IsPersonSealed reports whether a person is sealed, from the `scelle_le` value the caller read: a person is sealed
// when that column holds the instant of the seal. Pure.
func IsPersonSealed(sealedAt string) bool {
	return sealedAt != ""
}

// sealedPersonRule is the rule every sealed-person refusal names: the column that holds the seal.
const sealedPersonRule = "personne.scelle_le"

// sealedPersonRefusal is the refusal of any outbound write, read, or storage targeting a sealed person: always the
// same code, the same rule, and a reason the locale holds. It stands first among the refusals of the call.
func sealedPersonRefusal(tr *Translator) Refusal {
	return Refusal{Code: CodePersonSealed, RuleFirst: true, Rule: sealedPersonRule,
		Reason: tr.T("regles.personne_scellee")}
}

// sealedPersonRefusals answers the sealed-person refusal when sealed says the target of the call is sealed, nothing
// otherwise: the callers that know nothing of the seal keep their answer untouched.
func sealedPersonRefusals(sealed bool, tr *Translator) []Refusal {
	if !sealed {
		return []Refusal{}
	}
	return []Refusal{sealedPersonRefusal(tr)}
}

// sealedMailRefusals answers the sealed-person refusal when one of the recipients of a mail is sealed, nothing
// otherwise. Address matching is case-insensitive and trims surrounding spaces.
func sealedMailRefusals(recipients MailRecipients, sealed []string, tr *Translator) []Refusal {
	for _, list := range [][]string{recipients.To, recipients.Cc, recipients.Bcc} {
		for _, address := range list {
			trimmed := strings.TrimSpace(address)
			for _, s := range sealed {
				if trimmed != "" && strings.EqualFold(trimmed, strings.TrimSpace(s)) {
					return []Refusal{sealedPersonRefusal(tr)}
				}
			}
		}
	}
	return []Refusal{}
}
