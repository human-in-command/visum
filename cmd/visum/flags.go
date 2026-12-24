// The shared reading of one command line for the native commands: the leaf option parser of the first
// native commands (setting, demo, state, wakeup, checkpoint, to-handle, welcome) and the group-verb
// reader, both reproducing the failures the Python parser prints for a malformed call. The general
// declarative parser used by the read-only families lives in dispatch_read.go.
package main

import (
	"strings"
)

// looksLikeOption reports whether a token reads as an option rather than a value: it starts with - and
// is not a negative number, which the Python parser still takes as a positional value.
func looksLikeOption(token string) bool {
	return strings.HasPrefix(token, "-") && token != "-" && !isNegativeNumber(token)
}

// isNegativeNumber reports whether a token is a plain negative number (-5, -1.5).
func isNegativeNumber(token string) bool {
	if len(token) < 2 || token[0] != '-' {
		return false
	}
	seenDigit, seenDot := false, false
	for _, ch := range token[1:] {
		switch {
		case ch >= '0' && ch <= '9':
			seenDigit = true
		case ch == '.' && !seenDot:
			seenDot = true
		default:
			return false
		}
	}
	return seenDigit
}

// leafSpec declares the value options one native command accepts after its verb.
type leafSpec struct {
	allowSpace      bool
	allowDir        bool
	allowForce      bool
	allowTwoSpaces  bool
	allowReceive    bool // --receive and --text with a value (demo)
	allowAll        bool
	allowLimit      bool
	allowCheckpoint bool // --checkpoint with an optional value
	allowWhy        bool // --why with one or more values
	allowMessages   bool // --messages flag
	allowAwaiting   bool // --awaiting-reply flag
	allowSince      bool // --since with a value
	allowShort      bool // --short flag
	allowNotify     bool // --notify flag (health: the alert of a degraded collection)
	allowApproval   bool // --approval with a value
}

// leafParse is the reading of the tokens after a native command word.
type leafParse struct {
	globals       globalOpts
	positionals   []string
	unknown       []string // option-like tokens the command does not accept
	space         string
	spaceSet      bool
	dir           string
	dirSet        bool
	force         bool
	twoSpaces     bool
	receive       string
	text          string
	all           bool
	limit         string
	limitSet      bool
	checkpoint    string
	checkpointSet bool
	why           []string
	whyMissing    bool // --why stood with no value at all
	messages      bool
	awaiting      bool
	since         string
	sinceSet      bool
	short         bool
	notify        bool
	approval      string
	approvalSet   bool
	help          bool   // -h or --help stood in option position: the caller hands the line to Python
	missingOpt    string // a value option left without its value ("--space", "--db", ...)
	invalidAs     string // an --as value outside the closed list
}

// parseLeaf reads tokens (after the command word, or after the verb of setting) against spec. before
// holds the globals read before the command; the same globals are accepted again here and win.
func parseLeaf(tokens []string, before globalOpts, spec leafSpec) leafParse {
	parsed := leafParse{globals: before}
	afterDash := false
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if afterDash {
			parsed.positionals = append(parsed.positionals, token)
			continue
		}
		switch {
		case token == "--":
			afterDash = true
		case token == "-h" || token == "--help":
			parsed.help = true
			return parsed
		case token == "--json":
			parsed.globals.json = true
		case spec.allowCheckpoint && token == "--checkpoint":
			parsed.checkpoint = "current"
			parsed.checkpointSet = true
			if value, consumed := optionValue(tokens, i); consumed {
				parsed.checkpoint = value
				i++
			}
		case spec.allowWhy && token == "--why":
			parsed.whyMissing = true
			for i+1 < len(tokens) && !looksLikeOption(tokens[i+1]) {
				i++
				parsed.why = append(parsed.why, tokens[i])
				parsed.whyMissing = false
			}
		case spec.allowMessages && token == "--messages":
			parsed.messages = true
		case spec.allowAwaiting && token == "--awaiting-reply":
			parsed.awaiting = true
		case spec.allowShort && token == "--short":
			parsed.short = true
		case spec.allowNotify && token == "--notify":
			parsed.notify = true
		case token == "--db" || token == "--as" || token == "--client-key" ||
			(spec.allowSpace && token == "--space") ||
			(spec.allowDir && token == "--dir") ||
			(spec.allowSince && token == "--since") ||
			(spec.allowReceive && (token == "--receive" || token == "--text")) ||
			(spec.allowLimit && token == "--limit") ||
			(spec.allowApproval && token == "--approval"):
			value, consumed := optionValue(tokens, i)
			if !consumed {
				parsed.missingOpt = token
				return parsed
			}
			i++ // the value is consumed: the loop step moves past it
			applyValueOption(&parsed, token, value)
		case strings.HasPrefix(token, "--db="):
			parsed.globals.db = strings.TrimPrefix(token, "--db=")
		case strings.HasPrefix(token, "--as="):
			applyActor(&parsed, strings.TrimPrefix(token, "--as="))
		case strings.HasPrefix(token, "--client-key="):
			parsed.globals.clientKey = strings.TrimPrefix(token, "--client-key=")
		case spec.allowSpace && strings.HasPrefix(token, "--space="):
			parsed.space, parsed.spaceSet = strings.TrimPrefix(token, "--space="), true
		case spec.allowDir && strings.HasPrefix(token, "--dir="):
			parsed.dir = strings.TrimPrefix(token, "--dir=")
			parsed.dirSet = true
		case spec.allowForce && token == "--force":
			parsed.force = true
		case spec.allowTwoSpaces && token == "--two-spaces":
			parsed.twoSpaces = true
		case spec.allowReceive && strings.HasPrefix(token, "--receive="):
			parsed.receive = strings.TrimPrefix(token, "--receive=")
		case spec.allowReceive && strings.HasPrefix(token, "--text="):
			parsed.text = strings.TrimPrefix(token, "--text=")
		case spec.allowAll && token == "--all":
			parsed.all = true
		case spec.allowLimit && strings.HasPrefix(token, "--limit="):
			parsed.limit = strings.TrimPrefix(token, "--limit=")
			parsed.limitSet = true
		case spec.allowCheckpoint && strings.HasPrefix(token, "--checkpoint="):
			parsed.checkpoint = strings.TrimPrefix(token, "--checkpoint=")
			parsed.checkpointSet = true
		case spec.allowSince && strings.HasPrefix(token, "--since="):
			parsed.since = strings.TrimPrefix(token, "--since=")
			parsed.sinceSet = true
		case spec.allowApproval && strings.HasPrefix(token, "--approval="):
			parsed.approval = strings.TrimPrefix(token, "--approval=")
			parsed.approvalSet = true
		case looksLikeOption(token):
			parsed.unknown = append(parsed.unknown, token)
		default:
			parsed.positionals = append(parsed.positionals, token)
		}
	}
	return parsed
}

// optionValue is the value of the option at index i: the next token, unless there is none or it reads
// as an option. The second result is false when the value is absent.
func optionValue(tokens []string, i int) (string, bool) {
	if i+1 >= len(tokens) || looksLikeOption(tokens[i+1]) {
		return "", false
	}
	return tokens[i+1], true
}

// applyValueOption stores the value of --db, --as, --space or --dir.
func applyValueOption(parsed *leafParse, option, value string) {
	switch option {
	case "--receive":
		parsed.receive = value
	case "--text":
		parsed.text = value
	case "--db":
		parsed.globals.db = value
	case "--as":
		applyActor(parsed, value)
	case "--client-key":
		parsed.globals.clientKey = value
	case "--space":
		parsed.space, parsed.spaceSet = value, true
	case "--dir":
		parsed.dir = value
		parsed.dirSet = true
	case "--limit":
		parsed.limit = value
		parsed.limitSet = true
	case "--since":
		parsed.since = value
		parsed.sinceSet = true
	case "--approval":
		parsed.approval = value
		parsed.approvalSet = true
	}
}

// applyActor records an --as value, or its refusal.
func applyActor(parsed *leafParse, value string) {
	if internal, ok := actorByEnglish[value]; ok {
		parsed.globals.actor = internal
	} else {
		parsed.invalidAs = value
	}
}

// unrecognizedReason joins the tokens a call carries beyond what its command accepts.
func unrecognizedReason(tokens []string) string {
	return "unrecognized arguments: " + strings.Join(tokens, " ")
}

// groupVerb is the reading of the tokens between a group command word and its verb.
type groupVerb struct {
	verb       string
	at         int // index of the verb in the tokens, -1 when there is none
	globals    globalOpts
	unknown    []string // option-like tokens before the verb the group does not accept
	help       bool     // -h or --help stood before the verb: the caller hands the line to Python
	missingOpt string   // a value option left without its value ("--db", "--as", ...)
	invalidAs  string   // an --as value outside the closed list
}

// readGroupVerb reads up to the verb of a group command: global options stand there too, -h hands
// the line to Python, and anything else option-like is collected for the caller to refuse.
func readGroupVerb(rest []string, before globalOpts) groupVerb {
	parsed := groupVerb{at: -1, globals: before}
	afterDash := false
	for i := 0; i < len(rest); i++ {
		token := rest[i]
		if !afterDash && token == "--" {
			afterDash = true
			continue
		}
		if !afterDash && (token == "-h" || token == "--help") {
			parsed.help = true
			return parsed
		}
		if !afterDash && isGroupGlobal(token) {
			value, consumed, missing := groupGlobalValue(token, rest, i)
			if missing != "" {
				parsed.missingOpt = token
				return parsed
			}
			if consumed {
				i++
			}
			applyGroupGlobal(&parsed.globals, token, value)
			if token == "--as" || strings.HasPrefix(token, "--as=") {
				candidate := value
				if strings.HasPrefix(token, "--as=") {
					candidate = strings.TrimPrefix(token, "--as=")
				}
				if _, ok := actorByEnglish[candidate]; !ok {
					parsed.invalidAs = candidate
				}
			}
			continue
		}
		if !afterDash && looksLikeOption(token) {
			parsed.unknown = append(parsed.unknown, token)
			continue
		}
		parsed.verb = token
		parsed.at = i
		return parsed
	}
	return parsed
}

// isGroupGlobal reports whether token is a global option read before a verb.
func isGroupGlobal(token string) bool {
	switch token {
	case "--json", "--db", "--as", "--client-key":
		return true
	}
	return strings.HasPrefix(token, "--db=") || strings.HasPrefix(token, "--as=") ||
		strings.HasPrefix(token, "--client-key=")
}

// groupGlobalValue reads the value of a global option before a verb.
func groupGlobalValue(token string, tokens []string, i int) (string, bool, string) {
	if strings.HasPrefix(token, "--db=") {
		return strings.TrimPrefix(token, "--db="), false, ""
	}
	if strings.HasPrefix(token, "--as=") {
		return strings.TrimPrefix(token, "--as="), false, ""
	}
	if strings.HasPrefix(token, "--client-key=") {
		return strings.TrimPrefix(token, "--client-key="), false, ""
	}
	if token == "--json" {
		return "", false, ""
	}
	value, ok := optionValue(tokens, i)
	if !ok {
		return "", false, token
	}
	return value, true, ""
}

// applyGroupGlobal records one global option read before a verb.
func applyGroupGlobal(opts *globalOpts, token, value string) {
	switch {
	case token == "--json":
		opts.json = true
	case token == "--db" || strings.HasPrefix(token, "--db="):
		opts.db = value
	case token == "--as" || strings.HasPrefix(token, "--as="):
		if internal, ok := actorByEnglish[value]; ok {
			opts.actor = internal
		}
	case token == "--client-key" || strings.HasPrefix(token, "--client-key="):
		opts.clientKey = value
	}
}
