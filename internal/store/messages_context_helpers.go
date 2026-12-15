// Shared blocks of the context reads (ported from the helpers of `assistant/services_etat.py` and
// `assistant/services_memoire.py`): message summaries enriched with their mode, the applicable
// mandates, the rules of a situation, the reply history and the recent log. Every block is a SELECT
// on a read connection; the matrix and the rule loader answer on their own reads.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// summarizeMessages enriches message rows (carrying canal_titre and canal_type) with their source-read
// flag, follow rule and send mode. The mode matrix is read once, on its own connection.
func (d *DB) summarizeMessages(ctx context.Context, rows []map[string]any, opts ContextOptions) ([]MessageSummaryLine, error) {
	out := make([]MessageSummaryLine, 0, len(rows))
	for _, row := range rows {
		out = append(out, messageSummaryFromRow(row, textPtr(row, "canal_titre"), textPtr(row, "canal_type"), opts.Location))
	}
	if len(rows) == 0 {
		return out, nil
	}
	now := d.governanceNow(opts.Now)
	rules, rulesErr := d.sendRules(ctx, now)
	defMark, _ := checkedDefaultMark(opts.DefaultMark)
	groupsByPerson := map[int64][]int64{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for i, row := range rows {
			if read, err := messageSourceRead(ctx, c, out[i].ID); err != nil {
				return err
			} else if read != nil {
				out[i].SourceRead = read
			}
			if ruleID, ok := mapInt(row, "regle_suivi_id"); ok && ruleID != 0 {
				ruleRow, err := oneRow(ctx, c, followRulesQuery+" WHERE f.id=?", ruleID)
				if err != nil {
					return err
				}
				if ruleRow != nil {
					line := followLineOf(ruleRow)
					out[i].FollowRule = &line
				}
			}
			authorID, hasAuthor := mapInt(row, "auteur_personne_id")
			if hasAuthor && authorID != 0 {
				if _, done := groupsByPerson[authorID]; !done {
					groupsByPerson[authorID] = []int64{}
					groupRows, err := rowMap(ctx, c,
						"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", authorID)
					if err != nil {
						return err
					}
					for _, group := range groupRows {
						if gid, ok := mapInt(group, "groupe_id"); ok {
							groupsByPerson[authorID] = append(groupsByPerson[authorID], gid)
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A matrix that cannot be read leaves the modes empty: a comfort of reading, never a failure.
	if rulesErr == nil {
		for i, row := range rows {
			var channelID *int64
			if id, ok := mapInt(row, "canal_id"); ok {
				channelID = &id
			}
			channelType := textPtr(row, "canal_type")
			var topicID *int64
			if rowString(row, "sujet_source") == "explicite" { //nolint:misspell // stored topic source, shared with Python
				topicID = intPtr(row, "sujet_id")
			}
			interlocutors := []core.SendInterlocutor{}
			if authorID, ok := mapInt(row, "auteur_personne_id"); ok && authorID != 0 {
				pid := authorID
				interlocutors = append(interlocutors, core.SendInterlocutor{PersonID: &pid, Groups: groupsByPerson[authorID]})
			}
			mode := core.ResolveSendMode(rules, core.SendContext{
				ChannelID: channelID, ChannelType: channelType, TopicID: topicID, Interlocutors: interlocutors,
			}, defMark)
			if mode.Send == core.SendAuto && channelType != nil && *channelType != core.ChannelNotes && *channelType != core.ChannelAgenda {
				if mode.WithoutTopic {
					mode = core.OnOwnerAgreement(mode, core.AutoObstacleNoTopic, nil)
				} else {
					mode.Explanation = append(mode.Explanation, core.AutoConditionsNote)
				}
			}
			out[i].Mode = &mode
		}
	}
	return out, nil
}

// applicableMandates lists the matrix rules aiming at a query, with the approval label of each mandate.
func (d *DB) applicableMandates(ctx context.Context, opts ContextOptions, query core.ApplicableMandateQuery) ([]ApplicableMandateLine, error) {
	rules, err := d.sendRules(ctx, d.governanceNow(opts.Now))
	if err != nil {
		return nil, err
	}
	if len(query.GroupIDs) == 0 && len(query.PersonIDs) > 0 {
		err := d.readConn(ctx, func(c *sql.Conn) error {
			groups, gerr := groupsOfPeople(ctx, c, query.PersonIDs)
			if gerr != nil {
				return gerr
			}
			query.GroupIDs = groups
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	chosen := core.ApplicableMandateRules(rules, query)
	labels := map[int64]*string{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, rule := range chosen {
			if rule.MandateID == nil {
				continue
			}
			if _, done := labels[*rule.MandateID]; done {
				continue
			}
			labels[*rule.MandateID] = nil
			row, err := oneRow(ctx, c, "SELECT parole_id FROM mandat WHERE id=?", *rule.MandateID)
			if err != nil {
				return err
			}
			if row == nil {
				continue
			}
			approvalID, _ := mapInt(row, "parole_id")
			if approvalID != 0 {
				label, err := approvalLabel(ctx, c, approvalID)
				if err != nil {
					return err
				}
				labels[*rule.MandateID] = label
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := []ApplicableMandateLine{}
	for _, rule := range chosen {
		line := ApplicableMandateLine{
			RuleID: rule.ID, Send: rule.Send, Mark: rule.Mark, MandateID: rule.MandateID,
			MandateTitle: rule.MandateTitle, SystemDefault: rule.SystemDefault,
		}
		if rule.MandateID != nil {
			line.Approval = labels[*rule.MandateID]
		}
		out = append(out, line)
	}
	return out, nil
}

// groupsOfPeople is the current groups of a set of people (the rule context groups).
func groupsOfPeople(ctx context.Context, c *sql.Conn, personIDs []int64) ([]int64, error) {
	if len(personIDs) == 0 {
		return []int64{}, nil
	}
	rows, err := rowMap(ctx, c,
		"SELECT DISTINCT groupe_id FROM groupe_membre WHERE valide_au IS NULL AND personne_id IN ("+placeHolders(len(personIDs))+")",
		int64Args(personIDs)...)
	if err != nil {
		return nil, err
	}
	out := []int64{}
	for _, row := range rows {
		if gid, ok := mapInt(row, "groupe_id"); ok {
			out = append(out, gid)
		}
	}
	return out, nil
}

// contextRules is the rules of a situation (`du_contexte`): active rules touching it, general included.
func (d *DB) contextRules(ctx context.Context, set core.RuleTargetSet, opts ContextOptions) ([]RuleLine, error) {
	var loaded []loadedRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		loaded, err = loadRulesOnConn(ctx, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	shownIDs := map[int64]bool{}
	for _, rule := range core.RulesForContext(storedRulesOf(loaded), set, d.governanceNow(opts.Now)) {
		shownIDs[rule.ID] = true
	}
	shown := []loadedRule{}
	for _, entry := range loaded {
		if shownIDs[entry.rule.ID] {
			shown = append(shown, entry)
		}
	}
	return ruleLinesOf(shown, loaded, opts.Location, opts.Translator), nil
}

// sendHistoryOnConn is `_historique_envois`: proposals with their latest owner response, and sends.
func sendHistoryOnConn(ctx context.Context, c *sql.Conn, channelIDs, messageIDs []int64, limit int, loc *time.Location) (SendHistory, error) {
	history := SendHistory{Proposals: []ProposalHistoryLine{}, Sends: []SendHistoryLine{}}
	if len(channelIDs) == 0 && len(messageIDs) == 0 {
		return history, nil
	}
	if limit <= 0 {
		limit = 10
	}
	channelMarks := "NULL"
	if len(channelIDs) > 0 {
		channelMarks = placeHolders(len(channelIDs))
	}
	messageMarks := "NULL"
	if len(messageIDs) > 0 {
		messageMarks = placeHolders(len(messageIDs))
	}
	args := append(append(int64Args(channelIDs), int64Args(messageIDs)...), limit)
	propRows, err := rowMap(ctx, c,
		"SELECT pr.id, pr.cree_le, pr.message_id, pr.texte, pr.jugement_auto, pr.action, pr.etat, r.reponse, r.verdict "+
			"FROM proposition pr LEFT JOIN reponse_titulaire r ON r.id=(SELECT MAX(id) FROM reponse_titulaire WHERE proposition_id=pr.id) "+
			"WHERE pr.canal_id IN ("+channelMarks+") OR pr.message_id IN ("+messageMarks+") ORDER BY pr.id DESC LIMIT ?",
		args...)
	if err != nil {
		return history, err
	}
	for _, row := range propRows {
		history.Proposals = append(history.Proposals, ProposalHistoryLine{
			ID: mustInt(row, "id"), At: localPtr(rowString(row, "cree_le"), loc), MessageID: intPtr(row, "message_id"),
			TextPreview: core.PreviewText(rowString(row, "texte"), 200), AutoJudgment: textPtr(row, "jugement_auto"),
			Action: rowString(row, "action"), State: rowString(row, "etat"), OwnerResponse: textPtr(row, "reponse"),
			Verdict: textPtr(row, "verdict"),
		})
	}
	sendRows, err := rowMap(ctx, c,
		"SELECT * FROM envoi WHERE canal_id IN ("+channelMarks+") OR message_id IN ("+messageMarks+") ORDER BY id DESC LIMIT ?",
		args...)
	if err != nil {
		return history, err
	}
	for _, row := range sendRows {
		history.Sends = append(history.Sends, SendHistoryLine{
			ID: mustInt(row, "id"), At: localPtr(rowString(row, "le"), loc), Mode: textPtr(row, "mode"),
			Mark: textPtr(row, "marque"), Simulated: mustInt(row, "simule") != 0,
			MessageID: intPtr(row, "message_id"), Type: textPtr(row, "type"),
		})
	}
	return history, nil
}

// recentLogOnConn is the recent log of a person or a case (`journal_lister` without the cutoff notice).
func recentLogOnConn(ctx context.Context, c *sql.Conn, personID, caseID *int64, limit int, loc *time.Location) ([]ContextLogLine, error) {
	conditions := []string{}
	params := []any{}
	if personID != nil {
		conditions = append(conditions, "(j.personne_id=? OR j.id IN (SELECT journal_id FROM journal_personne WHERE personne_id=?))")
		params = append(params, *personID, *personID)
	}
	if caseID != nil {
		conditions = append(conditions, "j.dossier_id=?")
		params = append(params, *caseID)
	}
	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}
	if limit <= 0 {
		limit = 10
	}
	rows, err := rowMap(ctx, c,
		"SELECT j.* FROM journal j "+where+" ORDER BY j.le DESC, j.id DESC LIMIT ?",
		append(params, limit)...)
	if err != nil {
		return nil, err
	}
	out := []ContextLogLine{}
	for _, row := range rows {
		out = append(out, ContextLogLine{
			ID: mustInt(row, "id"), At: localPtr(rowString(row, "le"), loc), Type: rowString(row, "type"), Title: rowString(row, "titre"),
			Text: rowString(row, "texte"), Ticket: textPtr(row, "ticket"),
			PersonID: intPtr(row, "personne_id"), CaseID: intPtr(row, "dossier_id"),
		})
	}
	return out, nil
}
