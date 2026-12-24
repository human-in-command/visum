// The declarative dispatch of the read-only command families wired in epic 2 (issue #401): one
// declaration per group (object word, verbs, leaf options, positionals) drives the parsing, and the
// failures reproduce the ones of the Python parser — invalid values and missing arguments name the
// command, unrecognized tokens do not.
package main

import (
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// optKind classifies one declared leaf option.
type optKind int

const (
	optFlag optKind = iota
	optText
	optInt
	optChoice
	optAppendText
	optAppendChoice
	optAppendInt
	optVariadic // one value or more, up to the next option (argparse `nargs="+"`)
)

// optDecl declares one option of a leaf command, by its English flag name.
type optDecl struct {
	flag     string   // English flag, e.g. "--limit"
	alias    string   // a second spelling of the same option, "" when it has none (e.g. "--chats" for "--teams")
	dest     string   // internal name, e.g. "limite"
	kind     optKind  // what the option takes
	choices  []string // internal values, for the choice kinds
	required bool     // the option must stand
	help     string   // locale key of its help text
	// metavar is the value shown by the help when it is not the default one (the flag name, or the choices).
	metavar       string
	optionalValue bool // the value may be left out
	// convert, when set, turns a text value into its internal form at the token, as an argparse `type`
	// does; its error is the refusal of the parser, cited after the option name.
	convert func(string) (string, error)
}

// posDecl declares one positional of a leaf command.
type posDecl struct {
	name     string // internal name, cited by parser errors
	public   string // name shown by the help, when it is not the internal one
	property string // MCP property name, when the shown name cannot be one (a list of choices in braces)
	help     string // locale key of its help text
	required bool
	isInt    bool
	variadic bool     // the last declared slot collects every further token (nargs="*")
	choices  []string // internal values of a positional with a closed list, cited by name
	// convert, when set, turns a text positional into its internal form at the token, as an argparse
	// `type` does; its error is the refusal of the parser, cited after the positional name.
	convert func(string) (string, error)
}

// withHelp is a shared option list with the help keys of the command that takes it, for the options that command
// documents in its own words.
func withHelp(options []optDecl, keys map[string]string) []optDecl {
	out := slices.Clone(options)
	for i := range out {
		if key, ok := keys[out[i].flag]; ok {
			out[i].help = key
		}
	}
	return out
}

// commandDecl declares the options and positionals one leaf command accepts.
type commandDecl struct {
	options     []optDecl
	positionals []posDecl
}

// leafValues is the reading of the tokens after a verb, against a commandDecl.
type leafValues struct {
	globals     globalOpts
	flags       map[string]bool
	texts       map[string][]string // dest -> values in order (choices already internal)
	positionals []string
	help        bool
	missingOpt  string // a value option left without its value
	invalidAs   string // an --as value outside the closed list
	errReason   string // an argparse-style refusal naming the command
	unknown     []string
	argv        []string // the whole command line, as it was called
}

// flag reports whether a boolean option stood.
func (v *leafValues) flag(dest string) bool { return v.flags[dest] }

// text is the last value of an option, "" when it never stood.
func (v *leafValues) text(dest string) string {
	if values := v.texts[dest]; len(values) > 0 {
		return values[len(values)-1]
	}
	return ""
}

// has reports whether an option stood at least once.
func (v *leafValues) has(dest string) bool { return len(v.texts[dest]) > 0 }

// all is every value of a repeatable option, in order.
func (v *leafValues) all(dest string) []string { return v.texts[dest] }

// choice is the internal value of a choice option, "" when it never stood.
func (v *leafValues) choice(dest string) string { return v.text(dest) }

// intValue is the integer value of an option, already validated by the parser.
func (v *leafValues) intValue(dest string) (int64, bool) {
	text := v.text(dest)
	if text == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// limitPtr is an int option as the store options take it: nil when absent.
func (v *leafValues) limitPtr(dest string) *int {
	text := v.text(dest)
	if text == "" {
		return nil
	}
	value, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return nil
	}
	return &value
}

// pos is the i-th positional, "" when there is none.
func (v *leafValues) pos(i int) string {
	if i < len(v.positionals) {
		return v.positionals[i]
	}
	return ""
}

// posInt is the i-th positional as an integer, already validated by the parser.
func (v *leafValues) posInt(i int) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(v.pos(i)), 10, 64)
	return n
}

// namesTranslator is the translator of the fixed English name tables, for the parser's choice lists.
var namesTranslator *core.Translator

func englishNames() *core.Translator {
	if namesTranslator == nil {
		namesTranslator, _ = core.NewTranslator(core.DefaultLanguage)
	}
	return namesTranslator
}

// choiceEnglish is the English name of one internal choice value.
func choiceEnglish(internal string) string {
	return englishNames().Name(core.CategoryValues, internal)
}

// parseCommandArgs reads tokens (after the verb) against decl, reproducing the Python parser:
// English choices only, int conversion at the token, required arguments checked after the scan,
// unrecognized tokens collected for the caller.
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
		switch {
		case token == "--":
			afterDash = true
		case token == "-h" || token == "--help":
			parsed.help = true
			return parsed
		case token == "--json":
			parsed.globals.json = true
		case token == "--db" || token == "--as" || token == "--client-key":
			value, consumed := optionValue(tokens, i)
			if !consumed {
				parsed.missingOpt = token
				return parsed
			}
			i++
			parsed.applyGlobal(token, value)
		case strings.HasPrefix(token, "--db="):
			parsed.globals.db = strings.TrimPrefix(token, "--db=")
		case strings.HasPrefix(token, "--as="):
			parsed.applyGlobal("--as", strings.TrimPrefix(token, "--as="))
		case strings.HasPrefix(token, "--client-key="):
			parsed.applyGlobal("--client-key", strings.TrimPrefix(token, "--client-key="))
		default:
			name, inline, hasInline := splitOption(token)
			if opt, known := byFlag[name]; known {
				if !parsed.applyOption(opt, tokens, &i, inline, hasInline) {
					return parsed
				}
				continue
			}
			if looksLikeOption(token) {
				parsed.unknown = append(parsed.unknown, token)
				continue
			}
			if !parsed.addPositional(token, decl) {
				return parsed
			}
		}
	}
	parsed.checkRequired(decl)
	return parsed
}

// splitOption cuts a token at its first '=', the inline value of "--opt=value".
func splitOption(token string) (string, string, bool) {
	if at := strings.IndexByte(token, '='); at >= 0 {
		return token[:at], token[at+1:], true
	}
	return token, "", false
}

// applyGlobal records --db, --as or --client-key read after the verb.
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

// addPositional assigns one positional token to its declared slot, validating an int slot on the
// spot. It answers false when the reading must stop (an invalid int). Tokens past the declaration
// are unrecognized extras.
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

// applyOption stores one declared option token. It answers false when the reading must stop.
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

// applyVariadic stores the values of an option that takes one or more: the inline one, or every token up to
// the next option.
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

// choiceInternal is the internal value of an accepted English choice.
func choiceInternal(choices []string, english string) (string, bool) {
	for _, internal := range choices {
		if choiceEnglish(internal) == english {
			return internal, true
		}
	}
	return "", false
}

// choiceList is the English choices of one option, as the parser cites them.
func choiceList(choices []string) string {
	names := make([]string, len(choices))
	for i, internal := range choices {
		names[i] = choiceEnglish(internal)
	}
	return strings.Join(names, ", ")
}

// checkRequired records the argparse refusal of required arguments that never stood.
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

// verbFunc answers one native verb from its parsed arguments.
type verbFunc func(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int

// verbDecl declares one verb of a group: its internal name, its leaf reading, and its native answer
// (native answers the verb from the parsed line).
type verbDecl struct {
	internal string
	decl     commandDecl
	native   verbFunc
}

// groupDecl declares one object group of the dispatch.
type groupDecl struct {
	object string // English object word, e.g. "person"
	verbs  map[string]verbDecl
	order  []string // every verb, alphabetical: the invalid-choice listing
}

// runGroup answers a whole <object> group: the verb chooses the reader, with the parser failures of
// the reference.
func runGroup(argv []string, req request, prog0 string, stdout, stderr io.Writer, g groupDecl) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	group := readGroupVerb(argv[req.index+1:], before)
	if group.help {
		return writeHelp(argv, g.object, stdout, stderr)
	}
	if group.missingOpt != "" {
		return writeUsage(argv, stringPointer(g.object),
			"argument "+group.missingOpt+": expected one argument", stdout, stderr)
	}
	if group.invalidAs != "" {
		return writeUsage(argv, stringPointer(g.object), invalidActorReason(group.invalidAs), stdout, stderr)
	}
	if group.verb == "" {
		if len(group.unknown) > 0 {
			return writeUsage(argv, nil, unrecognizedReason(group.unknown), stdout, stderr)
		}
		return writeVerbsRequired(argv, g.object, stdout, stderr)
	}
	decl, known := g.verbs[group.verb]
	if !known {
		return writeUsage(argv, stringPointer(g.object),
			"argument <verb>: invalid choice: '"+group.verb+"'"+
				" (choose from "+strings.Join(g.order, ", ")+")", stdout, stderr)
	}
	public := g.object + " " + group.verb
	tokens := argv[req.index+1:]
	parsed := parseCommandArgs(tokens[group.at+1:], group.globals, decl.decl)
	parsed.argv = argv
	if parsed.help {
		return writeHelp(argv, public, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.errReason != "" {
		return writeUsage(argv, stringPointer(public), parsed.errReason, stdout, stderr)
	}
	unrecognized := append(append([]string{}, group.unknown...), parsed.unknown...)
	if len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, decl.internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	return runNativeVerb(native, decl, &parsed, wantJSON, stdout, stderr)
}

// runBare answers a command with no verb (candidates): the leaf reading starts at the command word.
func runBare(argv []string, req request, prog0 string, stdout, stderr io.Writer, decl verbDecl) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	parsed := parseCommandArgs(argv[req.index+1:], before, decl.decl)
	parsed.argv = argv
	if parsed.help {
		return writeHelp(argv, req.command, stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(req.command),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(req.command), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.errReason != "" {
		return writeUsage(argv, stringPointer(req.command), parsed.errReason, stdout, stderr)
	}
	if len(parsed.unknown) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(parsed.unknown), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, decl.internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	return runNativeVerb(native, decl, &parsed, wantJSON, stdout, stderr)
}

// failCode writes one failure of a native read under an explicit catalogue code.
func failCode(native nativeRead, internal, code, reason string, wantJSON bool, stdout, stderr io.Writer) int {
	fix := ""
	if code == "sujet_introuvable" { //nolint:misspell // internal error code
		fix = reachTopicFix(native)
	}
	return writeFailure(internal, &core.AppError{Code: code, Reason: reason, Fix: fix},
		native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
}

// reachTopicFix is the remedy of a topic not found under a reach: it may be carried only out of it (#911), and only the
// owner can tell. Empty without a reach, which keeps the catalogue's.
func reachTopicFix(native nativeRead) string {
	if native.db == nil || native.db.Reach() == nil {
		return ""
	}
	return native.rt.tr.T("msg.client_key.topic_fix")
}

// warnSink collects the truncation warnings a store read reports.
type warnSink struct {
	lines []string
}

func (w *warnSink) add(text string) { w.lines = append(w.lines, text) }

// stringListValue is a list of string values, empty when there are none.
func stringListValue(items []string) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.StringValue(item)
	}
	return core.ListValue(values)
}

// int64PtrValue is an optional integer value, null when absent.
func int64PtrValue(raw *int64) core.Value {
	if raw == nil {
		return core.NullValue()
	}
	return core.IntValue(*raw)
}

// nowISO is the call instant in the stored UTC format.
func nowISO(native nativeRead) string { return core.ToUTCISO(native.now) }

// succeed writes one successful read: data translated at the boundary, as every native command does.
func succeed(native nativeRead, internal string, data core.Value, warnings []string, wantJSON bool,
	stdout, stderr io.Writer) int {
	if native.gateWarnings != nil && len(native.gateWarnings.lines) > 0 {
		warnings = append(append([]string{}, native.gateWarnings.lines...), warnings...)
	}
	data = withSimulationNote(data, native.rt.tr)
	return writeSuccess(internal, core.Translate(data, native.rt.tr), warnings, native.now,
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}

// fld builds one object field.
func fld(key string, value core.Value) core.Field { return core.Field{Key: key, Value: value} }

// objectOf builds one object value from fields, in order.
func objectOf(fields ...core.Field) core.Value {
	return core.ObjectValue(core.NewOrderedObject(fields...))
}
