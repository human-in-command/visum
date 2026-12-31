// every object of the command table is in exactly one group of objectOverview (a pure test checks it)
package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const (
	useStart    = "start"
	useRead     = "read"
	useRemember = "remember"
	useWrite    = "write"
	useRules    = "rules"
	useCollect  = "collect"
	useSetup    = "setup"
)

var objectUses = []struct{ use, heading string }{
	{useStart, "help.objects.start"},
	{useRead, "help.objects.read"},
	{useRemember, "help.objects.remember"},
	{useWrite, "help.objects.write"},
	{useRules, "help.objects.rules"},
	{useCollect, "help.objects.collect"},
	{useSetup, "help.objects.setup"},
}

// the summary key is empty for a group: its summary is its description in commandGroups
type objectRow struct {
	word, use, summary string
}

// the order here is the order shown within a group
var objectOverview = []objectRow{
	{"welcome", useStart, "obj.welcome"}, {"review", useStart, ""}, {"to-handle", useStart, "obj.to-handle"}, {"brief", useStart, "obj.brief"},
	{"state", useStart, "obj.state"}, {"health", useStart, "obj.health"},

	{"search", useRead, "obj.search"}, {"message", useRead, ""}, {"context", useRead, ""},
	{"exchanges", useRead, "obj.exchanges"}, {"link", useRead, ""}, {"attachment", useRead, ""},
	{"candidates", useRead, "obj.candidates"},

	{"person", useRemember, ""}, {"case", useRemember, ""}, {"topic", useRemember, ""}, {"note", useRemember, ""},
	{"group", useRemember, ""}, {"register", useRemember, ""}, {"log", useRemember, ""},

	{"send", useWrite, "obj.send"}, {"mail", useWrite, ""}, {"propose", useWrite, "obj.propose"},
	{"react", useWrite, "obj.react"}, {"preflight", useWrite, ""}, {"proposal", useWrite, ""}, {"agenda", useWrite, ""},
	{"delivery", useWrite, ""},

	{"rule", useRules, ""}, {"follow", useRules, ""}, {"mandate", useRules, ""}, {"auto", useRules, ""},
	{"phase", useRules, ""}, {"style", useRules, ""}, {"wakeup", useRules, ""}, {"approval", useRules, ""},
	{"learning", useRules, ""}, {"reading", useRules, ""},

	{"collect", useCollect, "obj.collect"}, {"collection", useCollect, ""}, {"channel", useCollect, ""},
	{"space", useCollect, ""}, {"watch", useCollect, "obj.watch"},

	{"help", useSetup, "obj.help"}, {"config", useSetup, ""}, {"demo", useSetup, "obj.demo"}, {"backup", useSetup, "obj.backup"},
	{"connection", useSetup, "obj.connection"}, {"serve", useSetup, "obj.serve"}, {"mcp", useSetup, "obj.mcp"},
	{"client-key", useSetup, ""}, {"repo", useSetup, ""}, {"routing", useSetup, ""}, {"route", useSetup, "obj.route"},
	{"mode", useSetup, ""}, {"checkpoint", useSetup, ""}, {"setting", useSetup, ""}, {"report", useSetup, ""},
}

func objectSummary(word string) (catalogueText, bool) {
	for _, row := range objectOverview {
		if row.word != word {
			continue
		}
		if row.summary != "" {
			return catalogueText{Key: row.summary}, true
		}
		text, ok := commandGroups()[word]
		return text, ok
	}
	return catalogueText{}, false
}

// a check of the table, not a grouping: the groups are those of objectOverview
func objectEffects() map[string]commandEffect {
	strongest := map[string]commandEffect{}
	for _, d := range commandTable() {
		word, _, _ := strings.Cut(d.path, " ")
		if d.effect > strongest[word] {
			strongest[word] = d.effect
		}
	}
	return strongest
}

func objectsOverview(tr *core.Translator) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", helpRaw(tr, "help.objects.title"))
	for _, use := range objectUses {
		var rows []objectRow
		for _, row := range objectOverview {
			if row.use == use.use {
				rows = append(rows, row)
			}
		}
		if len(rows) == 0 {
			continue
		}
		words := make([]string, len(rows))
		for i, row := range rows {
			words[i] = row.word
		}
		fmt.Fprintf(&b, "\n%s\n", helpRaw(tr, use.heading))
		width := columnWidth(words)
		for _, word := range words {
			text, _ := objectSummary(word)
			printArgLine(&b, word, resolveHelpText(tr, text), width)
		}
	}
	return b.String()
}

func mainHelp(tr *core.Translator) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", helpRaw(tr, "help.main.usage"))
	fmt.Fprintf(&b, "%s\n\n", helpRaw(tr, "help.main.intro"))
	fmt.Fprintf(&b, "%s\n", helpRaw(tr, "help.main.globals"))
	mainOption(&b, "--version", helpRaw(tr, "help.main.opt.version"))
	mainOption(&b, "-h, --help", helpRaw(tr, "help.main.opt.help"))
	mainOption(&b, "--json", helpRaw(tr, "help.main.opt.json"))
	mainOption(&b, "--db PATH", helpRaw(tr, "help.main.opt.db"))
	mainOption(&b, "--as WHO", helpRaw(tr, "help.main.opt.as"))
	mainOption(&b, "--client-key KEY", helpRaw(tr, "help.main.opt.client-key"))
	mainOption(&b, "--socket PATH", helpRaw(tr, "help.main.opt.socket"))
	fmt.Fprintf(&b, "\n%s\n\n", helpRaw(tr, "help.main.more"))
	b.WriteString(objectsOverview(tr))
	return b.String()
}

func mainOption(b *strings.Builder, flag, text string) {
	if len(flag) >= 13 {
		fmt.Fprintf(b, "  %s  %s\n", flag, text)
		return
	}
	fmt.Fprintf(b, "  %-13s%s\n", flag, text)
}

// the exit code stays the usage one, and the JSON envelope keeps its reason and fix only
func writeVerbsRequired(argv []string, object string, stdout, stderr io.Writer) int {
	code := writeUsage(argv, stringPointer(object), "the following arguments are required: <verb>", stdout, stderr)
	if wantsJSON(argv) {
		return code
	}
	entry, ok := catalogueEntryFor(object)
	if !ok || entry.Kind != "group" || len(entry.Verbs) == 0 {
		return code
	}
	tr := helpTranslator()
	verbs := make([]string, 0, len(entry.Verbs))
	for verb := range entry.Verbs {
		verbs = append(verbs, verb)
	}
	sort.Strings(verbs)
	width := columnWidth(verbs)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", strings.ReplaceAll(helpRaw(tr, "help.verbs.title"), "{object}", object))
	for _, verb := range verbs {
		fmt.Fprintf(&b, "  %-*s%s\n", width, verb,
			oneSentence(resolveHelpText(tr, entry.Verbs[verb]), helpWidth-2-width))
	}
	_, _ = io.WriteString(stderr, b.String())
	return code
}

var verbSeparators = []string{" (", ": ", "; ", ", "}

func oneSentence(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	for i := 0; i+1 < len(text); i++ {
		if text[i] == '.' && text[i+1] == ' ' && !strings.HasSuffix(text[:i], "e.g") && !strings.HasSuffix(text[:i], "i.e") {
			text = text[:i]
			break
		}
	}
	text = strings.TrimSuffix(text, ".")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	best, depth := -1, 0
	for i := 0; i < len(text); i++ {
		if depth == 0 && utf8.RuneCountInString(text[:i]) <= limit && i > best {
			for _, sep := range verbSeparators {
				if strings.HasPrefix(text[i:], sep) {
					best = i
				}
			}
		}
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
	}
	if best >= 0 && utf8.RuneCountInString(text[:best]) >= minClause {
		return text[:best]
	}
	runes := []rune(text)
	cut := string(runes[:limit-3])
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return cut + "..."
}

// characters
const minClause = 12
