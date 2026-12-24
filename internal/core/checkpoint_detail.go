package core

import (
	"regexp"
	"slices"
	"strings"
)

var checkpointSegment = regexp.MustCompile(`\d{1,2}h(\d{2})?\b.*\b\w+=\d+`)

// For a limited key reading a wake-up that is not its own: the checkpoint numbers count conversations it may not reach.
func WithoutCheckpointDetail(detail string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(detail, " ; "), checkpointSegment.MatchString), " ; ")
}

func JoinCheckpointDetail(previous, checkpoint string, tr *Translator) string {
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
