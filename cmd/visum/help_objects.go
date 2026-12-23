// The overview of the objects: the list of `visum --help`, one line per object, grouped by use in the order of a day,
// and the verbs an object lists when it is called without one (`visum topic`). Every line comes from the object's
// description: its group in commandGroups, or the summary key of a single command, given in objectOverview below. The
// one table places each object of the command table in exactly one group, and a pure test checks it.
package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// The groups of the overview, in the order of a day.
const (
	useStart    = "start"
	useRead     = "read"
	useRemember = "remember"
	useWrite    = "write"
	useRules    = "rules"
	useCollect  = "collect"
	useSetup    = "setup"
)

// objectUses are the groups of the overview, with the locale key of their heading, in the order they are shown.
var objectUses = []struct{ use, heading string }{
	{useStart, "help.objects.start"},
	{useRead, "help.objects.read"},
	{useRemember, "help.objects.remember"},
	{useWrite, "help.objects.write"},
	{useRules, "help.objects.rules"},
	{useCollect, "help.objects.collect"},
	{useSetup, "help.objects.setup"},
}

// objectRow places one object of the command table: its group, and for a single command (no verb) the locale key of
// its one-line summary. A group's summary is its description in commandGroups, so its key is empty.
type objectRow struct {
	word, use, summary string
}

// objectOverview places every object of the command table in one group. Within a group, the order is this one.
var objectOverview = []objectRow{
	{"welcome", useStart, "obj.welcome"}, {"to-handle", useStart, "obj.to-handle"}, {"brief", useStart, "obj.brief"},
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

	{"help", useSetup, "obj.help"}, {"demo", useSetup, "obj.demo"}, {"backup", useSetup, "obj.backup"},
	{"connection", useSetup, "obj.connection"}, {"serve", useSetup, "obj.serve"}, {"mcp", useSetup, "obj.mcp"},
	{"client-key", useSetup, ""}, {"repo", useSetup, ""}, {"routing", useSetup, ""}, {"route", useSetup, "obj.route"},
	{"mode", useSetup, ""}, {"checkpoint", useSetup, ""}, {"setting", useSetup, ""}, {"report", useSetup, ""},
}

// objectSummary is the one-line description of a top-level object, false when it has none.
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

// objectEffects is the strongest effect of the verbs of each top-level object of the command table. It is a check of
// the table, not a grouping: the groups are the ones of objectOverview.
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

// objectsOverview is the list of the objects for `visum --help`: the heading, then one section per group, each object
// on one line.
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

// mainHelp is the page of `visum --help`: the usage, the global options and the objects. The English layout of the
// options is the one the CLI has always printed; the words are in the catalogue.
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

// mainOption writes one global option: its flag in a column of 13, its text after it (two spaces when the flag is
// longer than the column).
func mainOption(b *strings.Builder, flag, text string) {
	if len(flag) >= 13 {
		fmt.Fprintf(b, "  %s  %s\n", flag, text)
		return
	}
	fmt.Fprintf(b, "  %-13s%s\n", flag, text)
}

// writeVerbsRequired is the usage failure of an object called without its verb (`visum topic`): the failure, then the
// verbs of the object, one line each, on the error stream. The exit code is the usage one, as it always was; the JSON
// envelope keeps its reason and fix only.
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

// verbSeparators are where the description of a verb may stop on its line, outside its parentheses: before a
// parenthesis, a colon, a semicolon or a comma.
var verbSeparators = []string{" (", ": ", "; ", ", "}

// oneSentence is the first sentence of a help text, on one line of at most limit characters. Too long, it stops at the
// last separator that fits (a clause is clearer than a cut word), else at the last word that fits, with "..." on the
// end. An abbreviation ("e.g.") does not end the sentence.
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

// minClause is the shortest clause a verb's line keeps when it stops before a separator.
const minClause = 12
