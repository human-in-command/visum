package main

// unknownVerbHints names the command that does the job when an object gets a verb
// it does not have (#1326). The guessed command is still refused: only the fix
// line of the usage error changes.
//
// The list is written by hand on purpose. A hint that guessed at the wrong command
// would send an agent further away than no hint at all, so an entry is added here
// only once the command it names has been checked against the real help.
var unknownVerbHints = map[string]string{
	"checkpoint status": "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`",
	"checkpoint show":   "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`",
	"checkpoint run":    "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`",
	"checkpoint done":   "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`",
	"checkpoint open":   "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`",
	"message list":      "to find a message: `visum message search`",
	"delivery list":     "to see the sends with an unknown outcome: `visum delivery uncertain`",
	"register list":     "to read the decision log: `visum register show`",
}

// unknownVerbHint returns the fix for an unknown verb of an object, or "" when the
// pair is not in the list.
func unknownVerbHint(object, verb string) string {
	return unknownVerbHints[object+" "+verb]
}
