// The `to_know` block of `preflight open` (ported from `services_brief.a_savoir` with `moments=("writing",)`,
// `a_trier=True`, `utile=False`, `a_verifier=False`, `compact_generales=False`). Strictly read-only: the rule trace
// is returned for the caller to record via `TracePreflightRules` after inserting the pre-flight row.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PreflightToKnowOptions configures the `to_know` reading of `preflight open`.
type PreflightToKnowOptions struct {
	Channel  PreflightChannelFull
	PIDs     []int64
	TopicID  *int64
	Message  *PreflightMessageRow
	CaseIDs  []int64
	Moments  []string
	NowISO   string
	Location *time.Location
}

// PreflightToKnow assembles the `a_savoir` block and rule trace for `preflight open`. Any failing section is omitted
// with a warning so `a_savoir` never blocks opening a pre-flight.
func (d *DB) PreflightToKnow(ctx context.Context, opts PreflightToKnowOptions, tr *core.Translator) ToKnowBlock {
	moments := opts.Moments
	if len(moments) == 0 {
		moments = []string{"writing"}
	}
	sit, effTopicID, effCaseIDs := preflightToKnowSituation(opts)
	out := ToKnowBlock{}
	cuts := []string{}
	warn := func(part string, err error) {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, part, err))
	}

	rules := []BriefRuleLine{}
	if err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		var rcuts []string
		rules, out.Trace, rcuts, rerr = preflightToKnowRulesOnConn(ctx, c, sit, effTopicID, effCaseIDs, moments, opts, tr)
		if rerr != nil {
			warn("regles", rerr)
			rules, out.Trace = []BriefRuleLine{}, nil
			return nil
		}
		cuts = append(cuts, rcuts...)
		return nil
	}); err != nil {
		warn("regles", err)
	}

	people, pcut, err := d.toKnowPeople(ctx, sit.People, tr)
	if err != nil {
		warn("personnes", err)
	} else if pcut != "" {
		cuts = append(cuts, pcut)
	}

	state := core.NewOrderedObject()
	forgotten := []string{}
	spaceUncertain := false
	if err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		if len(sit.People) > 0 {
			if spaceUncertain, rerr = spaceUncertainOnConn(ctx, c, sit); rerr != nil {
				warn("etat", rerr)
				spaceUncertain = false
			}
		}
		if state, rerr = preflightToKnowStateOnConn(ctx, c, sit, opts, spaceUncertain, tr); rerr != nil {
			warn("etat", rerr)
			state = core.NewOrderedObject()
		}
		if forgotten, rerr = d.preflightToKnowForgottenOnConn(ctx, c, sit, opts.Message, effTopicID, effCaseIDs, tr); rerr != nil {
			warn("oublis", rerr)
			forgotten = []string{}
		}
		return nil
	}); err != nil {
		warn("etat", err)
	}

	if len(sit.People) > 0 && spaceUncertain {
		cuts = append(cuts, core.WhichSpaceCut(tr))
	}
	parts := core.ToKnowParts{
		People:    core.ListValue(people),
		Rules:     toKnowRuleValues(rules),
		State:     core.ObjectValue(state),
		Forgotten: stringList(forgotten),
	}
	out.Block = core.AssembleToKnow(parts, cuts)
	return out
}

func preflightToKnowSituation(opts PreflightToKnowOptions) (ToKnowSituation, *int64, []int64) {
	topicID := opts.TopicID
	var authorID *int64
	var msgRaw map[string]any
	cases := slices.Clone(opts.CaseIDs)
	if opts.Message != nil {
		msgRaw = opts.Message.Raw
		authorID = opts.Message.AuthorPersonID
		if topicID == nil {
			topicID = opts.Message.TopicID
		}
		if opts.Message.CaseID != nil {
			cases = append(cases, *opts.Message.CaseID)
		}
	}
	uniqueCases := make([]int64, 0, len(cases))
	for _, id := range cases {
		if !slices.Contains(uniqueCases, id) {
			uniqueCases = append(uniqueCases, id)
		}
	}
	chMap := map[string]any{"id": opts.Channel.ID, "type": opts.Channel.Type}
	if opts.Channel.AccountID != nil {
		chMap["compte_id"] = *opts.Channel.AccountID
	}
	if opts.Channel.SpaceID != nil {
		chMap["espace_id"] = *opts.Channel.SpaceID
	}
	sit := ToKnowSituation{
		People:  core.PersonOrder(authorID, opts.PIDs),
		Channel: chMap,
		Message: msgRaw,
	}
	return sit, topicID, uniqueCases
}

func preflightToKnowRulesOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, topicID *int64,
	caseIDs []int64, moments []string, opts PreflightToKnowOptions,
	tr *core.Translator) ([]BriefRuleLine, []ruleTraceEntry, []string, error) {
	loaded, err := loadRulesOnConn(ctx, c)
	if err != nil {
		return nil, nil, nil, err
	}
	target, err := preflightRuleTargetsOnConn(ctx, c, sit, topicID, caseIDs, opts.Message)
	if err != nil {
		return nil, nil, nil, err
	}
	stored := storedRulesOf(loaded)
	shown, left := core.RulesToShow(stored, moments, target, opts.NowISO, core.ToKnowMaxGeneral)
	cuts := []string{}
	for _, moment := range moments {
		if n := left[moment]; n > 0 {
			cuts = append(cuts, core.MoreRulesCut(tr, n, moment))
		}
	}
	byID := loadedRulesByID(loaded)
	lines := make([]BriefRuleLine, 0, len(shown))
	trace := make([]ruleTraceEntry, 0, len(shown))
	appendLine := func(r core.StoredRule, moment string) {
		line := BriefRuleLine{ID: r.ID, Text: r.Text, ToSort: r.ToSort}
		if entry, ok := byID[r.ID]; ok {
			line.EndsAt = localPtr(entry.rule.EndsAt, opts.Location)
		}
		lines = append(lines, line)
		trace = append(trace, ruleTraceEntry{ruleID: r.ID, moment: moment})
	}
	for _, pair := range shown {
		appendLine(pair.Rule, pair.Moment)
	}
	oldRules, moreToSort := core.RulesToSortForWriting(stored, target, opts.NowISO)
	if moreToSort > 0 {
		cuts = append(cuts, tr.M("msg.services_rule.more_to_sort", core.IntParam("n", int64(moreToSort))))
	}
	for _, r := range oldRules {
		appendLine(r, moments[0])
	}
	return lines, trace, cuts, nil
}

func preflightRuleTargetsOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, topicID *int64,
	caseIDs []int64, msg *PreflightMessageRow) (core.RuleTargetSet, error) {
	set := core.RuleTargetSet{Person: slices.Clone(sit.People)}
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
	if topicID != nil {
		set.Topic = []int64{*topicID}
	}
	if len(caseIDs) > 0 {
		set.Case = slices.Clone(caseIDs)
	}
	if msg != nil {
		set.Message = []int64{msg.ID}
	}
	if sit.Channel != nil {
		set.Discussion = []int64{mustInt(sit.Channel, "id")}
		if kind := rowString(sit.Channel, "type"); kind != "" {
			set.ConversationType = []string{kind}
		}
		if id := intPtr(sit.Channel, "compte_id"); id != nil {
			set.Account = []int64{*id}
		}
		if id := intPtr(sit.Channel, "espace_id"); id != nil {
			set.Space = []int64{*id}
		}
	}
	return set, nil
}

func preflightToKnowStateOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts PreflightToKnowOptions,
	spaceUncertain bool, tr *core.Translator) (core.OrderedObject, error) {
	state := core.NewOrderedObject()
	tkOpts := ToKnowOptions{NowISO: opts.NowISO, Location: opts.Location}
	if sit.Message != nil && sit.Channel != nil {
		answered, err := stateAnsweredOnConn(ctx, c, sit, tkOpts, tr)
		if err != nil {
			return state, err
		}
		if answered != nil {
			state.Set("deja_repondu", *answered)
		}
	}
	if sit.Channel != nil {
		key, draft, err := stateDraftOnConn(ctx, c, sit, tkOpts, tr)
		if err != nil {
			return state, err
		}
		if draft != nil {
			state.Set(key, *draft)
		}
	}
	if len(sit.People) == 0 || spaceUncertain {
		return state, nil
	}
	last, err := stateLastExchangeOnConn(ctx, c, sit, tkOpts, tr)
	if err != nil {
		return state, err
	}
	if last != nil {
		state.Set("dernier_echange", *last)
	}
	meetings, err := stateMeetingsOnConn(ctx, c, sit, tkOpts, tr)
	if err != nil {
		return state, err
	}
	for _, field := range meetings {
		state.Set(field.Key, field.Value)
	}
	return state, nil
}

func (d *DB) preflightToKnowForgottenOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, msg *PreflightMessageRow,
	topicID *int64, caseIDs []int64, tr *core.Translator) ([]string, error) {
	opts := core.ForgottenOptions{}
	if msg != nil {
		mid := msg.ID
		opts.MessageID = &mid
		rows, err := rowMap(ctx, c, "SELECT id FROM piece WHERE message_id=? AND lue_le IS NULL ORDER BY id", mid)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			opts.Attachments = append(opts.Attachments, mustInt(row, "id"))
		}
		if opts.ToList, err = piecesToListNote(ctx, c, mid, mustInt(msg.Raw, "a_pieces") != 0, tr); err != nil {
			return nil, err
		}
	}
	fromOthers := msg == nil || msg.Sender == nil || *msg.Sender == "autrui"
	opts.TopicAbsent = fromOthers && topicID == nil
	if opts.TopicAbsent {
		var err error
		if opts.KnownTopics, err = d.toKnowTopicSlugs(ctx, c, sit); err != nil {
			return nil, err
		}
	}
	if fromOthers && msg != nil {
		var err error
		if opts.TicketAbsent, err = preflightTicketAbsentOnConn(ctx, c, msg.ID, topicID, caseIDs); err != nil {
			return nil, err
		}
	}
	return core.ForgottenNotes(tr, opts), nil
}

func preflightTicketAbsentOnConn(ctx context.Context, c *sql.Conn, msgID int64, topicID *int64, caseIDs []int64) (bool, error) {
	if topicID == nil {
		return false, nil
	}
	topic, err := oneRow(ctx, c, "SELECT projet_tracker FROM sujet WHERE id=?", *topicID)
	if err != nil {
		return false, err
	}
	hasProject := topic != nil && rowString(topic, "projet_tracker") != ""
	if !hasProject {
		return false, nil
	}
	inClause := "NULL"
	params := []any{msgID}
	if len(caseIDs) > 0 {
		inClause = placeHolders(len(caseIDs))
		params = append(params, intArgs(caseIDs)...)
	}
	jRows, err := rowMap(ctx, c, "SELECT ticket FROM journal WHERE message_id=? OR dossier_id IN ("+inClause+")", params...)
	if err != nil {
		return false, err
	}
	tickets := make([]string, 0, len(jRows))
	for _, r := range jRows {
		if t := rowString(r, "ticket"); t != "" {
			tickets = append(tickets, t)
		}
	}
	linkQuery := "SELECT valeur FROM lien WHERE objet_table=? AND objet_id=? AND systeme IN ('tracker','forge')"
	if lRows, err := rowMap(ctx, c, linkQuery, "message", msgID); err != nil {
		return false, err
	} else {
		for _, r := range lRows {
			if v := rowString(r, "valeur"); v != "" {
				tickets = append(tickets, v)
			}
		}
	}
	for _, cid := range caseIDs {
		lRows, err := rowMap(ctx, c, linkQuery, "dossier", cid)
		if err != nil {
			return false, err
		}
		for _, r := range lRows {
			if v := rowString(r, "valeur"); v != "" {
				tickets = append(tickets, v)
			}
		}
	}
	return core.IsTicketAbsent(hasProject, tickets), nil
}
