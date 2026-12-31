// Every block is a SELECT on a read connection.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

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
			if err := fillSummaryReads(ctx, c, row, &out[i]); err != nil {
				return err
			}
			if err := loadAuthorGroups(ctx, c, row, groupsByPerson); err != nil {
				return err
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
			mode := summarySendMode(row, rules, groupsByPerson, defMark)
			out[i].Mode = &mode
		}
	}
	return out, nil
}

func fillSummaryReads(ctx context.Context, c *sql.Conn, row map[string]any, line *MessageSummaryLine) error {
	if read, err := messageSourceRead(ctx, c, line.ID); err != nil {
		return err
	} else if read != nil {
		line.SourceRead = read
	}
	if ruleID, ok := mapInt(row, "regle_suivi_id"); ok && ruleID != 0 {
		ruleRow, err := oneRow(ctx, c, followRulesQuery+" WHERE f.id=?", ruleID)
		if err != nil {
			return err
		}
		if ruleRow != nil {
			followRule := followLineOf(ruleRow)
			line.FollowRule = &followRule
		}
	}
	return nil
}

func loadAuthorGroups(ctx context.Context, c *sql.Conn, row map[string]any, groupsByPerson map[int64][]int64) error {
	authorID, hasAuthor := mapInt(row, "auteur_personne_id")
	if !hasAuthor || authorID == 0 {
		return nil
	}
	if _, done := groupsByPerson[authorID]; done {
		return nil
	}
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
	return nil
}

func summarySendMode(row map[string]any, rules []core.SendRule, groupsByPerson map[int64][]int64, defMark string) core.SendMode {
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
	return mode
}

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
			label, err := mandateApprovalLabel(ctx, c, *rule.MandateID)
			if err != nil {
				return err
			}
			labels[*rule.MandateID] = label
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := []ApplicableMandateLine{}
	for _, rule := range chosen {
		if rule.Hidden {
			continue
		}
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

func mandateApprovalLabel(ctx context.Context, c *sql.Conn, mandateID int64) (*string, error) {
	row, err := oneRow(ctx, c, "SELECT parole_id FROM mandat WHERE id=?", mandateID)
	if err != nil || row == nil {
		return nil, err
	}
	approvalID, _ := mapInt(row, "parole_id")
	if approvalID == 0 {
		return nil, nil
	}
	return approvalLabel(ctx, c, approvalID)
}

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
		"SELECT pr.id, pr.cree_le, pr.message_id, pr.texte, pr.jugement_auto, pr.action, pr.etat, r.reponse, r.verdict, r.texte_final "+
			"FROM proposition pr LEFT JOIN reponse_titulaire r ON r.id=(SELECT MAX(id) FROM reponse_titulaire WHERE proposition_id=pr.id) "+
			"WHERE (pr.canal_id IN ("+channelMarks+") OR pr.message_id IN ("+messageMarks+")) AND "+unsealedProposalCondition("pr")+
			" ORDER BY pr.id DESC LIMIT ?",
		args...)
	if err != nil {
		return history, err
	}
	for _, row := range propRows {
		history.Proposals = append(history.Proposals, ProposalHistoryLine{
			ID: mustInt(row, "id"), At: localPtr(rowString(row, "cree_le"), loc), MessageID: intPtr(row, "message_id"),
			TextPreview: core.PreviewText(shownTextOf(row), 200), AutoJudgment: textPtr(row, "jugement_auto"),
			Action: rowString(row, "action"), State: rowString(row, "etat"), OwnerResponse: textPtr(row, "reponse"),
			Verdict: textPtr(row, "verdict"),
		})
	}
	sendRows, err := rowMap(ctx, c,
		"SELECT * FROM envoi WHERE (canal_id IN ("+channelMarks+") OR message_id IN ("+messageMarks+")) AND "+
			unsealedSendCondition("envoi")+" ORDER BY id DESC LIMIT ?",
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

func recentLogOnConn(ctx context.Context, c *sql.Conn, personID, caseID *int64, limit int, loc *time.Location) ([]ContextLogLine, error) {
	conds, params := journalReadConds(personID, caseID, "")
	where := "WHERE " + strings.Join(conds, " AND ")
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

func loadContextMessage(ctx context.Context, c *sql.Conn, id int64, opts ContextOptions, result *ContextMessageResult) (row, channelRow map[string]any, err error) {
	row, err = oneRow(ctx, c, readableMessageByIDSQL(), id)
	if err != nil {
		return nil, nil, err
	}
	if row == nil {
		return nil, nil, fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
	}
	channelID, _ := mapInt(row, "canal_id")
	channelRow, err = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", channelID)
	if err != nil {
		return nil, nil, err
	}
	result.Message, err = contextMessageLine(ctx, c, id, row, channelRow, opts)
	if err != nil {
		return nil, nil, err
	}
	recentRows, err := rowMap(ctx, c,
		"SELECT * FROM message WHERE canal_id=? AND id<>? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 10", channelID, id)
	if err != nil {
		return nil, nil, err
	}
	result.RecentConversation = appendRecentConversation(result.RecentConversation, recentRows, opts.Location)
	return row, channelRow, nil
}

func contextMessageLine(ctx context.Context, c *sql.Conn, id int64, row, channelRow map[string]any, opts ContextOptions) (ContextMessageLine, error) {
	var channelTitle, channelType *string
	isMail := false
	if channelRow != nil {
		channelTitle = textPtr(channelRow, "titre")
		channelType = textPtr(channelRow, "type")
		isMail = channelType != nil && *channelType == "conversation_mail" //nolint:misspell // stored channel type, shared with Python
	}
	line := ContextMessageLine{MessageSummaryLine: messageSummaryFromRow(row, channelTitle, channelType, opts.Location)}
	body := rowString(row, "corps_texte")
	if isMail && body != "" {
		var err error
		channelID, _ := mapInt(row, "canal_id")
		line.BodyText, line.QuotedCut, err = quotedCutBodyOnConn(ctx, c, row, channelID, id)
		if err != nil {
			return line, err
		}
	} else {
		line.BodyText = body
	}
	if mustInt(row, "a_pieces") != 0 {
		var anyPiece int64
		err := c.QueryRowContext(ctx, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", id).Scan(&anyPiece)
		if errors.Is(err, sql.ErrNoRows) {
			line.AttachmentsNotListed = true
		} else if err != nil {
			return line, fmt.Errorf("read the attachments of message %d: %w", id, err)
		}
	}
	return line, nil
}

func (d *DB) summarizeContextMessage(ctx context.Context, row, channelRow map[string]any, opts ContextOptions, result *ContextMessageResult) error {
	enrichedRow := map[string]any{}
	for key, value := range row {
		enrichedRow[key] = value
	}
	if channelRow != nil {
		enrichedRow["canal_titre"] = channelRow["titre"]
		enrichedRow["canal_type"] = channelRow["type"]
	}
	summaries, err := d.summarizeMessages(ctx, []map[string]any{enrichedRow}, opts)
	if err != nil {
		return err
	}
	if len(summaries) == 1 {
		result.Message.MessageSummaryLine = summaries[0]
	}
	return nil
}

func (d *DB) contextPersonProfile(ctx context.Context, personID int64, opts ContextOptions) (PersonProfile, error) {
	shown, err := d.PersonShow(ctx, strconv.FormatInt(personID, 10), opts.Location)
	if err != nil {
		return PersonProfile{}, err
	}
	profile := shown.Profile
	profile.FactHistory = []FactLine{}
	profile.TrustHistory = []TrustLine{}
	return profile, nil
}

func (d *DB) fillContextAuthor(ctx context.Context, authorPersonID *int64, opts ContextOptions, result *ContextMessageResult) ([]int64, error) {
	if authorPersonID == nil || *authorPersonID == 0 {
		return nil, nil
	}
	profile, err := d.contextPersonProfile(ctx, *authorPersonID, opts)
	if err != nil {
		return nil, err
	}
	if len(profile.Notes) > 1 {
		profile.Notes = profile.Notes[:1]
	}
	result.Person = &profile
	return []int64{*authorPersonID}, nil
}

func (d *DB) contextTopic(ctx context.Context, topicID *int64) (*CaseTopicBrief, error) {
	if topicID == nil || *topicID == 0 {
		return nil, nil
	}
	var topicRow map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		topicRow, err = oneRow(ctx, c, "SELECT slug, libelle, perimetre FROM sujet WHERE id=?", *topicID)
		return err
	})
	if err != nil || topicRow == nil {
		return nil, err
	}
	return &CaseTopicBrief{Slug: rowString(topicRow, "slug"), Caption: rowString(topicRow, "libelle"), Scope: rowString(topicRow, "perimetre")}, nil
}

func (d *DB) contextMessageMandates(ctx context.Context, channelRow map[string]any, personIDs []int64, topicID *int64, opts ContextOptions) ([]ApplicableMandateLine, error) {
	var channelIDPtr *int64
	var channelTypeText *string
	if channelRow != nil {
		idValue := mustInt(channelRow, "id")
		channelIDPtr = &idValue
		channelTypeText = textPtr(channelRow, "type")
	}
	return d.applicableMandates(ctx, opts, core.ApplicableMandateQuery{
		ChannelID: channelIDPtr, ChannelType: channelTypeText, PersonIDs: personIDs, TopicID: topicID,
	})
}

func (d *DB) fillContextMessageHistory(ctx context.Context, id int64, channelRow map[string]any, authorPersonID *int64, opts ContextOptions, result *ContextMessageResult) error {
	return d.readConn(ctx, func(c *sql.Conn) error {
		channelID := int64(0)
		if channelRow != nil {
			channelID = mustInt(channelRow, "id")
		}
		history, err := sendHistoryOnConn(ctx, c, []int64{channelID}, []int64{id}, 3, opts.Location)
		if err != nil {
			return err
		}
		result.ReplyHistory = history
		if authorPersonID != nil && *authorPersonID != 0 {
			lines, err := recentLogOnConn(ctx, c, authorPersonID, nil, 3, opts.Location)
			if err != nil {
				return err
			}
			result.RecentLog = lines
			for i := range result.RecentLog {
				result.RecentLog[i].Text = core.PreviewText(result.RecentLog[i].Text, 200)
			}
		}
		return nil
	})
}

func (d *DB) contextPersonRows(ctx context.Context, personID int64, opts ContextOptions, result *ContextPersonResult) (messageRows, caseRows []map[string]any, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		messageRows, err = rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type FROM message m JOIN canal c ON c.id=m.canal_id "+
				"WHERE m.auteur_personne_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC LIMIT 10", personID)
		if err != nil {
			return err
		}
		caseRows, err = rowMap(ctx, c,
			"SELECT d.* FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id "+
				"WHERE dp.personne_id=? AND d.etat NOT IN ('clos','abandonne') AND "+unsealedCaseCondition("d"), personID)
		if err == nil {
			for _, row := range caseRows {
				result.OpenCases = append(result.OpenCases, caseSummaryLine(row, opts.Location))
			}
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return messageRows, caseRows, nil
}

func (d *DB) contextCaseRows(ctx context.Context, caseID int64) (messageRows []map[string]any, personIDs []int64, topicID *int64, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT sujet_id FROM dossier WHERE id=?", caseID)
		if err != nil {
			return err
		}
		if row != nil {
			topicID = intPtr(row, "sujet_id")
		}
		messageRows, err = rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type FROM message m JOIN canal c ON c.id=m.canal_id "+
				"WHERE m.dossier_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC LIMIT 10", caseID)
		if err != nil {
			return err
		}
		personRows, err := rowMap(ctx, c, "SELECT personne_id FROM dossier_personne WHERE dossier_id=?", caseID)
		if err != nil {
			return err
		}
		for _, person := range personRows {
			if pid, ok := mapInt(person, "personne_id"); ok {
				personIDs = append(personIDs, pid)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return messageRows, personIDs, topicID, nil
}

func (d *DB) contextActivity(ctx context.Context, messageRows []map[string]any, personID, caseID *int64, opts ContextOptions) (history SendHistory, lines []ContextLogLine, err error) {
	channelIDs := map[int64]bool{}
	messageIDs := []int64{}
	for _, row := range messageRows {
		channelIDs[mustInt(row, "canal_id")] = true
		messageIDs = append(messageIDs, mustInt(row, "id"))
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		channelList := []int64{}
		for id := range channelIDs {
			channelList = append(channelList, id)
		}
		var err error
		history, err = sendHistoryOnConn(ctx, c, channelList, messageIDs, 10, opts.Location)
		if err != nil {
			return err
		}
		lines, err = recentLogOnConn(ctx, c, personID, caseID, 10, opts.Location)
		return err
	})
	if err != nil {
		return SendHistory{}, nil, err
	}
	return history, lines, nil
}

func (d *DB) contextRulesWithGroups(ctx context.Context, ruleSet core.RuleTargetSet, personIDs []int64, opts ContextOptions) ([]RuleLine, error) {
	err := d.readConn(ctx, func(c *sql.Conn) error {
		groups, err := groupsOfPeople(ctx, c, personIDs)
		if err != nil {
			return err
		}
		ruleSet.Group = groups
		return nil
	})
	if err != nil {
		return nil, err
	}
	return d.contextRules(ctx, ruleSet, opts)
}
