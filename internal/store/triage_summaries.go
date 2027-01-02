// Strictly read-only. A mode that cannot be computed is simply absent: it is a reading comfort, never
// a failure of the command.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type TriageSummaryMode struct {
	Send           string
	Mark           string
	MandateID      *int64
	ModeRuleID     *int64
	Approval       *string
	QualifiedTopic *TriageQualifiedTopic
}

type TriageQualifiedTopic struct {
	InheritedTopic *int64
	Qualified      []core.QualifiedAutoTopic
	Reading        string
}

type TriageSummary struct {
	ID             int64
	Channel        *string
	ChannelType    *string
	Author         *string
	FromOwner      bool
	Sender         *string
	Label          *string
	ReceivedLocal  *string
	Subject        *string
	Preview        string
	Status         string
	Urgency        *string
	HasAttachments bool
	TopicID        *int64
	CaseID         *int64
	RetryLocal     *string
	Mode           *TriageSummaryMode
	FollowRule     *FollowLine
	SourceRead     *bool
}

type TriageSummaryOptions struct {
	NowISO      string
	DefaultMark string
	Location    *time.Location
	Translator  *core.Translator
}

type summaryContext struct {
	channels        map[int64]summaryChannel
	groupsByPerson  map[int64][]int64
	ownerByPerson   map[int64]bool
	mandateApproval map[int64]*int64
	followByID      map[int64]FollowLine
	rules           []core.SendRule
	defMark         string
	tr              *core.Translator
}

type summaryChannel struct {
	title *string
	ctype *string
	id    int64
}

func (d *DB) TriageSummaries(ctx context.Context, rows []TriageRow, opts TriageSummaryOptions) ([]TriageSummary, error) {
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []TriageSummary{}, nil
	}
	out := make([]TriageSummary, 0, len(rows))
	err = d.readConn(ctx, func(c *sql.Conn) error {
		sc, err := d.loadSummaryContext(ctx, c, rows, d.governanceNow(opts.NowISO), defMark, opts.Translator)
		if err != nil {
			return err
		}
		ids := make([]int64, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		readFlags, err := triageSourceRead(ctx, c, ids)
		if err != nil {
			return err
		}
		for _, row := range rows {
			summary, err := summaryOf(ctx, c, sc, row, opts.Location)
			if err != nil {
				return err
			}
			if flag, ok := readFlags[row.ID]; ok {
				summary.SourceRead = &flag
			}
			out = append(out, summary)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("summarize the triage messages: %w", err)
	}
	return out, nil
}

func (d *DB) loadSummaryContext(ctx context.Context, c *sql.Conn, rows []TriageRow, nowISO, defMark string,
	tr *core.Translator) (summaryContext, error) {
	sc := summaryContext{
		channels: map[int64]summaryChannel{}, groupsByPerson: map[int64][]int64{},
		ownerByPerson: map[int64]bool{}, mandateApproval: map[int64]*int64{},
		followByID: map[int64]FollowLine{}, defMark: defMark, tr: tr,
	}
	channelIDs, authorIDs := summaryRowIDs(rows)
	chanRows, err := channelRowsForIDs(ctx, c, channelIDs)
	if err != nil {
		return sc, err
	}
	for id, ch := range chanRows {
		ctype := ch.Type
		sc.channels[id] = summaryChannel{title: ch.Title, ctype: &ctype, id: id}
	}
	if err := loadSummaryAuthorMaps(ctx, c, authorIDs, sc.groupsByPerson, sc.ownerByPerson); err != nil {
		return sc, err
	}
	mandateRows, err := rowMap(ctx, c, "SELECT id, parole_id FROM mandat")
	if err != nil {
		return sc, err
	}
	for _, row := range mandateRows {
		sc.mandateApproval[mustInt(row, "id")] = intPtr(row, "parole_id")
	}
	followRows, err := rowMap(ctx, c, followRulesQuery+" ORDER BY f.id")
	if err != nil {
		return sc, err
	}
	for _, row := range followRows {
		line := followLineOf(row)
		sc.followByID[line.ID] = line
	}
	rules, err := d.modeRulesOnConn(ctx, c, nowISO)
	if err != nil {
		return sc, err
	}
	sc.rules = rules
	return sc, nil
}

func summaryRowIDs(rows []TriageRow) ([]int64, []int64) {
	channels := make([]int64, 0, len(rows))
	authors := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.ChannelID != nil {
			channels = append(channels, *row.ChannelID)
		}
		if row.AuthorPersonID != nil {
			authors = append(authors, *row.AuthorPersonID)
		}
	}
	return channels, authors
}

func loadSummaryAuthorMaps(ctx context.Context, c *sql.Conn, authorIDs []int64,
	groupsByPerson map[int64][]int64, ownerByPerson map[int64]bool) error {
	unique := uniqueUncheckedIDs(authorIDs, nil)
	if len(unique) == 0 {
		return nil
	}
	for _, chunk := range core.ChunkSlice(unique, 500) {
		if err := collectSummaryGroupsChunk(ctx, c, chunk, groupsByPerson); err != nil {
			return err
		}
		if err := collectSummaryOwnersChunk(ctx, c, chunk, ownerByPerson); err != nil {
			return err
		}
	}
	return nil
}

func collectSummaryGroupsChunk(ctx context.Context, c *sql.Conn, chunk []int64,
	groupsByPerson map[int64][]int64) (err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT personne_id, groupe_id FROM groupe_membre WHERE valide_au IS NULL AND personne_id IN ("+
			placeHolders(len(chunk))+")",
		intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var pid, gid sql.NullInt64
		if scanErr := rows.Scan(&pid, &gid); scanErr != nil {
			return scanErr
		}
		if pid.Valid && gid.Valid {
			groupsByPerson[pid.Int64] = append(groupsByPerson[pid.Int64], gid.Int64)
		}
	}
	return rows.Err()
}

func collectSummaryOwnersChunk(ctx context.Context, c *sql.Conn, chunk []int64,
	ownerByPerson map[int64]bool) (err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT id, est_titulaire FROM personne WHERE id IN ("+placeHolders(len(chunk))+")",
		intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var id int64
		var isOwner int64
		if scanErr := rows.Scan(&id, &isOwner); scanErr != nil {
			return scanErr
		}
		ownerByPerson[id] = isOwner != 0
	}
	return rows.Err()
}

func triageSourceRead(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	unique := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return out, nil
	}
	args := make([]any, len(unique))
	for i, id := range unique {
		args[i] = id
	}
	rows, err := rowMap(ctx, c,
		"SELECT objet_id, valeur FROM lien WHERE objet_table='message' AND type='lu_source' "+
			"AND objet_id IN ("+placeHolders(len(unique))+") ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[mustInt(row, "objet_id")] = rowString(row, "valeur") == "1"
	}
	return out, nil
}

func summaryOf(ctx context.Context, c *sql.Conn, sc summaryContext, row TriageRow, loc *time.Location) (TriageSummary, error) {
	author := row.AuthorName
	if author == nil {
		author = row.AuthorMail
	}
	var label *string
	if row.Sender != nil && containsString(core.AgentSenders, *row.Sender) {
		tag := "[agent]"
		label = &tag
	}
	channel := sc.channels[0]
	if row.ChannelID != nil {
		channel = sc.channels[*row.ChannelID]
	}
	urgency := row.Urgency
	var urgencyPtr *string
	if urgency != "" {
		urgencyPtr = &urgency
	}
	summary := TriageSummary{
		ID: row.ID, Channel: channel.title, ChannelType: channel.ctype, Author: author,
		FromOwner: row.FromOwner, Sender: row.Sender, Label: label,
		ReceivedLocal: localPtr(textValue(row.ReceivedAt), loc), Subject: row.Subject,
		Preview: core.PreviewText(textValue(row.Body), 300), Status: row.Status,
		Urgency: urgencyPtr, HasAttachments: row.HasAttachments,
		TopicID: row.TopicID, CaseID: row.CaseID,
		RetryLocal: localPtr(textValue(row.FollowUpDue), loc),
	}
	if row.FollowRuleID != nil {
		if line, ok := sc.followByID[*row.FollowRuleID]; ok {
			summary.FollowRule = &line
		}
	}
	mode, err := summaryMode(ctx, c, sc, row, channel)
	if err != nil {
		return TriageSummary{}, err
	}
	summary.Mode = mode
	return summary, nil
}

// Nil when the channel is unknown.
func summaryMode(ctx context.Context, c *sql.Conn, sc summaryContext, row TriageRow, channel summaryChannel) (*TriageSummaryMode, error) {
	channelID := int64(0)
	if row.ChannelID != nil {
		channelID = *row.ChannelID
	}
	channelType := textValue(channel.ctype)
	if channelType == "" {
		channelType = textValue(row.ChannelType)
	}
	sendCtx := summaryModeSendContext(sc, row, channelType)
	mode := core.ResolveSendMode(sc.rules, sendCtx, sc.defMark)
	// `en_reponse`: an automatic mode only answers somebody still waiting.
	if mode.Send == core.SendAuto && channelType != "" {
		answeredAfter, err := answeredAfterRecu(ctx, c, channelID, textValue(row.ReceivedAt))
		if err != nil {
			return nil, err
		}
		fromOwner := row.FromOwner
		if row.AuthorPersonID != nil && sc.ownerByPerson[*row.AuthorPersonID] {
			fromOwner = true
		}
		msgForAuto := core.MessageForAuto{
			ID: row.ID, Status: row.Status, Sender: row.Sender, FromOwner: fromOwner,
		}
		if obstacle := core.AutoObstacle(mode, channelType, &msgForAuto, answeredAfter, nil); obstacle != "" {
			mode = core.OnOwnerAgreement(mode, obstacle, &row.ID)
		}
	}
	summary := &TriageSummaryMode{
		Send: mode.Send, Mark: mode.Mark, MandateID: mode.MandateID, ModeRuleID: mode.ShownRuleID(),
	}
	if mode.MandateID != nil {
		if approvalID := sc.mandateApproval[*mode.MandateID]; approvalID != nil && *approvalID != 0 {
			label, err := approvalLabel(ctx, c, *approvalID)
			if err != nil {
				return nil, err
			}
			summary.Approval = label
		}
	}
	if qualified := core.AutoTopicsIfQualified(sc.rules, sendCtx, row.TopicID, sc.defMark); len(qualified) > 0 {
		hint := &TriageQualifiedTopic{Qualified: qualified}
		if row.TopicSource == nil || *row.TopicSource != "explicite" { //nolint:misspell // stored topic source, shared with Python
			hint.InheritedTopic = row.TopicID
		}
		tr := ruleTranslator(sc.tr)
		hint.Reading = tr.M("msg.services_etat.until_topic_qualified",
			core.StringParam("envoi", mode.Send), core.StringParam("sujet", fmt.Sprintf("#%d", qualified[0].TopicID)),
			core.StringParam("envoi_si", qualified[0].Send), core.StringParam("marque", qualified[0].Mark),
			core.StringParam("mandat", intStringOf(qualified[0].MandateID)))
		summary.QualifiedTopic = hint
	}
	return summary, nil
}

func summaryModeSendContext(sc summaryContext, row TriageRow, channelType string) core.SendContext {
	var topicID *int64
	if row.TopicSource != nil && *row.TopicSource == "explicite" { //nolint:misspell // stored topic source, shared with Python
		topicID = row.TopicID
	}
	interlocutors := []core.SendInterlocutor{}
	if row.AuthorPersonID != nil {
		interlocutors = append(interlocutors, core.SendInterlocutor{
			PersonID: row.AuthorPersonID, Groups: sc.groupsByPerson[*row.AuthorPersonID],
		})
	} else {
		interlocutors = append(interlocutors, core.SendInterlocutor{Groups: []int64{}})
	}
	return core.SendContext{
		ChannelID: row.ChannelID, ChannelType: strPtr(channelType),
		TopicID: topicID, Interlocutors: interlocutors,
	}
}

func answeredAfterRecu(ctx context.Context, c *sql.Conn, channelID int64, recu string) (bool, error) {
	var n int64
	err := c.QueryRowContext(ctx,
		guardAnsweredAfterSQL,
		channelID, recu, channelID, recu).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the answers after a message: %w", err)
	}
	return true, nil
}

func strPtr(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// A nil id renders as "None", as the reference interpolates it.
func intStringOf(id *int64) string {
	if id == nil {
		return "None"
	}
	return fmt.Sprintf("%d", *id)
}
