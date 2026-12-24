// The native style write commands (issue #445): `style import` reads a JSON file of style proposals
// and proposes them (`--dry-run` computes the plan without writing), `style seed` turns the profile
// style facts into weak proposals. Both are idempotent and never touch a validated line; the
// owner-gated verbs (`style validate`, `style refuse`) stay with Python.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// styleImportDecl is the native `style import --file PATH [--dry-run]`.
func styleImportDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--file", dest: "fichier", kind: optText, required: true, help: "arg.fichier"}, //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                //nolint:misspell // internal dest name
		},
	}
}

// errStyleDryRun is the marker error that makes the import transaction roll back.
var errStyleDryRun = errors.New("style dry run")

// styleImportVerb answers `style import` (`style importer`): reads a JSON file of style proposals,
// validates and scopes each one, proposes it in a transaction, and answers a summary. With
// `--dry-run` the same plan is computed but nothing is written.
func styleImportVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	file := v.text("fichier") //nolint:misspell // internal dest name
	raw, err := os.ReadFile(file)
	if err != nil {
		reason := native.rt.tr.T("msg.services_style.file_unreadable",
			core.StringParam("fichier", file), core.StringParam("erreur", err.Error())) //nolint:misspell // message parameter names, shared with Python
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		reason := native.rt.tr.T("msg.services_style.file_unreadable",
			core.StringParam("fichier", file), core.StringParam("erreur", err.Error())) //nolint:misspell // message parameter names, shared with Python
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	items, isList := decoded.([]any)
	if !isList {
		reason := native.rt.tr.T("msg.services_style.not_a_list") //nolint:misspell // message parameter names, shared with Python
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}

	dryRun := v.flag("a_sec") //nolint:misspell // internal dest name
	rapport := styleImportRapport{Total: len(items), DryRun: dryRun}
	vues := map[[5]any]bool{}

	ctx := context.Background()
	txErr := native.db.TxConn(ctx, func(c *sql.Conn) error {
		for i, rawAny := range items {
			rawItem, isObject := rawAny.(map[string]any)
			if !isObject {
				rapport.Rejects = append(rapport.Rejects, styleImportReject{
					Index: i, Person: core.NullValue(),
					Reasons: []string{native.rt.tr.T("msg.style.not_object")},
				})
				continue
			}
			entry, reject, err := styleImportItem(ctx, c, native, v.globals.actor, i, rawItem, vues)
			if err != nil {
				return err
			}
			if reject != nil {
				rapport.Rejects = append(rapport.Rejects, *reject)
				continue
			}
			styleImportRecord(&rapport, entry)
		}
		if dryRun {
			return errStyleDryRun
		}
		return nil
	})
	if txErr != nil && !errors.Is(txErr, errStyleDryRun) {
		return failUsage(native, internal, txErr.Error(), wantJSON, stdout, stderr)
	}

	aSec := ""
	if dryRun {
		aSec = native.rt.tr.T("msg.services_style.dry_run_suffix") //nolint:misspell // message parameter names, shared with Python
	}
	resume := native.rt.tr.T("msg.services_style.import_summary",
		core.IntParam("crees", int64(len(rapport.Crees))),
		core.IntParam("versions", int64(len(rapport.NewVersions))),
		core.IntParam("inchanges", int64(len(rapport.Inchanges))),
		core.IntParam("rejetes", int64(len(rapport.Rejects))),
		core.StringParam("a_sec", aSec)) //nolint:misspell // message parameter names, shared with Python
	data := objectOf(
		fld("a_sec", core.BoolValue(rapport.DryRun)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(rapport.Total))),
		fld("crees", styleImportEntriesValue(rapport.Crees, false)),                    //nolint:misspell // internal key, translated at the boundary
		fld("nouvelles_versions", styleImportEntriesValue(rapport.NewVersions, false)), //nolint:misspell // internal key, translated at the boundary
		fld("inchanges", styleImportEntriesValue(rapport.Inchanges, true)),             //nolint:misspell // internal key, translated at the boundary
		fld("rejetes", styleImportRejectsValue(rapport.Rejects)),                       //nolint:misspell // internal key, translated at the boundary
		fld("resume", core.StringValue(resume)),                                        //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// styleImportRecord files one accepted import item in its report bucket.
func styleImportRecord(rapport *styleImportRapport, entry *styleImportEntry) {
	switch entry.State {
	case "cree":
		rapport.Crees = append(rapport.Crees, *entry)
	case "nouvelle_version":
		rapport.NewVersions = append(rapport.NewVersions, *entry)
	default:
		entry.StateText = entry.State
		rapport.Inchanges = append(rapport.Inchanges, *entry)
	}
}

// styleImportRapport is the collected result of `style import`.
type styleImportRapport struct {
	DryRun      bool
	Total       int
	Crees       []styleImportEntry
	NewVersions []styleImportEntry
	Inchanges   []styleImportEntry
	Rejects     []styleImportReject
}

// styleImportEntry is one accepted import item.
type styleImportEntry struct {
	Index     int
	ID        int64
	Person    string
	State     string
	StateText string
}

// styleImportEntriesValue is the list of accepted import items (`crees` / `nouvelles_versions` /
// `inchanges`), the unchanged ones carrying their state.
func styleImportEntriesValue(entries []styleImportEntry, withState bool) core.Value {
	values := make([]core.Value, len(entries))
	for i, entry := range entries {
		fields := []core.Field{
			fld("index", core.IntValue(int64(entry.Index))),
			fld("id", core.IntValue(entry.ID)),
			fld("personne", core.StringValue(entry.Person)), //nolint:misspell // internal key, translated at the boundary
		}
		if withState {
			fields = append(fields, fld("etat", core.StringValue(entry.StateText))) //nolint:misspell // internal key, translated at the boundary
		}
		values[i] = objectOf(fields...)
	}
	return core.ListValue(values)
}

// styleImportReject is one rejected import item. Person is the raw person reference of the item
// (null when the item is not even a JSON object).
type styleImportReject struct {
	Index   int
	Person  core.Value
	Reasons []string
}

// styleImportRejectsValue is the list of rejected import items (`rejetes`).
func styleImportRejectsValue(rejects []styleImportReject) core.Value {
	values := make([]core.Value, len(rejects))
	for i, reject := range rejects {
		values[i] = objectOf(
			fld("index", core.IntValue(int64(reject.Index))),
			fld("personne", reject.Person),                  //nolint:misspell // internal key, translated at the boundary
			fld("raisons", stringListValue(reject.Reasons)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(values)
}

// styleImportItem validates and proposes one import item inside the open transaction. A database
// failure propagates: the whole import rolls back, exactly as the Python transaction does.
func styleImportItem(ctx context.Context, c *sql.Conn, native nativeRead, actor string, index int,
	rawItem map[string]any, vues map[[5]any]bool) (*styleImportEntry, *styleImportReject, error) {
	personRaw, _ := rawItem["personne"] //nolint:misspell // stored field name, shared with Python
	personValue := jsonValueOf(personRaw)
	prop := styleProposalOfItem(rawItem)
	ok, erreurs := core.ValidateStyleProposal(prop, native.rt.tr)
	if !ok {
		return nil, &styleImportReject{Index: index, Person: personValue, Reasons: erreurs}, nil
	}
	cle, raisons, personSlug := styleImportScope(ctx, c, native, rawItem, prop)
	if len(raisons) > 0 {
		return nil, &styleImportReject{Index: index, Person: personValue, Reasons: raisons}, nil
	}
	fp := [5]any{
		cle["personne_id"], cle["groupe_id"], cle["canal_type"], cle["canal_id"], cle["sujet_id"],
	}
	if vues[fp] {
		return nil, &styleImportReject{Index: index, Person: personValue,
			Reasons: []string{native.rt.tr.T("msg.services_style.duplicate_scope")}}, nil //nolint:misspell // message key, shared with Python
	}
	vues[fp] = true
	input := store.StyleProposeInput{
		Cle:    cle,
		Values: core.NormalizeStyleProposal(prop),
		Source: "observe",
		By:     actor,
		Now:    nowISO(native),
	}
	answer, err := native.db.StyleProposeOnConn(ctx, c, input)
	if err != nil {
		return nil, nil, err
	}
	return &styleImportEntry{Index: index, ID: answer.ID, Person: personSlug, State: answer.Action}, nil, nil
}

// styleProposalOfItem converts one raw JSON import item into a typed StyleProposal.
func styleProposalOfItem(raw map[string]any) core.StyleProposal {
	prop := core.StyleProposal{}
	if pers, ok := raw["personne"]; ok { //nolint:misspell // stored field name, shared with Python
		if _, isBool := pers.(bool); !isBool {
			prop.Person = anyString(pers)
			prop.HasPerson = prop.Person != ""
		}
	}
	for key := range raw {
		if !slices.Contains(core.StyleProposalFields, key) {
			prop.ExtraFields = append(prop.ExtraFields, key)
		}
	}
	sort.Strings(prop.ExtraFields)
	for _, field := range []struct {
		name string
		dest **string
	}{
		{"groupe", &prop.Group},
		{"canal", &prop.Channel},
		{"sujet", &prop.Topic},
		{"tutoiement", &prop.AddressForm},
		{"registre", &prop.Register},
		{"longueur", &prop.Length},
		{"emojis", &prop.Emojis},
		{"confiance", &prop.Trust},
		{"canal_type", &prop.ChannelType},
		{"ouverture", &prop.Opening},
		{"cloture", &prop.Closing},
		{"langue", &prop.Language},
		{"notes", &prop.Notes},
	} {
		if v, ok := raw[field.name]; ok && v != nil {
			s := anyString(v)
			*field.dest = &s
		}
	}
	styleProposalExamplesOfItem(raw, &prop)
	return prop
}

// styleProposalExamplesOfItem reads the examples of one raw import item: a JSON list directly, or a
// JSON text holding a list (the stored shape); anything else leaves them invalid.
func styleProposalExamplesOfItem(raw map[string]any, prop *core.StyleProposal) {
	ex, ok := raw["exemples"] //nolint:misspell // stored field name, shared with Python
	if !ok || ex == nil {
		return
	}
	prop.HasExamples = true
	if list, isList := ex.([]any); isList {
		prop.Examples = make([]string, 0, len(list))
		for _, x := range list {
			prop.Examples = append(prop.Examples, anyString(x))
		}
		prop.ExamplesValid = true
		return
	}
	if s, isStr := ex.(string); isStr {
		if decoded, err := styleExamplesJSON(s); err == nil {
			prop.Examples = decoded
			prop.ExamplesValid = true
		}
	}
}

// styleExamplesJSON parses examples from a JSON text holding a list.
func styleExamplesJSON(raw string) ([]string, error) {
	var decoded []any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(decoded))
	for _, x := range decoded {
		out = append(out, anyString(x))
	}
	return out, nil
}

// styleImportScope resolves the scope of one import item: personne/groupe first, then canal and
// sujet for every item alike (the Python service resolves them whatever the person branch found).
// It returns the cle map, the rejection reasons, and the person slug as the report shows it (the
// wildcard default names `*`, or `groupe:<ref>` when a group narrows it).
func styleImportScope(ctx context.Context, c *sql.Conn, native nativeRead,
	raw map[string]any, prop core.StyleProposal) (map[string]any, []string, string) {
	cle := map[string]any{
		"personne_id": nil,
		"groupe_id":   nil,
		"canal_type":  nil,
		"canal_id":    nil,
		"sujet_id":    nil,
	}
	if prop.ChannelType != nil {
		cle["canal_type"] = *prop.ChannelType
	}
	raisons := []string{}
	slug := ""
	if isTous(prop.Person) {
		slug = styleImportEveryone(ctx, c, native, raw, cle, &raisons)
	} else {
		slug = styleImportPerson(ctx, c, native, prop.Person, cle, &raisons)
	}
	raisons = append(raisons, styleImportChannel(ctx, c, native, raw, cle)...)
	raisons = append(raisons, styleImportTopic(ctx, c, native, raw, cle)...)
	return cle, raisons, slug
}

// styleImportEveryone resolves the wildcard default scope: no person, optionally narrowed by a
// group; it answers the slug the report shows.
func styleImportEveryone(ctx context.Context, c *sql.Conn, native nativeRead,
	raw map[string]any, cle map[string]any, raisons *[]string) string {
	g, ok := raw["groupe"] //nolint:misspell // stored field name, shared with Python
	if !ok || g == nil {
		return "*"
	}
	ref := anyString(g)
	if ref == "" {
		return "*"
	}
	group, err := store.ResolveGroupOnConn(ctx, c, ref)
	if err != nil {
		*raisons = append(*raisons, styleGroupError(native, ref, err))
		return "groupe:" + ref
	}
	cle["groupe_id"] = cmdMustInt(group, "id")
	return "groupe:" + ref
}

// styleImportPerson resolves the person of one import item exactly (an approximate match is
// refused before anything is written) and answers its slug.
func styleImportPerson(ctx context.Context, c *sql.Conn, native nativeRead, pers string,
	cle map[string]any, raisons *[]string) string {
	person, err := store.ResolvePersonWriteOnConn(ctx, c, pers)
	switch {
	case err != nil:
		*raisons = append(*raisons, stylePersonError(ctx, c, native, pers, err))
		return ""
	case !core.WriteResolutionOK(person.Fuzzy, person.Score):
		refused := native.rt.tr.T("msg.services_memoire.fuzzy_write_refused", //nolint:misspell // message key, shared with Python
			core.StringParam("ref", pers), core.IntParam("id", person.ID),
			core.StringParam("nom", person.Name), core.StringParam("slug", person.Slug)) //nolint:misspell // locale parameter names
		*raisons = append(*raisons, native.rt.tr.T("msg.services_style.person_error", //nolint:misspell // message key, shared with Python
			core.StringParam("erreur", refused))) //nolint:misspell // message parameter name, shared with Python
	case person.IsOwner:
		*raisons = append(*raisons, native.rt.tr.T("msg.services_style.person_is_owner")) //nolint:misspell // message key, shared with Python
	default:
		cle["personne_id"] = person.ID
	}
	return person.Slug
}

// styleImportChannel resolves the optional channel of one import item.
func styleImportChannel(ctx context.Context, c *sql.Conn, native nativeRead,
	raw map[string]any, cle map[string]any) []string {
	ch, ok := raw["canal"] //nolint:misspell // stored field name, shared with Python
	if !ok || ch == nil {
		return nil
	}
	canal, err := store.FindStyleChannelOnConn(ctx, c, anyString(ch), native.rt.tr)
	if err != nil {
		return []string{err.Error()}
	}
	cle["canal_id"] = cmdMustInt(canal, "id")
	return nil
}

// styleImportTopic resolves the optional topic of one import item: a slug (text), never a number.
func styleImportTopic(ctx context.Context, c *sql.Conn, native nativeRead,
	raw map[string]any, cle map[string]any) []string {
	subj, ok := raw["sujet"] //nolint:misspell // stored field name, shared with Python
	if !ok || subj == nil {
		return nil
	}
	text, isText := subj.(string)
	if !isText {
		return []string{native.rt.tr.T("msg.services_style.topic_slug_expected")} //nolint:misspell // message key, shared with Python
	}
	topic, err := native.db.ResolveStyleTopicOnConn(ctx, c, text)
	if err != nil {
		if errors.Is(err, store.ErrTopicNotFound) {
			return []string{native.rt.tr.T("msg.services_memoire.topic_not_found",
				core.StringParam("ref", text))} //nolint:misspell // locale parameter name
		}
		return []string{err.Error()}
	}
	cle["sujet_id"] = cmdMustInt(topic, "id")
	return nil
}

// stylePersonError words a person resolution failure as the Python service embeds it: the catalogue
// message of the failure, wrapped in the style person error line.
func stylePersonError(ctx context.Context, c *sql.Conn, native nativeRead, ref string, err error) string {
	tr := native.rt.tr
	detail := err.Error()
	switch {
	case errors.Is(err, store.ErrPersonNotFound):
		detail = tr.T("msg.services_memoire.person_not_found", core.StringParam("ref", ref))
	case errors.Is(err, store.ErrAmbiguousPerson):
		if candidates, candErr := store.AmbiguousPersonCandidates(ctx, c, ref); candErr == nil {
			detail = tr.T("msg.services_memoire.ambiguous_person",
				core.StringParam("ref", ref), core.StringParam("candidats", candidates)) //nolint:misspell // locale parameter name
		}
	}
	return tr.T("msg.services_style.person_error", core.StringParam("erreur", detail)) //nolint:misspell // message parameter names, shared with Python
}

// styleGroupError words a group resolution failure with its catalogue message.
func styleGroupError(native nativeRead, ref string, err error) string {
	if errors.Is(err, store.ErrGroupNotFound) {
		return native.rt.tr.T("msg.services_regles.entity_not_found",
			core.StringParam("genre", native.rt.tr.T("msg.services_regles.kind_group")), //nolint:misspell // locale parameter name
			core.StringParam("ref", ref)) //nolint:misspell // locale parameter name
	}
	return err.Error()
}

// isTous reports whether a person reference names the default "everyone" scope.
func isTous(pers string) bool {
	switch strings.ToLower(strings.TrimSpace(pers)) {
	case "*", "tous", "tout", "defaut", "d\u00e9faut", "default": //nolint:misspell // stored TOUS values, shared with Python
		return true
	}
	return false
}
