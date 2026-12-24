// The detail of a wake-up a checkpoint joins (visum#924): it names the checkpoint with its numbers of now, in the place
// of an earlier one, beside what the wake-up already said.
package core

import (
	"regexp"
	"slices"
	"strings"
)

// JoinCheckpointDetail is previous with the checkpoint detail written after what is not a checkpoint.
func JoinCheckpointDetail(previous, checkpoint string, tr *Translator) string {
	// the sentence of a checkpoint, its two parts left blank, so that an earlier one is told from the rest
	around := strings.Split(tr.T("msg.regles.wakeup_checkpoint", StringParam("point", "\x00"),
		StringParam("parts", "\x00")), "\x00")
	if len(around) != 3 {
		return checkpoint
	}
	earlier := regexp.MustCompile("^" + regexp.QuoteMeta(around[0]) + `\d{1,2}h(\d{2})?` + regexp.QuoteMeta(around[1]) +
		`.*` + regexp.QuoteMeta(around[2]) + "$")
	parts := []string{}
	if previous != "" {
		parts = slices.DeleteFunc(strings.Split(previous, " ; "), earlier.MatchString)
	}
	return strings.Join(append(parts, checkpoint), " ; ")
}
