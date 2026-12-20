package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

const helpWidth = 100

type helpOption struct {
	flags         []string
	metavar       string
	choices       []string
	description   string
	required      bool
	flag          bool
	repeatable    bool
	optionalValue bool
	variadicValue bool
}

type helpPositional struct {
	name        string
	metavar     string
	choices     []string
	description string
	required    bool
	variadic    bool
}

type helpVerb struct {
	name  string
	usage string
}

type helpEntry struct {
	path        []string
	description string
	positionals []helpPositional
	options     []helpOption
	verbs       []helpVerb
}

var groupDescriptions = map[string]string{
	"agenda":      "calendar: events, pending invitations, decisions, conflicts and placeholder blocks",
	"approval":    "the owner's recorded approvals: list and verify",
	"auto":        "automatic-send switch: state, suspend, resume",
	"brief":       "start here: the day or a meeting, read-only",
	"candidates":  "decision log stats by conversation x person x topic",
	"case":        "cases: open, link, show, change state",
	"channel":     "conversations (channels): list, set, reactive mode, members",
	"checkpoint":  "checkpoints: list, close",
	"context":     "everything known around a message, a person or a case",
	"delivery":    "deliveries whose outcome is uncertain: list and resolve",
	"follow":      "follow-up rules: what the owner wants to see, at five levels",
	"group":       "groups of people, to name them once in rules and mandates",
	"learning":    "learning signals: what the agent should review and how often",
	"link":        "links between records: search",
	"log":         "log: what was said and done",
	"mail":        "mail: search, thread, reply, forward, create",
	"mandate":     "mandates: what the owner authorizes, under which conditions",
	"message":     "messages: search, show, qualify, sender",
	"mode":        "send mode: the rule matrix and what applies to a conversation",
	"note":        "free notes attached to records",
	"person":      "contacts: cards, facts, trust, inventory, duplicates and merges",
	"phase":       "adoption phase of the assistant: show and set",
	"preflight":   "pre-flight: the mandatory check before any external write",
	"proposal":    "reply proposals: list, show, decide",
	"register":    "decision register: every message that calls for a reply, with the judgment",
	"repo":        "code repositories, where they live and their project agents",
	"report":      "reports to the owner on what was sent",
	"routing":     "routing (who handles a topic): active router and coverage",
	"rule":        "rules: what the agent must remember, shown when it matters",
	"setting":     "personal settings: wake hours, checkpoint times, delays",
	"style":       "the owner's writing style: resolve, seed, import, validate",
	"topic":       "topics: list, set, link to a repository",
	"wakeup":      "agent wake-ups: list, show, close",
	"wakeup pace": "list, set or stop the paces in force",
}

var commandDescriptions = map[string]string{
	"backup":           "consistent database backup (keeps the last 5 backups, and the first one of each of the last 7 days)",
	"brief":            "start here: --today (what is left to do), --meeting REF (before a meeting), read-only",
	"connection":       "connect the app to the owner's account on the active connector provider; --state shows token scopes",
	"demo":             "create a fictional trial database in a separate folder (no account needed, nothing can be sent)",
	"route":            "who handles a topic, person, message or text: repository, machines, agent (DATA only, never a launch command)",
	"search":           "INDICATIVE local semantic search fused with lexical search",
	"state":            "application status: collection, auto mode, phase, mandates, wake-ups, token scopes, database",
	"to-handle":        "conversations that need the owner, one line each, in sections",
	"welcome":          "everything a fresh session must read from the database",
	"rule add":         "add a rule: one sentence, when it matters, what it concerns",
	"rule attach":      "change when a rule matters and what it concerns (each axis given is replaced)",
	"rule confirm":     "the owner confirms a rule you inferred: it becomes one they stated",
	"rule list":        "rules in force (--all: removed and ended ones too)",
	"rule remove":      "remove a rule (owner's approval required when they stated it; nothing is deleted)",
	"rule show":        "a rule, the words it came from, the rules it replaced, its trace",
	"wakeup list":      "open wake-ups, newest first, with their message counts and the true total",
	"wakeup show":      "first call after a wake-up: reason, messages, short context; marks as acknowledged",
	"wakeup close":     "close a wake-up, qualify its open messages and report what is left",
	"wakeup incoming":  "enable, disable or read the incoming-message wake-up",
	"wakeup pace list": "list the paces in force",
	"wakeup pace set":  "set a pace on one target",
	"wakeup pace stop": "stop one pace or every pace",
	"setting list":     "show every setting, its value, default and origin",
	"setting set":      "set one setting to a value",
	"setting reset":    "reset one setting to its default",
	"checkpoint list":  "show the checkpoint scopes and their next times",
	"checkpoint close": "close one checkpoint and report the sends it reports",
}

func commandHelp(prog0, public string, decl commandDecl) helpEntry {
	entry := helpEntry{path: strings.Fields(public), description: decl.description}
	for _, positional := range decl.positionals {
		entry.positionals = append(entry.positionals, helpPositional{
			name:        positional.name,
			metavar:     positional.metavar,
			choices:     positional.choices,
			description: positional.help,
			required:    positional.required,
			variadic:    positional.variadic,
		})
	}
	for _, option := range decl.options {
		entry.options = append(entry.options, helpOption{
			flags:         []string{option.flag},
			metavar:       option.metavar,
			choices:       option.choices,
			description:   option.help,
			required:      option.required,
			flag:          option.kind == optFlag,
			repeatable:    option.kind == optAppendText || option.kind == optAppendChoice || option.kind == optAppendInt,
			optionalValue: option.optionalValue,
			variadicValue: option.variadicValue,
		})
	}
	return entry
}

func groupHelp(prog0, object string, g groupDecl) helpEntry {
	entry := helpEntry{path: []string{object}, description: groupDescriptions[object]}
	for _, verb := range g.order {
		decl := g.verbs[verb]
		path := append(append([]string{}, entry.path...), verb)
		entry.verbs = append(entry.verbs, helpVerb{
			name:  verb,
			usage: strings.Join(usageTokensForDecl(prog0, path, decl.decl), " "),
		})
	}
	return entry
}

func renderHelp(prog0 string, entry helpEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s\n\n", strings.Join(usageTokens(prog0, entry), " "))
	if entry.description != "" {
		b.WriteString(wrapText(entry.description, "", helpWidth))
		b.WriteString("\n\n")
	}
	if len(entry.verbs) > 0 {
		fmt.Fprintln(&b, "positional arguments:")
		fmt.Fprintln(&b, "  <verb>")
		for _, verb := range entry.verbs {
			fmt.Fprintf(&b, "    %-12s %s\n", verb.name, verb.usage)
		}
		fmt.Fprintln(&b)
	} else if len(entry.positionals) > 0 {
		fmt.Fprintln(&b, "positional arguments:")
		names := make([]string, len(entry.positionals))
		descriptions := make([]string, len(entry.positionals))
		for i, positional := range entry.positionals {
			names[i] = positionalToken(positional)
			descriptions[i] = positional.description
		}
		printEntries(&b, names, descriptions)
		fmt.Fprintln(&b)
	}
	fmt.Fprintln(&b, "options:")
	printEntry(&b, helpOption{flags: []string{"-h", "--help"}, description: "show this help message and exit"})
	for _, option := range entry.options {
		printEntry(&b, option)
	}
	return b.String()
}

func usageTokens(prog0 string, entry helpEntry) []string {
	parts := append([]string{prog0}, entry.path...)
	parts = append(parts, "[-h]")
	if len(entry.verbs) > 0 {
		return append(parts, "<verb>", "...")
	}
	for _, option := range entry.options {
		if option.required {
			parts = append(parts, optionUsageToken(option))
		}
	}
	for _, positional := range entry.positionals {
		token := positionalToken(positional)
		if positional.required {
			parts = append(parts, token)
		} else {
			parts = append(parts, "["+token+"]")
		}
	}
	if len(entry.options) > 0 {
		parts = append(parts, "[options]")
	}
	return parts
}

func usageTokensForDecl(prog0 string, path []string, decl commandDecl) []string {
	entry := helpEntry{path: path}
	for _, positional := range decl.positionals {
		entry.positionals = append(entry.positionals, helpPositional{
			name:     positional.name,
			metavar:  positional.metavar,
			choices:  positional.choices,
			required: positional.required,
			variadic: positional.variadic,
		})
	}
	for _, option := range decl.options {
		entry.options = append(entry.options, helpOption{
			flags:         []string{option.flag},
			metavar:       option.metavar,
			choices:       option.choices,
			required:      option.required,
			flag:          option.kind == optFlag,
			repeatable:    option.kind == optAppendText || option.kind == optAppendChoice || option.kind == optAppendInt,
			optionalValue: option.optionalValue,
			variadicValue: option.variadicValue,
		})
	}
	return usageTokens(prog0, entry)
}

func declHasMetadata(decl commandDecl) bool {
	return len(decl.options) > 0 || len(decl.positionals) > 0
}

func positionalToken(positional helpPositional) string {
	name := positional.name
	if positional.metavar != "" {
		name = positional.metavar
	}
	if len(positional.choices) > 0 {
		name += " {" + strings.Join(choiceWords(positional.choices), ",") + "}"
	}
	if positional.variadic {
		name += " ..."
	}
	return name
}

func optionUsageToken(option helpOption) string {
	if isHelpOption(option) {
		return strings.Join(option.flags, ", ")
	}
	flags := strings.Join(option.flags, ", ")
	if option.flag {
		return flags
	}
	if option.optionalValue {
		return flags + " [" + valuePlaceholder(option) + "]"
	}
	token := flags
	if len(option.choices) > 0 {
		token += " {" + strings.Join(choiceWords(option.choices), ",") + "}"
	} else if option.metavar != "" {
		token += " " + option.metavar
	} else {
		token += " " + valuePlaceholder(option)
	}
	if option.variadicValue && option.metavar != "" {
		token = flags + " " + option.metavar + " ..."
	}
	return token
}

func valuePlaceholder(option helpOption) string {
	if len(option.choices) > 0 {
		return "{" + strings.Join(choiceWords(option.choices), ",") + "}"
	}
	if option.metavar != "" {
		return option.metavar
	}
	return strings.ToUpper(strings.TrimPrefix(option.flags[0], "--"))
}

func printEntry(b *strings.Builder, option helpOption) {
	name := optionName(option)
	description := option.description
	if description == "" {
		description = "option"
	}
	const width = 30
	if len(name) < width-2 {
		fmt.Fprintf(b, "  %-*s %s\n", width, name, description)
		return
	}
	fmt.Fprintf(b, "  %s\n", name)
	if description != "" {
		indent := strings.Repeat(" ", width+2)
		fmt.Fprintf(b, "%s\n", indent+wrapText(description, "", helpWidth-len(indent)))
	}
}

func optionName(option helpOption) string {
	if isHelpOption(option) {
		return strings.Join(option.flags, ", ")
	}
	flags := strings.Join(option.flags, ", ")
	if option.flag {
		if !option.required {
			return "[" + flags + "]"
		}
		return flags
	}
	if option.optionalValue {
		inner := flags + " [" + valuePlaceholder(option) + "]"
		if !option.required {
			return "[" + inner + "]"
		}
		return inner
	}
	base := flags
	if len(option.choices) > 0 {
		base += " {" + strings.Join(choiceWords(option.choices), ",") + "}"
	} else if option.metavar != "" {
		base += " " + option.metavar
	} else {
		base += " " + valuePlaceholder(option)
	}
	if option.variadicValue && option.metavar != "" {
		base = flags + " " + option.metavar + " ..."
	}
	if !option.required {
		return "[" + base + "]"
	}
	return base
}

func printEntries(b *strings.Builder, names, descriptions []string) {
	width := 0
	for _, name := range names {
		if len(name) > width {
			width = len(name)
		}
	}
	if width < 24 {
		width = 24
	}
	for i, name := range names {
		description := descriptions[i]
		if description == "" {
			description = "positional"
		}
		if len(name) < width-2 {
			fmt.Fprintf(b, "  %-*s %s\n", width, name, description)
			continue
		}
		fmt.Fprintf(b, "  %s\n", name)
		if description != "" {
			indent := strings.Repeat(" ", width+2)
			fmt.Fprintf(b, "%s\n", indent+wrapText(description, "", helpWidth-len(indent)))
		}
	}
}

func isHelpOption(option helpOption) bool {
	return slices.Contains(option.flags, "-h") || slices.Contains(option.flags, "--help")
}

func choiceWords(values []string) []string {
	words := make([]string, len(values))
	for i, value := range values {
		words[i] = choiceEnglish(value)
	}
	return words
}

func wrapText(text, indent string, width int) string {
	if width <= len(indent) {
		width = len(indent) + 40
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return indent
	}
	var b strings.Builder
	line := indent
	first := true
	for _, word := range words {
		candidate := word
		if !first {
			candidate = " " + word
		}
		if len(line)+len(candidate) > width && !first {
			b.WriteString(strings.TrimSuffix(line, " "))
			b.WriteString("\n")
			line = indent + word
			first = false
			continue
		}
		line += candidate
		first = false
	}
	b.WriteString(strings.TrimSuffix(line, " "))
	return b.String()
}

func writeCommandHelp(prog0, public string, decl commandDecl, stdout io.Writer) int {
	description := decl.description
	if description == "" {
		description = commandDescriptions[public]
	}
	decl.description = description
	text := renderHelp(prog0, commandHelp(prog0, public, decl))
	_, err := io.WriteString(stdout, text)
	return outcome(exitOK, err)
}

func writeVerbHelp(prog0, public string, decl verbDecl, stdout io.Writer) int {
	description := decl.description
	if description == "" {
		description = commandDescriptions[public]
	}
	decl.decl.description = description
	return writeCommandHelp(prog0, public, decl.decl, stdout)
}

func writeGroupHelp(prog0, object string, g groupDecl, stdout io.Writer) int {
	text := renderHelp(prog0, groupHelp(prog0, object, g))
	_, err := io.WriteString(stdout, text)
	return outcome(exitOK, err)
}
func stateHelpDecl() commandDecl {
	return commandDecl{description: commandDescriptions["state"]}
}

func briefHelpDecl() commandDecl {
	return commandDecl{
		description: commandDescriptions["brief"],
		options: []optDecl{
			{flag: "--today", dest: "aujourdhui", kind: optFlag, help: "the day's agenda, points, follow-ups and drafts"},
			{flag: "--meeting", dest: "reunion", kind: optText, metavar: "REF", help: "the meeting reference to prepare"},
			{flag: "--about", dest: "a_propos", kind: optText, metavar: "WHO", help: "drafting form about a person, topic or space (delegated to Python)"},
			{flag: "--message", dest: "message", kind: optText, metavar: "ID", help: "drafting form around a message (delegated to Python)"},
			{flag: "--person", dest: "personne", kind: optText, metavar: "REF", help: "drafting form about a person (delegated to Python)"},
			{flag: "--conversation", dest: "discussion", kind: optText, metavar: "REF", help: "drafting form around a conversation (delegated to Python)"},
			{flag: "--topic", dest: "sujet", kind: optText, metavar: "REF", help: "drafting form about a topic (delegated to Python)"},
			{flag: "--space", dest: "espace", kind: optText, metavar: "REF", help: "drafting form about a space (delegated to Python)"},
			{flag: "--moment", dest: "moment", kind: optText, metavar: "WHEN", help: "drafting form for a moment (delegated to Python)"},
		},
	}
}

func toHandleHelpDecl() commandDecl {
	return commandDecl{
		description: commandDescriptions["to-handle"],
		options: []optDecl{
			{flag: "--all", dest: "toutes", kind: optFlag, help: "include informational and handled conversations"},
			{flag: "--limit", dest: "limite", kind: optInt, metavar: "N", help: "maximum conversations per section (default: 50)"},
			{flag: "--checkpoint", dest: "point", kind: optText, metavar: "HH:MM|current", optionalValue: true, help: "add the checkpoint summary for this checkpoint"},
			{flag: "--why", dest: "pourquoi", kind: optText, metavar: "ID", variadicValue: true, help: "explain the state of these messages"},
			{flag: "--messages", dest: "messages", kind: optFlag, help: "one line per message instead of one per conversation"},
			{flag: "--awaiting-reply", dest: "attente", kind: optFlag, help: "conversations whose last word is the owner's or the assistant's"},
			{flag: "--since", dest: "depuis", kind: optText, metavar: "DATE", help: "start date for --awaiting-reply (default: 30 days)"},
		},
	}
}

func welcomeHelpDecl() commandDecl {
	return commandDecl{
		description: commandDescriptions["welcome"],
		options: []optDecl{
			{flag: "--short", dest: "court", kind: optFlag, help: "keep only the short role and the counts"},
		},
	}
}

func demoHelpDecl() commandDecl {
	return commandDecl{
		description: commandDescriptions["demo"],
		options: []optDecl{
			{flag: "--dir", dest: "dossier", kind: optText, metavar: "FOLDER", help: "folder for the trial database (default: visum-demo beside the caller)"},
			{flag: "--force", dest: "forcer", kind: optFlag, help: "recreate an existing trial database"},
		},
	}
}

func settingGroupDecl() groupDecl {
	space := optDecl{flag: "--space", dest: "espace", kind: optText, help: "restrict the operation to one space"}
	verbs := map[string]verbDecl{
		"list": {
			description: "show every setting, its value, default and origin",
			decl:        commandDecl{},
		},
		"reset": {
			description: "reset one setting to its default",
			decl: commandDecl{
				positionals: []posDecl{{name: "name", required: true, help: "setting name"}},
				options:     []optDecl{space},
			},
		},
		"set": {
			description: "set one setting to a value",
			decl: commandDecl{
				positionals: []posDecl{
					{name: "name", required: true, help: "setting name"},
					{name: "value", required: true, help: "new value"},
				},
				options: []optDecl{space},
			},
		},
	}
	return groupDecl{object: "setting", verbs: verbs, order: []string{"list", "reset", "set"}}
}

func wakeupListHelpDecl() commandDecl {
	return commandDecl{
		description: commandDescriptions["wakeup list"],
		options: []optDecl{
			{flag: "--all", dest: "toutes", kind: optFlag, help: "include acknowledged wake-ups"},
			{flag: "--limit", dest: "limite", kind: optInt, metavar: "N", help: "maximum wake-ups to show (default: 30; 0: all)"},
		},
	}
}

func wakeupGroupForHelp() groupDecl {
	pace := verbDecl{
		description: "list, set or stop the paces in force",
		decl: commandDecl{
			positionals: []posDecl{{name: "action", required: true, choices: []string{"list", "set", "stop"}, help: "pace action"}},
		},
	}
	verbs := map[string]verbDecl{
		"show":     wakeupShowDecl(),
		"close":    wakeupCloseDecl(),
		"incoming": wakeupIncomingDecl(),
		"list":     {description: commandDescriptions["wakeup list"], decl: wakeupListHelpDecl()},
		"pace":     pace,
	}
	return groupDecl{object: "wakeup", verbs: verbs, order: []string{"close", "incoming", "list", "pace", "show"}}
}

func paceGroupForHelp() groupDecl {
	verbs := map[string]verbDecl{
		"list": paceListDecl(),
		"set":  paceSetDecl(),
		"stop": paceStopDecl(),
	}
	return groupDecl{object: "wakeup pace", verbs: verbs, order: []string{"list", "set", "stop"}}
}

func paceSubDecl(verb string) (verbDecl, bool) {
	switch verb {
	case "list":
		return paceListDecl(), true
	case "set":
		return paceSetDecl(), true
	case "stop":
		return paceStopDecl(), true
	}
	return verbDecl{}, false
}
