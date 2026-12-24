// Sealed persons: a person whose scelle_le is set may not be read, stored or sent to, whatever the
// mandates or the owner's approval. The seal is checked in code, not in prompts, so it refuses deterministically.

package core

import "strings"

// Sealed when the column holds the instant of the seal; empty when not.
func IsPersonSealed(sealedAt string) bool {
	return sealedAt != ""
}

func sealedPersonRefusal(tr *Translator) Refusal {
	return Refusal{Code: CodePersonSealed, RuleFirst: true, Rule: tr.T("rule_label.person_sealed_at"),
		Reason: tr.T("regles.personne_scellee")}
}

func sealedPersonRefusals(sealed bool, tr *Translator) []Refusal {
	if !sealed {
		return []Refusal{}
	}
	return []Refusal{sealedPersonRefusal(tr)}
}

// Addresses match case-insensitively and trimmed: a variant spelling must not bypass the seal.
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
