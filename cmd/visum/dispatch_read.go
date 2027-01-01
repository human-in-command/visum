package main

import (
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type optKind int

const (
	optFlag optKind = iota
	optText
	optInt
	optChoice
	optAppendText
	optAppendChoice
	optAppendInt
	optVariadic
)

type optDecl struct {
	flag          string
	alias         string
	dest          string
	kind          optKind
	choices       []string
	required      bool
	help          string
	metavar       string
	optionalValue bool
	convert       func(string) (string, error)
}

type posDecl struct {
	name     string
	public   string
	property string // MCP property name, when the shown name cannot be one (a list of choices in braces)
	help     string
	required bool
	isInt    bool
	variadic bool
	choices  []string
	convert  func(string) (string, error)
}

func withHelp(options []optDecl, keys map[string]string) []optDecl {
	out := slices.Clone(options)
	for i := range out {
		if key, ok := keys[out[i].flag]; ok {
			out[i].help = key
		}
	}
	return out
}

type commandDecl struct {
	options     []optDecl
	positionals []posDecl
}

type leafValues struct {
	globals     globalOpts
	flags       map[string]bool
	texts       map[string][]string
	positionals []string
	help        bool
	missingOpt  string
	invalidAs   string
	errReason   string
	unknown     []string
	argv        []string
}

func (v *leafValues) flag(dest string) bool { return v.flags[dest] }

func (v *leafValues) text(dest string) string {
	if values := v.texts[dest]; len(values) > 0 {
		return values[len(values)-1]
	}
	return ""
}

func (v *leafValues) has(dest string) bool { return len(v.texts[dest]) > 0 }

func (v *leafValues) all(dest string) []string { return v.texts[dest] }

func (v *leafValues) choice(dest string) string { return v.text(dest) }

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

func (v *leafValues) pos(i int) string {
	if i < len(v.positionals) {
		return v.positionals[i]
	}
	return ""
}

func (v *leafValues) posInt(i int) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(v.pos(i)), 10, 64)
	return n
}

var namesTranslator *core.Translator

func englishNames() *core.Translator {
	if namesTranslator == nil {
		namesTranslator, _ = core.NewTranslator(core.DefaultLanguage)
	}
	return namesTranslator
}

func choiceEnglish(internal string) string {
	return englishNames().Name(core.CategoryValues, internal)
}

type verbFunc func(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int

type verbDecl struct {
	internal string
	decl     commandDecl
	native   verbFunc
}

type groupDecl struct {
	object string
	verbs  map[string]verbDecl
	order  []string // every verb, alphabetical: the invalid-choice listing
}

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
		reason := "argument <verb>: invalid choice: '" + group.verb + "'" +
			" (choose from " + strings.Join(g.order, ", ") + ")"
		if hint := unknownVerbHint(g.object, group.verb); hint != "" {
			return writeUsageWithFix(argv, stringPointer(g.object), reason, hint, stdout, stderr)
		}
		return writeUsage(argv, stringPointer(g.object), reason, stdout, stderr)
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

func failCode(native nativeRead, internal, code, reason string, wantJSON bool, stdout, stderr io.Writer) int {
	fix := ""
	if code == "sujet_introuvable" { //nolint:misspell // internal error code
		fix = reachTopicFix(native)
	}
	return writeFailure(internal, &core.AppError{Code: code, Reason: reason, Fix: fix},
		native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
}

// Under a reach the topic may be carried only out of it (#911), and only the owner can tell.
// "" without a reach keeps the catalogue's fix.
func reachTopicFix(native nativeRead) string {
	if native.db == nil || native.db.Reach() == nil {
		return ""
	}
	return native.rt.tr.T("msg.client_key.topic_fix")
}

type warnSink struct {
	lines []string
}

func (w *warnSink) add(text string) { w.lines = append(w.lines, text) }

func stringListValue(items []string) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.StringValue(item)
	}
	return core.ListValue(values)
}

func int64PtrValue(raw *int64) core.Value {
	if raw == nil {
		return core.NullValue()
	}
	return core.IntValue(*raw)
}

func nowISO(native nativeRead) string { return core.ToUTCISO(native.now) }

func withGateWarnings(native nativeRead, warnings []string) []string {
	if native.gateWarnings == nil || len(native.gateWarnings.lines) == 0 {
		return warnings
	}
	out := append([]string{}, native.gateWarnings.lines...)
	for _, warning := range warnings {
		if !slices.Contains(native.gateWarnings.lines, warning) {
			out = append(out, warning)
		}
	}
	return out
}

func succeed(native nativeRead, internal string, data core.Value, warnings []string, wantJSON bool,
	stdout, stderr io.Writer) int {
	warnings = withGateWarnings(native, warnings)
	data = withSimulationNote(data, native.rt.tr)
	return writeSuccess(internal, core.Translate(data, native.rt.tr), warnings, native.now,
		native.rt.loc, native.rt.tr, native.rt.lang, wantJSON, stdout, stderr)
}

func fld(key string, value core.Value) core.Field { return core.Field{Key: key, Value: value} }

func objectOf(fields ...core.Field) core.Value {
	return core.ObjectValue(core.NewOrderedObject(fields...))
}
