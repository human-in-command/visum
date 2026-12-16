// The short form of a message for the triage views (ported from `resume_message`,
// `_messages_resumes` and `mode_message` of `assistant/services_etat.py`): channel, author,
// sender label, preview, status, urgency, attachments signal, topic and case, follow-up due
// date, the send mode of the matrix answered for this message (with the owner-agreement
// obstacle and the topics that would qualify it), its follow-up rule, and the stored
// source-read flag. Strictly read-only; a mode that cannot be computed is simply absent, as
// the reference makes it a comfort of reading, never a failure of the command.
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

// TriageSummaryMode is the `mode` resume of one message (`resume_mode` plus the qualified
// topics hint when one applies).
type TriageSummaryMode struct {
	Send           string
	Mark           string
	MandateID      *int64
	ModeRuleID     *int64
	Approval       *string
	QualifiedTopic *TriageQualifiedTopic
}

// TriageQualifiedTopic is the `sujet_a_qualifier` hint of a summary mode.
type TriageQualifiedTopic struct {
	InheritedTopic *int64
	Qualified      []core.QualifiedAutoTopic
	Reading        string
}

// TriageSummary is one short message line (`resume_message` with its rule and source-read flag).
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

// TriageSummaryOptions is the reading of the summaries: the current instant for the matrix,
// the configured default mark, the location for local times, and the translator for the
// qualified-topic reading line.
type TriageSummaryOptions struct {
	NowISO      string
	DefaultMark string
	Location    *time.Location
	Translator  *core.Translator
}

// summaryContext carries the maps the bulk mode reading shares.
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

// TriageSummaries is `_messages_resumes` over the given triage rows, in the given order.
func (d *DB) TriageSummaries(ctx context.Context, rows []TriageRow, opts TriageSummaryOptions) ([]TriageSummary, error) {
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return nil, err
	}
	out := make([]TriageSummary, 0, len(rows))
	err = d.readConn(ctx, func(c *sql.Conn) error {
		sc, err := loadSummaryContext(ctx, c, d.governanceNow(opts.NowISO), defMark, opts.Translator)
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

// loadSummaryContext reads the channel rows, group memberships, owner flags, mandate
// approvals, follow rules and the send matrix once for the whole batch.
func loadSummaryContext(ctx context.Context, c *sql.Conn, nowISO, defMark string, tr *core.Translator) (summaryContext, error) {
	sc := summaryContext{
		channels: map[int64]summaryChannel{}, groupsByPerson: map[int64][]int64{},
		ownerByPerson: map[int64]bool{}, mandateApproval: map[int64]*int64{},
		followByID: map[int64]FollowLine{}, defMark: defMark, tr: tr,
	}
	channelRows, err := rowMap(ctx, c, "SELECT * FROM canal")
	if err != nil {
		return sc, err
	}
	for _, row := range channelRows {
		id := mustInt(row, "id")
		sc.channels[id] = summaryChannel{title: textPtr(row, "titre"), ctype: textPtr(row, "type"), id: id}
	}
	memberRows, err := rowMap(ctx, c, "SELECT personne_id, groupe_id FROM groupe_membre WHERE valide_au IS NULL")
	if err != nil {
		return sc, err
	}
	for _, row := range memberRows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			if gid, ok := mapInt(row, "groupe_id"); ok {
				sc.groupsByPerson[pid] = append(sc.groupsByPerson[pid], gid)
			}
		}
	}
	personRows, err := rowMap(ctx, c, "SELECT id, est_titulaire FROM personne")
	if err != nil {
		return sc, err
	}
	for _, row := range personRows {
		sc.ownerByPerson[mustInt(row, "id")] = mustInt(row, "est_titulaire") != 0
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
	rules, err := sendRulesOnConn(ctx, c, nowISO)
	if err != nil {
		return sc, err
	}
	sc.rules = rules
	return sc, nil
}

// sendRulesOnConn reads the matrix rows on the connection already held.
func sendRulesOnConn(ctx context.Context, c *sql.Conn, nowISO string) ([]core.SendRule, error) {
	rows, err := rowMap(ctx, c,
		"SELECT v.*, COALESCE(m.engagement, 0) AS mandat_engagement FROM v_matrice v "+
			"LEFT JOIN mandat m ON m.id=v.mandat_id WHERE v.mandat_id IS NULL OR (m.expire_le IS NULL OR m.expire_le>?) ORDER BY v.id",
		nowISO)
	if err != nil {
		return nil, err
	}
	rules := make([]core.SendRule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, sendRuleFromRow(row))
	}
	return rules, nil
}

// triageSourceRead is `_lus_source_messages`: the stored source-read flag by message id.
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

// summaryOf is one `resume_message` with its mode, follow rule and time renderings.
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

// summaryMode is `mode_message`: the matrix mode answered for this message, with the
// owner-agreement obstacle applied and the qualified-topics hint. Nil when the channel is
// unknown, as the reference answers None outside its try.
func summaryMode(ctx context.Context, c *sql.Conn, sc summaryContext, row TriageRow, channel summaryChannel) (*TriageSummaryMode, error) {
	channelID := int64(0)
	if row.ChannelID != nil {
		channelID = *row.ChannelID
	}
	channelType := textValue(channel.ctype)
	if channelType == "" {
		channelType = textValue(row.ChannelType)
	}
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
	sendCtx := core.SendContext{
		ChannelID: row.ChannelID, ChannelType: strPtr(channelType),
		TopicID: topicID, Interlocutors: interlocutors,
	}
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
		Send: mode.Send, Mark: mode.Mark, MandateID: mode.MandateID, ModeRuleID: mode.RuleID,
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

// answeredAfterRecu reports whether our side wrote in the channel after the received instant.
func answeredAfterRecu(ctx context.Context, c *sql.Conn, channelID int64, recu string) (bool, error) {
	var n int64
	err := c.QueryRowContext(ctx,
		"SELECT 1 FROM message WHERE canal_id=? AND recu_le>? "+
			"AND (de_titulaire=1 OR emetteur IN ('titulaire','assistant','assistant_presume')) "+
			"UNION ALL SELECT 1 FROM envoi WHERE canal_id=? AND type='message' AND simule=0 AND le>? LIMIT 1",
		channelID, recu, channelID, recu).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the answers after a message: %w", err)
	}
	return true, nil
}

// strPtr is a string pointer for a non-empty text.
func strPtr(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// intStringOf renders a nullable id as the reference interpolates it.
func intStringOf(id *int64) string {
	if id == nil {
		return "None"
	}
	return fmt.Sprintf("%d", *id)
}
