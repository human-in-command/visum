package main

import (
	"strings"
)

func looksLikeOption(token string) bool {
	return strings.HasPrefix(token, "-") && token != "-" && !isNegativeNumber(token)
}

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

type leafSpec struct {
	allowSpace      bool
	allowDir        bool
	allowForce      bool
	allowTwoSpaces  bool
	allowReceive    bool
	allowAll        bool
	allowLimit      bool
	allowCheckpoint bool
	allowWhy        bool
	allowMessages   bool
	allowAwaiting   bool
	allowSince      bool
	allowShort      bool
	allowNotify     bool
	allowApproval   bool
}

type leafParse struct {
	globals       globalOpts
	positionals   []string
	unknown       []string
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
	whyMissing    bool
	messages      bool
	awaiting      bool
	since         string
	sinceSet      bool
	short         bool
	notify        bool
	approval      string
	approvalSet   bool
	help          bool
	missingOpt    string
	invalidAs     string
}

// Globals read before the command are accepted again after it, and the later one wins.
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
			i++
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

func optionValue(tokens []string, i int) (string, bool) {
	if i+1 >= len(tokens) || looksLikeOption(tokens[i+1]) {
		return "", false
	}
	return tokens[i+1], true
}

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

func applyActor(parsed *leafParse, value string) {
	if internal, ok := actorByEnglish[value]; ok {
		parsed.globals.actor = internal
	} else {
		parsed.invalidAs = value
	}
}

func unrecognizedReason(tokens []string) string {
	return "unrecognized arguments: " + strings.Join(tokens, " ")
}

type groupVerb struct {
	verb       string
	at         int // -1 when there is no verb
	globals    globalOpts
	unknown    []string
	help       bool
	missingOpt string
	invalidAs  string
}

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

func isGroupGlobal(token string) bool {
	switch token {
	case "--json", "--db", "--as", "--client-key":
		return true
	}
	return strings.HasPrefix(token, "--db=") || strings.HasPrefix(token, "--as=") ||
		strings.HasPrefix(token, "--client-key=")
}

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
