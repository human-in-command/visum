// The native `style seed` command (issue #445): the profile style facts of every non-owner human
// become weak low-trust proposals, the weakest fact source naming the row. Idempotent, and never
// touching a validated line.
package main

import (
	"context"
	"database/sql"
	"io"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// styleSeedDecl is the native `style seed` (no options).
func styleSeedDecl() commandDecl {
	return commandDecl{}
}

// styleSeedVerb answers `style seed` (`style amorcer`): reads the profile style facts of every
// non-owner human, turns each into a weak style proposal, and proposes it. Answers a summary.
func styleSeedVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	rapport := styleSeedRapport{}

	facts, err := native.db.StyleFacts(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	pids := make([]int64, 0, len(facts))
	for pid := range facts {
		pids = append(pids, pid)
	}
	sort.Slice(pids, func(i, j int) bool { return pids[i] < pids[j] })

	txErr := native.db.TxConn(ctx, func(c *sql.Conn) error {
		for _, pid := range pids {
			if stop, err := styleSeedOne(ctx, c, native, v.globals.actor, pid, facts[pid], &rapport); stop {
				return err
			}
		}
		return nil
	})
	if txErr != nil {
		return failUsage(native, internal, txErr.Error(), wantJSON, stdout, stderr)
	}

	resume := native.rt.tr.T("msg.services_style.seed_summary",
		core.IntParam("crees", int64(len(rapport.Crees))),
		core.IntParam("versions", int64(len(rapport.NewVersions))),
		core.IntParam("inchanges", int64(len(rapport.Inchanges))),
		core.IntParam("ignores", int64(len(rapport.Ignores)))) //nolint:misspell // message parameter names, shared with Python
	data := objectOf(
		fld("crees", styleSeedEntriesValue(rapport.Crees)),                    //nolint:misspell // internal key, translated at the boundary
		fld("nouvelles_versions", styleSeedEntriesValue(rapport.NewVersions)), //nolint:misspell // internal key, translated at the boundary
		fld("inchanges", styleSeedEntriesValue(rapport.Inchanges)),            //nolint:misspell // internal key, translated at the boundary
		fld("ignores", styleSeedIgnoresValue(rapport.Ignores)),                //nolint:misspell // internal key, translated at the boundary
		fld("resume", core.StringValue(resume)),                               //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// styleSeedOne proposes the weak style of one person's facts, or files why nothing was usable.
func styleSeedOne(ctx context.Context, c *sql.Conn, native nativeRead, actor string, pid int64,
	fs map[string]any, rapport *styleSeedRapport) (bool, error) {
	prop := styleSeedProposal(fs)
	slug, _ := fs["slug"].(string)
	if ok, _ := core.ValidateStyleProposal(prop, native.rt.tr); !ok {
		rapport.Ignores = append(rapport.Ignores, styleSeedIgnore{ //nolint:misspell // internal key, translated at the boundary
			Person: slug, Reason: native.rt.tr.T("msg.services_style.nothing_usable")}) //nolint:misspell // message key, shared with Python
		return false, nil
	}
	input := store.StyleProposeInput{
		Cle: map[string]any{
			"personne_id": pid,
			"groupe_id":   nil,
			"canal_type":  nil,
			"canal_id":    nil,
			"sujet_id":    nil,
		},
		Values: core.NormalizeStyleProposal(prop),
		Source: styleSeedSource(fs),
		By:     actor,
		Now:    nowISO(native),
	}
	answer, err := native.db.StyleProposeOnConn(ctx, c, input)
	if err != nil {
		return true, err
	}
	entry := styleSeedEntry{ID: answer.ID, Person: slug}
	switch answer.Action {
	case "cree":
		rapport.Crees = append(rapport.Crees, entry)
	case "nouvelle_version":
		rapport.NewVersions = append(rapport.NewVersions, entry)
	default:
		rapport.Inchanges = append(rapport.Inchanges, entry)
	}
	return false, nil
}

// styleSeedProposal builds the weak proposal of one person's style facts: the address form from the
// informal/formal fact, the tone and moment facts as notes, low trust.
func styleSeedProposal(fs map[string]any) core.StyleProposal {
	// The person is the seeded one, out of the file's scope: the check only needs a present person.
	prop := core.StyleProposal{HasPerson: true, Person: "x"}
	if fAny, ok := fs["style_tutoiement"].(map[string]any); ok { //nolint:misspell // stored attribute, shared with Python
		addr := core.AddressFormFromFact(cmdRowString(fAny, "valeur"))
		prop.AddressForm = &addr
	}
	notes := []string{}
	if fAny, ok := fs["style_ton"].(map[string]any); ok { //nolint:misspell // stored attribute, shared with Python
		notes = append(notes, "ton : "+cmdRowString(fAny, "valeur")) //nolint:misspell // French note prefix, shared with Python
	}
	if fAny, ok := fs["style_moment"].(map[string]any); ok { //nolint:misspell // stored attribute, shared with Python
		notes = append(notes, "moment : "+cmdRowString(fAny, "valeur")) //nolint:misspell // French note prefix, shared with Python
	}
	if len(notes) > 0 {
		text := core.PreviewText(strings.Join(notes, " ; "), core.StyleTextMax["notes"])
		prop.Notes = &text
	}
	prop.Trust = strPtr(core.StyleTrustLow)
	return prop
}

// styleSeedSource is the weakest source of a person's style facts: an assumed fact wins over a
// deduced one, and anything else leaves the proposal observed.
func styleSeedSource(fs map[string]any) string {
	source := "observe"
	for key, fAny := range fs {
		if key == "slug" {
			continue
		}
		f, ok := fAny.(map[string]any)
		if !ok {
			continue
		}
		switch cmdRowString(f, "source") {
		case "suppose":
			return "suppose"
		case "deduit":
			source = "deduit"
		}
	}
	return source
}

// styleSeedRapport is the collected result of `style seed`.
type styleSeedRapport struct {
	Crees       []styleSeedEntry
	NewVersions []styleSeedEntry
	Inchanges   []styleSeedEntry
	Ignores     []styleSeedIgnore
}

// styleSeedEntry is one accepted seed proposal.
type styleSeedEntry struct {
	ID     int64
	Person string
}

// styleSeedEntriesValue is the list of accepted seed proposals.
func styleSeedEntriesValue(entries []styleSeedEntry) core.Value {
	values := make([]core.Value, len(entries))
	for i, entry := range entries {
		values[i] = objectOf(
			fld("id", core.IntValue(entry.ID)),
			fld("personne", core.StringValue(entry.Person)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(values)
}

// styleSeedIgnore is one ignored seed person.
type styleSeedIgnore struct {
	Person string
	Reason string
}

// styleSeedIgnoresValue is the list of ignored seed persons.
func styleSeedIgnoresValue(ignores []styleSeedIgnore) core.Value {
	values := make([]core.Value, len(ignores))
	for i, ignore := range ignores {
		values[i] = objectOf(
			fld("personne", core.StringValue(ignore.Person)), //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(ignore.Reason)),   //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(values)
}
