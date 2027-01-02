// Read-only: the trace of every rule shown is returned, and `brief` never writes it.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type BriefToKnowOptions struct {
	ToKnowOptions
	Moments  []string
	TopicID  *int64
	CaseIDs  []int64
	SpaceID  *int64
	ShownIDs []int64
	Embedder core.Embedder
	Model    string
}

// A part that cannot be read is left out with a warning, never failing the whole block.
func (d *DB) BriefToKnow(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions,
	tr *core.Translator) ToKnowBlock {
	moments := opts.Moments
	if len(moments) == 0 {
		moments = []string{"writing"}
	}
	if strings.TrimSpace(opts.NowISO) == "" {
		opts.NowISO = d.nowISO()
	}
	out := ToKnowBlock{Trace: []ruleTraceEntry{}}
	cuts := []string{}
	warn := func(part string, err error) {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, part, err))
	}

	rules, trace, rcuts := d.briefRulesPart(ctx, sit, opts, moments, tr, warn)
	cuts = append(cuts, rcuts...)
	out.Trace = trace

	people, pcut, err := d.toKnowPeople(ctx, sit.People, tr)
	if err != nil {
		warn("personnes", err)
	} else if pcut != "" {
		cuts = append(cuts, pcut)
	}

	state, spaceUncertain := d.briefState(ctx, sit, opts.ToKnowOptions, tr, warn)
	if len(sit.People) > 0 && spaceUncertain {
		cuts = append(cuts, core.WhichSpaceCut(tr))
	}
	if len(opts.ShownIDs) > 0 {
		state = core.StateWithoutRepeat(state, opts.ShownIDs)
	}

	forgotten, ferr := d.briefForgotten(ctx, sit, opts, tr)
	if ferr != nil {
		warn("oublis", ferr)
		forgotten = []string{}
	}

	check, key, cerr := d.toKnowCheck(ctx, trace, ToKnowBlockOptions{
		ToKnowOptions: opts.ToKnowOptions, EmbeddingModel: opts.Model, WithCheck: true,
	}, tr)
	if cerr != nil {
		warn("a_verifier", cerr)
	} else if check != "" {
		out.Trace = append(out.Trace, ruleTraceEntry{moment: toCheckMoment, signalKey: key})
	}

	useful, uerr := d.briefUseful(ctx, sit, opts, tr)
	if uerr != nil {
		warn("utile", uerr)
	}

	parts := core.ToKnowParts{
		People:    core.ListValue(core.BriefPeople(people)),
		Rules:     toKnowRuleValues(rules),
		State:     core.ObjectValue(state),
		Forgotten: stringList(forgotten),
		ToCheck:   core.StringValue(check),
		Useful:    useful,
	}
	out.Block = core.AssembleToKnow(parts, cuts)
	return out
}

func (d *DB) briefState(ctx context.Context, sit ToKnowSituation, opts ToKnowOptions, tr *core.Translator,
	warn func(string, error)) (core.OrderedObject, bool) {
	state := core.NewOrderedObject()
	spaceUncertain := false
	opts.by = d.keyCaller
	if err := d.readConn(ctx, func(c *sql.Conn) error {
		var serr error
		if len(sit.People) > 0 {
			if spaceUncertain, serr = spaceUncertainOnConn(ctx, c, sit); serr != nil {
				warn("etat", serr)
				spaceUncertain = false
			}
		}
		state, serr = toKnowStateOnConn(ctx, c, sit, opts, spaceUncertain, tr)
		if serr != nil {
			warn("etat", serr)
			state = core.NewOrderedObject()
		}
		return nil
	}); err != nil {
		warn("etat", err)
	}
	return state, spaceUncertain
}

func (d *DB) briefRulesPart(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions, moments []string,
	tr *core.Translator, warn func(string, error)) ([]BriefRuleLine, []ruleTraceEntry, []string) {
	rules, trace, cuts, err := d.briefRules(ctx, sit, opts, moments, tr)
	if err != nil {
		warn("regles", err)
		return []BriefRuleLine{}, []ruleTraceEntry{}, []string{}
	}
	return rules, trace, cuts
}

func (d *DB) briefRules(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions,
	moments []string, tr *core.Translator) ([]BriefRuleLine, []ruleTraceEntry, []string, error) {
	var lines []BriefRuleLine
	var trace []ruleTraceEntry
	var cuts []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		stored := storedRulesOf(loaded)
		target, err := briefRuleTargetsOnConn(ctx, c, sit, opts)
		if err != nil {
			return err
		}
		shown, left := core.RulesToShow(stored, moments, target, opts.NowISO, core.ToKnowMaxGeneral)
		cuts = briefMoreRulesCuts(tr, moments, left)
		for _, pair := range shown {
			lines, trace = appendBriefRule(lines, trace, pair.Rule, pair.Moment, opts.Location)
		}
		if opts.TopicID != nil && !containsString(moments, "writing") {
			shownWriting, _ := core.RulesToShow(stored, []string{"writing"}, target, opts.NowISO, 0)
			lines, trace = appendBriefTopicRules(lines, trace, shownWriting, opts.Location)
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if cuts == nil {
		cuts = []string{}
	}
	return lines, trace, cuts, nil
}

func briefMoreRulesCuts(tr *core.Translator, moments []string, left map[string]int) []string {
	cuts := []string{}
	for _, moment := range moments {
		if n := left[moment]; n > 0 {
			cuts = append(cuts, core.MoreRulesCut(tr, n, moment))
		}
	}
	return cuts
}

func appendBriefRule(lines []BriefRuleLine, trace []ruleTraceEntry,
	rule core.StoredRule, moment string, loc *time.Location) ([]BriefRuleLine, []ruleTraceEntry) {
	return append(lines, briefRuleLineOf(rule, loc)), append(trace, ruleTraceEntry{ruleID: rule.ID, moment: moment})
}

func appendBriefTopicRules(lines []BriefRuleLine, trace []ruleTraceEntry,
	writing []core.RuleMoment, loc *time.Location) ([]BriefRuleLine, []ruleTraceEntry) {
	shownIDs := map[int64]bool{}
	for _, line := range lines {
		shownIDs[line.ID] = true
	}
	for _, pair := range writing {
		if len(pair.Rule.Targets.Topic) == 0 || shownIDs[pair.Rule.ID] {
			continue
		}
		lines, trace = appendBriefRule(lines, trace, pair.Rule, "writing", loc)
	}
	return lines, trace
}

func briefRuleTargetsOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation,
	opts BriefToKnowOptions) (core.RuleTargetSet, error) {
	set := core.RuleTargetSet{Person: append([]int64(nil), sit.People...)}
	if len(sit.People) > 0 {
		rows, err := rowMap(ctx, c, "SELECT DISTINCT groupe_id FROM groupe_membre WHERE valide_au IS NULL "+
			"AND personne_id IN ("+placeHolders(len(sit.People))+")", intArgs(sit.People)...)
		if err != nil {
			return set, err
		}
		for _, row := range rows {
			set.Group = append(set.Group, mustInt(row, "groupe_id"))
		}
	}
	if opts.TopicID != nil {
		set.Topic = []int64{*opts.TopicID}
	}
	if len(opts.CaseIDs) > 0 {
		set.Case = append([]int64(nil), opts.CaseIDs...)
	}
	if sit.Message != nil {
		set.Message = []int64{mustInt(sit.Message, "id")}
	}
	if sit.Channel != nil {
		set.Discussion = []int64{mustInt(sit.Channel, "id")}
		kind := rowString(sit.Channel, "type")
		if kind != "" {
			set.ConversationType = []string{kind}
		}
		if id := intPtr(sit.Channel, "compte_id"); id != nil {
			set.Account = []int64{*id}
		}
		if opts.SpaceID != nil {
			set.Space = []int64{*opts.SpaceID}
		} else if id := intPtr(sit.Channel, "espace_id"); id != nil {
			set.Space = []int64{*id}
		}
	} else if opts.SpaceID != nil {
		set.Space = []int64{*opts.SpaceID}
	}
	return set, nil
}

func (d *DB) briefForgotten(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions,
	tr *core.Translator) ([]string, error) {
	out := []string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		forgotten, err := d.briefForgottenOnConn(ctx, c, sit, opts, tr)
		if err != nil {
			return err
		}
		out = forgotten
		return nil
	})
	return out, err
}

func (d *DB) briefForgottenOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts BriefToKnowOptions,
	tr *core.Translator) ([]string, error) {
	forgotten := core.ForgottenOptions{}
	m := sit.Message
	if m != nil {
		mid := mustInt(m, "id")
		forgotten.MessageID = &mid
		rows, err := rowMap(ctx, c, "SELECT id FROM piece WHERE message_id=? AND lue_le IS NULL ORDER BY id", mid)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			forgotten.Attachments = append(forgotten.Attachments, mustInt(row, "id"))
		}
		if forgotten.ToList, err = piecesToListNote(ctx, c, mid, mustInt(m, "a_pieces") != 0, tr); err != nil {
			return nil, err
		}
	}
	sender := textPtr(m, "emetteur")
	fromOthers := m == nil || sender == nil || *sender == "autrui"
	forgotten.TopicAbsent = fromOthers && opts.TopicID == nil
	if forgotten.TopicAbsent {
		var err error
		if forgotten.KnownTopics, err = d.toKnowTopicSlugs(ctx, c, sit); err != nil {
			return nil, err
		}
	}
	if fromOthers && m != nil {
		var err error
		if forgotten.TicketAbsent, err = preflightTicketAbsentOnConn(ctx, c, mustInt(m, "id"),
			opts.TopicID, opts.CaseIDs); err != nil {
			return nil, err
		}
	}
	return core.ForgottenNotes(tr, forgotten), nil
}

func (d *DB) briefUseful(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions,
	tr *core.Translator) (core.Value, error) {
	space, err := d.briefSpace(ctx, sit)
	if err != nil || space == nil || *space {
		return core.NullValue(), err //nolint:nilerr // nothing is shown of a space nothing names
	}
	text, err := d.briefUsefulText(ctx, sit, opts)
	if err != nil {
		return core.NullValue(), err
	}
	if strings.TrimSpace(text) == "" {
		return core.NullValue(), nil
	}
	exclude, err := d.briefUsefulExclusions(ctx, sit)
	if err != nil {
		return core.NullValue(), err
	}
	var scope *SearchScope
	if opts.SpaceID != nil {
		scope = newBriefSpaceScope(*opts.SpaceID)
	}
	answer, err := d.Search(ctx, SearchOptions{
		Query: text, Types: []string{"message", "evenement"}, Limit: core.ToKnowMaxResults, Mixed: true,
		WithAutomated: true, Embedder: opts.Embedder, Model: opts.Model, Location: opts.Location,
		Exclude: exclude, Scope: scope,
	})
	if err != nil {
		return core.NullValue(), err
	}
	if len(answer.Results) == 0 {
		return core.NullValue(), nil
	}
	return briefUsefulValue(answer.Results), nil
}

// Leaves out what the brief already shows and the automated messages; another space is cut by SearchOptions.Scope.
func (d *DB) briefUsefulExclusions(ctx context.Context, sit ToKnowSituation) (map[core.SearchKey]bool, error) {
	exclude := map[core.SearchKey]bool{}
	if sit.Message != nil {
		exclude[core.SearchKey{Table: "message", ID: mustInt(sit.Message, "id")}] = true
	}
	for _, id := range sit.Precedents {
		exclude[core.SearchKey{Table: "message", ID: id}] = true
	}
	automated, _, err := d.SearchAutomatedIDs(ctx)
	if err != nil {
		return nil, err
	}
	for id := range automated {
		exclude[core.SearchKey{Table: "message", ID: id}] = true
	}
	if sit.Channel == nil {
		return exclude, nil
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		return excludeRows(ctx, c, exclude, "message",
			"SELECT id FROM message WHERE canal_id=? ORDER BY recu_le DESC LIMIT 10",
			mustInt(sit.Channel, "id"))
	})
	if err != nil {
		return nil, err
	}
	return exclude, nil
}

func excludeRows(ctx context.Context, c *sql.Conn, exclude map[core.SearchKey]bool, table, query string,
	args ...any) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id sql.NullInt64
	for rows.Next() {
		if err := rows.Scan(&id); err != nil {
			return err
		}
		exclude[core.SearchKey{Table: table, ID: id.Int64}] = true
	}
	return rows.Err()
}

func briefUsefulValue(hits []SearchResultItem) core.Value {
	results := make([]core.Value, 0, len(hits))
	for _, hit := range hits {
		obj := core.NewOrderedObject()
		obj.Set("type", core.StringValue(hit.Type))
		obj.Set("id", core.IntValue(hit.ID))
		if hit.Date != nil {
			obj.Set("date", core.StringValue(*hit.Date))
		}
		if hit.Person != nil && *hit.Person != "" {
			obj.Set("personne", core.StringValue(*hit.Person)) //nolint:misspell // internal key, translated at the boundary
		}
		// cut short, its secrets masked
		excerpt := ""
		if hit.Excerpt != nil {
			excerpt = *hit.Excerpt
		}
		short, _ := core.ExtractLine(core.MaskSecrets(core.ReadableSearchText(excerpt)), core.ToKnowExcerptShort)
		obj.Set("extrait", core.StringValue(short)) //nolint:misspell // internal key, translated at the boundary
		results = append(results, core.ObjectValue(obj))
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "incertain", Value: core.BoolValue(true)},    //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "resultats", Value: core.ListValue(results)}, //nolint:misspell // internal key, translated at the boundary
	))
}

// nil on a read failure, and then never shown.
func (d *DB) briefSpace(ctx context.Context, sit ToKnowSituation) (*bool, error) {
	var uncertain *bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		value, serr := spaceUncertainOnConn(ctx, c, sit)
		if serr != nil {
			return serr
		}
		uncertain = &value
		return nil
	})
	return uncertain, err
}

const briefUsefulBodyChars = 600

func (d *DB) briefUsefulText(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions) (string, error) {
	var query string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		parts := []string{}
		if opts.TopicID != nil {
			sujet, err := oneRow(ctx, c, "SELECT libelle FROM sujet WHERE id=?", *opts.TopicID)
			if err != nil {
				return err
			}
			if sujet != nil {
				parts = append(parts, rowString(sujet, "libelle"))
			}
		}
		first, _ := core.CutList(sit.People, core.ToKnowMaxResults)
		for _, pid := range first {
			person, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", pid)
			if err != nil {
				return err
			}
			if person != nil {
				parts = append(parts, rowString(person, "nom"))
			}
		}
		if sit.Message != nil {
			body := rowString(sit.Message, "corps_texte")
			if body == "" {
				body = rowString(sit.Message, "objet")
			}
			if runes := []rune(body); len(runes) > briefUsefulBodyChars {
				body = string(runes[:briefUsefulBodyChars])
			}
			parts = append(parts, body)
		}
		query = strings.TrimSpace(strings.Join(filterEmpty(parts), " "))
		return nil
	})
	return query, err
}

func filterEmpty(parts []string) []string {
	out := []string{}
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func (d *DB) BriefLastMessages(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions,
	tr *core.Translator) ([]core.Value, []int64, error) {
	if sit.Channel == nil {
		return []core.Value{}, []int64{}, nil
	}
	var out []core.Value
	var ids []int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		notID := int64(-1)
		if sit.Message != nil {
			notID = mustInt(sit.Message, "id")
		}
		rows, err := rowMap(ctx, c, "SELECT * FROM message WHERE canal_id=? AND id<>? AND "+unsealedMessageCondition("message")+" "+
			"ORDER BY recu_le DESC, id DESC LIMIT ?", mustInt(sit.Channel, "id"), notID, core.ToKnowMaxMessages)
		if err != nil {
			return err
		}
		for i := len(rows) - 1; i >= 0; i-- {
			row := rows[i]
			ids = append(ids, mustInt(row, "id"))
			text := rowString(row, "corps_texte")
			if text == "" {
				text = rowString(row, "objet")
			}
			at := localPtr(rowString(row, "recu_le"), opts.Location)
			out = append(out, core.ObjectValue(core.NewOrderedObject(
				core.Field{Key: "id", Value: core.IntValue(mustInt(row, "id"))},
				core.Field{Key: "auteur", Value: core.StringValue(briefAuthorLabel(row, tr))}, //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "le", Value: core.StringValue(*at)},                           //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "extrait", Value: core.StringValue(stateExcerpt(text))},       //nolint:misspell // internal key, translated at the boundary
			)))
		}
		return nil
	})
	if len(out) == 0 && err == nil {
		return []core.Value{}, []int64{}, nil
	}
	return out, ids, err
}

func (d *DB) BriefMeetingRuleHeld(ctx context.Context, sit ToKnowSituation, opts BriefToKnowOptions,
	trace []ruleTraceEntry) (bool, error) {
	held := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		target, err := briefRuleTargetsOnConn(ctx, c, sit, opts)
		if err != nil {
			return err
		}
		shown := map[int64]bool{}
		for _, entry := range trace {
			shown[entry.ruleID] = true
		}
		for _, rule := range core.FilterRulesForMoment(storedRulesOf(loaded), "meeting", target, opts.NowISO) {
			if !shown[rule.ID] {
				held = true
			}
		}
		return nil
	})
	return held, err
}

func newBriefSpaceScope(spaceID int64) *SearchScope {
	return &SearchScope{kind: searchScopeBriefSpace, spaceID: spaceID}
}

func briefSpaceSmallExcludeOnConn(ctx context.Context, c *sql.Conn, spaceID int64) (bool, map[int64]bool, error) {
	var admitted, excluded int
	if err := c.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(CASE WHEN espace_id=? THEN 1 ELSE 0 END),0), "+
			"COALESCE(SUM(CASE WHEN espace_id IS NOT ? THEN 1 ELSE 0 END),0) FROM canal",
		spaceID, spaceID).Scan(&admitted, &excluded); err != nil || excluded > admitted {
		return false, nil, err
	}
	if excluded == 0 {
		return true, nil, nil
	}
	ids, err := searchIDSet(ctx, c,
		"SELECT m.id FROM message m JOIN canal c ON c.id=m.canal_id WHERE c.espace_id IS NOT ?", spaceID)
	return true, ids, err
}

func briefSpaceEmbeddingExclusionSQL() string {
	return " AND NOT (objet_table='message' AND EXISTS (" +
		"SELECT 1 FROM message scm JOIN canal scc ON scc.id=scm.canal_id " +
		"WHERE scm.id=objet_id AND scc.espace_id IS NOT ?))"
}

func BriefPartMissingWarning(tr *core.Translator, part string, err error) string {
	return briefPartMissingWarning(tr, part, err)
}
