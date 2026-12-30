package main

import (
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type settingScan struct {
	verb          string
	verbAt        int
	globals       globalOpts
	unknownBefore []string
}

func scanSettingVerb(argv, rest []string, before globalOpts, stdout, stderr io.Writer) (settingScan, int, bool) {
	scan := settingScan{globals: before, verbAt: -1, unknownBefore: []string{}}
	afterDash := false
	for i := 0; i < len(rest); i++ {
		token := rest[i]
		if !afterDash && token == "--" {
			afterDash = true
			continue
		}
		if !afterDash && (token == "-h" || token == "--help") {
			return scan, writeHelp(argv, "setting", stdout, stderr), true
		}
		if !afterDash && isSettingGlobal(token, rest, i) {
			value, consumed, missing := settingGlobalValue(token, rest, i)
			if missing != "" {
				return scan, writeUsage(argv, stringPointer("setting"),
					"argument "+missing+": expected one argument", stdout, stderr), true
			}
			if consumed {
				i++
			}
			applySettingGlobal(&scan.globals, token, value)
			if reason, invalid := settingActorRefusal(token, value); invalid {
				return scan, writeUsage(argv, stringPointer("setting"), reason, stdout, stderr), true
			}
			continue
		}
		if !afterDash && looksLikeOption(token) {
			scan.unknownBefore = append(scan.unknownBefore, token)
			continue
		}
		scan.verb = token
		scan.verbAt = i
		break
	}
	code, done := checkSettingVerb(argv, scan, stdout, stderr)
	return scan, code, done
}

func settingActorRefusal(token, value string) (string, bool) {
	// An invalid --as before the verb is a group-parser failure, like Python.
	if token != "--as" && !strings.HasPrefix(token, "--as=") {
		return "", false
	}
	candidate := value
	if strings.HasPrefix(token, "--as=") {
		candidate = strings.TrimPrefix(token, "--as=")
	}
	if _, ok := actorByEnglish[candidate]; !ok {
		return invalidActorReason(candidate), true
	}
	return "", false
}

func checkSettingVerb(argv []string, scan settingScan, stdout, stderr io.Writer) (int, bool) {
	if scan.verb == "" {
		if len(scan.unknownBefore) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(scan.unknownBefore), stdout, stderr), true
		}
		return writeVerbsRequired(argv, "setting", stdout, stderr), true
	}
	if !slices.Contains(verbsOf("setting"), scan.verb) {
		return writeUsage(argv, stringPointer("setting"),
			"argument <verb>: invalid choice: "+core.PythonRepr(scan.verb)+" (choose from list, reset, set)",
			stdout, stderr), true
	}
	return 0, false
}

func isSettingGlobal(token string, _ []string, _ int) bool {
	switch token {
	case "--json", "--db", "--as", "--client-key":
		return true
	}
	return strings.HasPrefix(token, "--db=") || strings.HasPrefix(token, "--as=") ||
		strings.HasPrefix(token, "--client-key=")
}

func settingGlobalValue(token string, tokens []string, i int) (string, bool, string) {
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

func applySettingGlobal(opts *globalOpts, token, value string) {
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
