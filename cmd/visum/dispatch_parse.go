package main

import (
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func parseCommandArgs(tokens []string, before globalOpts, decl commandDecl) leafValues {
	parsed := leafValues{globals: before, flags: map[string]bool{}, texts: map[string][]string{}}
	byFlag := map[string]optDecl{}
	for _, opt := range decl.options {
		byFlag[opt.flag] = opt
		if opt.alias != "" {
			byFlag[opt.alias] = opt
		}
	}
	afterDash := false
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if afterDash {
			if !parsed.addPositional(token, decl) {
				return parsed
			}
			continue
		}
		if token == "--" {
			afterDash = true
			continue
		}
		if !parsed.parseCommandToken(token, tokens, &i, byFlag, decl) {
			return parsed
		}
	}
	parsed.checkRequired(decl)
	return parsed
}

func (v *leafValues) parseCommandToken(token string, tokens []string, i *int, byFlag map[string]optDecl, decl commandDecl) bool {
	if v.parseGlobalToken(token, tokens, i) {
		return v.missingOpt == "" && !v.help
	}
	name, inline, hasInline := splitOption(token)
	if opt, known := byFlag[name]; known {
		return v.applyOption(opt, tokens, i, inline, hasInline)
	}
	if looksLikeOption(token) {
		v.unknown = append(v.unknown, token)
		return true
	}
	return v.addPositional(token, decl)
}

func (v *leafValues) parseGlobalToken(token string, tokens []string, i *int) bool {
	switch {
	case token == "-h" || token == "--help":
		v.help = true
		return true
	case token == "--json":
		v.globals.json = true
		return true
	case token == "--db" || token == "--as" || token == "--client-key":
		value, consumed := optionValue(tokens, *i)
		if !consumed {
			v.missingOpt = token
			return true
		}
		*i++
		v.applyGlobal(token, value)
		return true
	case strings.HasPrefix(token, "--db="):
		v.globals.db = strings.TrimPrefix(token, "--db=")
		return true
	case strings.HasPrefix(token, "--as="):
		v.applyGlobal("--as", strings.TrimPrefix(token, "--as="))
		return true
	case strings.HasPrefix(token, "--client-key="):
		v.applyGlobal("--client-key", strings.TrimPrefix(token, "--client-key="))
		return true
	default:
		return false
	}
}

func splitOption(token string) (string, string, bool) {
	if at := strings.IndexByte(token, '='); at >= 0 {
		return token[:at], token[at+1:], true
	}
	return token, "", false
}

func (v *leafValues) applyGlobal(option, value string) {
	if option == "--db" {
		v.globals.db = value
		return
	}
	if option == "--client-key" {
		v.globals.clientKey = value
		return
	}
	if internal, ok := actorByEnglish[value]; ok {
		v.globals.actor = internal
	} else {
		v.invalidAs = value
	}
}

func (v *leafValues) addPositional(token string, decl commandDecl) bool {
	slot := len(v.positionals)
	if slot >= len(decl.positionals) {
		if last := len(decl.positionals) - 1; last >= 0 && decl.positionals[last].variadic {
			slot = last
		} else {
			v.unknown = append(v.unknown, token)
			return true
		}
	}
	if decl.positionals[slot].isInt {
		if _, err := strconv.Atoi(strings.TrimSpace(token)); err != nil {
			v.errReason = "argument " + decl.positionals[slot].name + ": invalid int value: " +
				core.PythonRepr(token)
			return false
		}
	}
	if choices := decl.positionals[slot].choices; choices != nil {
		internal, ok := choiceInternal(choices, token)
		if !ok {
			v.errReason = "argument " + decl.positionals[slot].name + ": invalid value '" + token +
				"' (choose from: " + choiceList(choices) + ")" + didYouMean(token, choiceNames(choices))
			return false
		}
		token = internal
	}
	if convert := decl.positionals[slot].convert; convert != nil {
		converted, err := convert(token)
		if err != nil {
			v.errReason = "argument " + decl.positionals[slot].name + ": " + err.Error()
			return false
		}
		token = converted
	}
	v.positionals = append(v.positionals, token)
	return true
}

func (v *leafValues) applyOption(opt optDecl, tokens []string, i *int, inline string, hasInline bool) bool {
	if opt.kind == optFlag {
		if hasInline {
			v.errReason = "argument " + opt.flag + ": ignored explicit argument " + core.PythonRepr(inline)
			return false
		}
		v.flags[opt.dest] = true
		return true
	}
	if opt.kind == optVariadic {
		return v.applyVariadic(opt, tokens, i, inline, hasInline)
	}
	value := inline
	if !hasInline {
		next, consumed := optionValue(tokens, *i)
		if !consumed {
			v.missingOpt = opt.flag
			return false
		}
		value = next
		*i++
	}
	switch opt.kind {
	case optInt, optAppendInt:
		if _, err := strconv.Atoi(strings.TrimSpace(value)); err != nil {
			v.errReason = "argument " + opt.flag + ": invalid int value: " + core.PythonRepr(value)
			return false
		}
	case optChoice, optAppendChoice:
		internal, ok := choiceInternal(opt.choices, value)
		if !ok {
			v.errReason = "argument " + opt.flag + ": invalid value '" + value +
				"' (choose from: " + choiceList(opt.choices) + ")" + didYouMean(value, choiceNames(opt.choices))
			return false
		}
		value = internal
	case optFlag, optVariadic:
		// handled above, never reaches the switch
	case optText, optAppendText:
		if opt.convert != nil {
			converted, err := opt.convert(value)
			if err != nil {
				v.errReason = "argument " + opt.flag + ": " + err.Error()
				return false
			}
			value = converted
		}
	default:
		// exhaustive over optKind
	}
	v.texts[opt.dest] = append(v.texts[opt.dest], value)
	return true
}

func (v *leafValues) applyVariadic(opt optDecl, tokens []string, i *int, inline string, hasInline bool) bool {
	if hasInline {
		v.texts[opt.dest] = append(v.texts[opt.dest], inline)
		return true
	}
	taken := 0
	for {
		next, consumed := optionValue(tokens, *i)
		if !consumed {
			break
		}
		v.texts[opt.dest] = append(v.texts[opt.dest], next)
		*i++
		taken++
	}
	if taken == 0 {
		v.missingOpt = opt.flag
		return false
	}
	return true
}

func choiceInternal(choices []string, english string) (string, bool) {
	for _, internal := range choices {
		if choiceEnglish(internal) == english {
			return internal, true
		}
	}
	return "", false
}

func choiceList(choices []string) string {
	names := make([]string, len(choices))
	for i, internal := range choices {
		names[i] = choiceEnglish(internal)
	}
	return strings.Join(names, ", ")
}

func (v *leafValues) checkRequired(decl commandDecl) {
	if v.errReason != "" || v.help || v.missingOpt != "" {
		return
	}
	// A mistyped option is refused as unrecognized, before the options it displaced are reported as missing.
	if hint := unknownFlagHint(v.unknown, decl); hint != "" {
		v.errReason = unrecognizedReason(v.unknown) + hint
		return
	}
	missing := []string{}
	for slot, pos := range decl.positionals {
		if pos.required && slot >= len(v.positionals) {
			missing = append(missing, pos.name)
		}
	}
	for _, opt := range decl.options {
		if opt.required && !v.flags[opt.dest] && !v.has(opt.dest) {
			missing = append(missing, opt.flag)
		}
	}
	if len(missing) > 0 {
		v.errReason = "the following arguments are required: " + strings.Join(missing, ", ")
	}
}
