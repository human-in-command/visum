// Digging into a message, a person or a case in one call (ported from `contexte_message`,
// `contexte_personne` and `contexte_dossier` of `assistant/services_etat.py`): the readable body and
// recent conversation, the person and case cards, the open cases, the rules of the situation, the
// applicable mandates, the reply history and the recent log. Strictly read-only: every block is a
// SELECT on a read connection, and the cards are the reads of their own units.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ContextOptions is the shared read of the three context commands.
type ContextOptions struct {
	Location    *time.Location
	Now         string
	DefaultMark string
	Translator  *core.Translator
}

// ContextMessageLine is the message of `context message`: its summary, its readable body and the
// attachments-not-listed signal.
type ContextMessageLine struct {
	MessageSummaryLine
	BodyText             string           `json:"body_text"`
	QuotedCut            *MessageQuoteCut `json:"quoted_cut,omitempty"`
	AttachmentsNotListed bool             `json:"attachments_not_listed,omitempty"`
}

// ProposalHistoryLine is one past proposal and the owner response it drew.
type ProposalHistoryLine struct {
	ID            int64   `json:"id"`
	At            *string `json:"at,omitempty"`
	MessageID     *int64  `json:"message_id,omitempty"`
	TextPreview   string  `json:"text_preview"`
	AutoJudgment  *string `json:"auto_judgment,omitempty"`
	Action        string  `json:"action"`
	State         string  `json:"state"`
	OwnerResponse *string `json:"owner_response,omitempty"`
	Verdict       *string `json:"verdict,omitempty"`
}

// SendHistoryLine is one past send.
type SendHistoryLine struct {
	ID        int64   `json:"id"`
	At        *string `json:"at,omitempty"`
	Mode      *string `json:"mode,omitempty"`
	Mark      *string `json:"mark,omitempty"`
	Simulated bool    `json:"simulated"`
	MessageID *int64  `json:"message_id,omitempty"`
	Type      *string `json:"type,omitempty"`
}

// SendHistory is the reply history of a context: proposals and sends, newest first.
type SendHistory struct {
	Proposals []ProposalHistoryLine `json:"proposals"`
	Sends     []SendHistoryLine     `json:"sends"`
}

// ContextLogLine is one recent log entry.
type ContextLogLine struct {
	ID       int64   `json:"id"`
	At       *string `json:"at,omitempty"`
	Type     string  `json:"type"`
	Title    string  `json:"title"`
	Text     string  `json:"text"`
	Ticket   *string `json:"ticket,omitempty"`
	PersonID *int64  `json:"person_id,omitempty"`
	CaseID   *int64  `json:"case_id,omitempty"`
}

// ApplicableMandateLine is one matrix rule aiming at a context, with its mandate approval label.
type ApplicableMandateLine struct {
	RuleID        int64   `json:"rule_id"`
	Send          string  `json:"send"`
	Mark          string  `json:"mark"`
	MandateID     *int64  `json:"mandate_id,omitempty"`
	MandateTitle  *string `json:"mandate_title,omitempty"`
	SystemDefault bool    `json:"system_default"`
	Approval      *string `json:"approval,omitempty"`
}

// ContextMessageResult is the answer of `context message`.
type ContextMessageResult struct {
	Message            ContextMessageLine      `json:"message"`
	RecentConversation []RecentMessageLine     `json:"recent_conversation"`
	Person             *PersonProfile          `json:"person,omitempty"`
	Case               *CaseProfile            `json:"case,omitempty"`
	Topic              *CaseTopicBrief         `json:"topic,omitempty"`
	ApplicableMandates []ApplicableMandateLine `json:"applicable_mandates,omitempty"`
	ReplyHistory       SendHistory             `json:"reply_history"`
	RecentLog          []ContextLogLine        `json:"recent_log"`
}

// ContextPersonResult is the answer of `context person`.
type ContextPersonResult struct {
	Person             PersonProfile           `json:"person"`
	RecentMessages     []MessageSummaryLine    `json:"recent_messages"`
	OpenCases          []CaseSummaryLine       `json:"open_cases"`
	Rules              []RuleLine              `json:"rules"`
	ApplicableMandates []ApplicableMandateLine `json:"applicable_mandates,omitempty"`
	ReplyHistory       SendHistory             `json:"reply_history"`
	RecentLog          []ContextLogLine        `json:"recent_log"`
	ResolutionNote     string                  `json:"-"`
}

// ContextCaseResult is the answer of `context case`.
type ContextCaseResult struct {
	Case               CaseProfile             `json:"case"`
	People             []PersonProfile         `json:"people"`
	RecentMessages     []MessageSummaryLine    `json:"recent_messages"`
	Rules              []RuleLine              `json:"rules"`
	ApplicableMandates []ApplicableMandateLine `json:"applicable_mandates,omitempty"`
	ReplyHistory       SendHistory             `json:"reply_history"`
	RecentLog          []ContextLogLine        `json:"recent_log"`
}

// ContextMessage is `context message` (contexte_message).
func (d *DB) ContextMessage(ctx context.Context, id int64, opts ContextOptions) (ContextMessageResult, error) {
	var channelRow, summaryRowValue map[string]any
	var authorPersonID, caseID, topicID *int64
	result := ContextMessageResult{RecentConversation: []RecentMessageLine{}, RecentLog: []ContextLogLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, readableMessageByIDSQL(), id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
		}
		summaryRowValue = row
		channelID, _ := mapInt(row, "canal_id")
		channelRow, err = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", channelID)
		if err != nil {
			return err
		}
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
			precedentRows, err := rowMap(ctx, c,
				"SELECT id, objet, corps_texte FROM message WHERE canal_id=? AND id<>? AND recu_le<? "+
					"ORDER BY recu_le DESC LIMIT 50", channelID, id, rowString(row, "recu_le"))
			if err != nil {
				return err
			}
			precedents := make([]core.QuotedPrecedent, 0, len(precedentRows))
			for _, precedent := range precedentRows {
				precedents = append(precedents, core.QuotedPrecedent{
					ID: mustInt(precedent, "id"), Subject: rowString(precedent, "objet"), Body: rowString(precedent, "corps_texte"),
				})
			}
			line.BodyText, line.QuotedCut = readableBody(body, rowString(row, "objet"), precedents)
		} else {
			line.BodyText = body
		}
		if mustInt(row, "a_pieces") != 0 {
			var anyPiece int64
			err := c.QueryRowContext(ctx, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", id).Scan(&anyPiece)
			if errors.Is(err, sql.ErrNoRows) {
				line.AttachmentsNotListed = true
			} else if err != nil {
				return fmt.Errorf("read the attachments of message %d: %w", id, err)
			}
		}
		result.Message = line
		authorPersonID = intPtr(row, "auteur_personne_id")
		caseID = intPtr(row, "dossier_id")
		topicID = intPtr(row, "sujet_id")
		recentRows, err := rowMap(ctx, c,
			"SELECT * FROM message WHERE canal_id=? AND id<>? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 10", channelID, id)
		if err != nil {
			return err
		}
		for i := len(recentRows) - 1; i >= 0; i-- {
			recent := recentRows[i]
			author := textPtr(recent, "auteur_nom")
			if author == nil {
				author = textPtr(recent, "auteur_mail")
			}
			result.RecentConversation = append(result.RecentConversation, RecentMessageLine{
				ID: mustInt(recent, "id"), Author: author, Sender: textPtr(recent, "emetteur"),
				ReceivedLocal: localPtr(rowString(recent, "recu_le"), opts.Location),
				Preview:       core.PreviewText(rowString(recent, "corps_texte"), 200), Status: rowString(recent, "statut"),
			})
		}
		return nil
	})
	if err != nil {
		return ContextMessageResult{}, err
	}
	enrichedRow := map[string]any{}
	for key, value := range summaryRowValue {
		enrichedRow[key] = value
	}
	if channelRow != nil {
		enrichedRow["canal_titre"] = channelRow["titre"]
		enrichedRow["canal_type"] = channelRow["type"]
	}
	summaries, serr := d.summarizeMessages(ctx, []map[string]any{enrichedRow}, opts)
	if serr != nil {
		return ContextMessageResult{}, serr
	}
	if len(summaries) == 1 {
		result.Message.MessageSummaryLine = summaries[0]
	}
	var personIDs []int64
	if authorPersonID != nil && *authorPersonID != 0 {
		personIDs = []int64{*authorPersonID}
		shown, err := d.PersonShow(ctx, strconv.FormatInt(*authorPersonID, 10), opts.Location)
		if err != nil {
			return ContextMessageResult{}, err
		}
		profile := shown.Profile
		profile.FactHistory = []FactLine{}
		profile.TrustHistory = []TrustLine{}
		if len(profile.Notes) > 1 {
			profile.Notes = profile.Notes[:1]
		}
		result.Person = &profile
	}
	if caseID != nil && *caseID != 0 {
		profile, err := d.CaseShow(ctx, *caseID, opts.Location)
		if err != nil {
			return ContextMessageResult{}, err
		}
		result.Case = &profile
	}
	if topicID != nil && *topicID != 0 {
		var topicRow map[string]any
		err := d.readConn(ctx, func(c *sql.Conn) error {
			var err error
			topicRow, err = oneRow(ctx, c, "SELECT slug, libelle, perimetre FROM sujet WHERE id=?", *topicID)
			return err
		})
		if err != nil {
			return ContextMessageResult{}, err
		}
		if topicRow != nil {
			result.Topic = &CaseTopicBrief{Slug: rowString(topicRow, "slug"), Caption: rowString(topicRow, "libelle"), Scope: rowString(topicRow, "perimetre")}
		}
	}
	var channelIDPtr *int64
	var channelTypeText *string
	if channelRow != nil {
		idValue := mustInt(channelRow, "id")
		channelIDPtr = &idValue
		channelTypeText = textPtr(channelRow, "type")
	}
	mandates, err := d.applicableMandates(ctx, opts, core.ApplicableMandateQuery{
		ChannelID: channelIDPtr, ChannelType: channelTypeText, PersonIDs: personIDs, TopicID: topicID,
	})
	if err != nil {
		return ContextMessageResult{}, err
	}
	result.ApplicableMandates = mandates
	err = d.readConn(ctx, func(c *sql.Conn) error {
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
	if err != nil {
		return ContextMessageResult{}, err
	}
	return result, nil
}

// ContextPerson is `context person` (contexte_personne).
func (d *DB) ContextPerson(ctx context.Context, ref string, opts ContextOptions) (ContextPersonResult, error) {
	personRow, note, err := d.resolvePerson(ctx, ref)
	if err != nil {
		return ContextPersonResult{}, err
	}
	personID := mustInt(personRow, "id")
	shown, err := d.PersonShow(ctx, strconv.FormatInt(personID, 10), opts.Location)
	if err != nil {
		return ContextPersonResult{}, err
	}
	result := ContextPersonResult{
		Person: shown.Profile, RecentMessages: []MessageSummaryLine{}, OpenCases: []CaseSummaryLine{},
		Rules: []RuleLine{}, RecentLog: []ContextLogLine{}, ResolutionNote: note,
	}
	var messageRows, caseRows []map[string]any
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
				"WHERE dp.personne_id=? AND d.etat NOT IN ('clos','abandonne')", personID)
		if err == nil {
			for _, row := range caseRows {
				result.OpenCases = append(result.OpenCases, caseSummaryLine(row, opts.Location))
			}
		}
		return err
	})
	if err != nil {
		return ContextPersonResult{}, err
	}
	summaries, err := d.summarizeMessages(ctx, messageRows, opts)
	if err != nil {
		return ContextPersonResult{}, err
	}
	result.RecentMessages = summaries
	caseIDs := []int64{}
	channelIDs := map[int64]bool{}
	messageIDs := []int64{}
	for _, row := range caseRows {
		caseIDs = append(caseIDs, mustInt(row, "id"))
	}
	for _, row := range messageRows {
		channelIDs[mustInt(row, "canal_id")] = true
		messageIDs = append(messageIDs, mustInt(row, "id"))
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		channelList := []int64{}
		for id := range channelIDs {
			channelList = append(channelList, id)
		}
		history, err := sendHistoryOnConn(ctx, c, channelList, messageIDs, 10, opts.Location)
		if err != nil {
			return err
		}
		result.ReplyHistory = history
		lines, err := recentLogOnConn(ctx, c, &personID, nil, 10, opts.Location)
		if err != nil {
			return err
		}
		result.RecentLog = lines
		return nil
	})
	if err != nil {
		return ContextPersonResult{}, err
	}
	// Rules of the situation: people and their groups, cases.
	ruleSet := core.RuleTargetSet{Person: []int64{personID}, Case: caseIDs}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		groups, err := groupsOfPeople(ctx, c, []int64{personID})
		if err != nil {
			return err
		}
		ruleSet.Group = groups
		return nil
	})
	if err != nil {
		return ContextPersonResult{}, err
	}
	rules, err := d.contextRules(ctx, ruleSet, opts)
	if err != nil {
		return ContextPersonResult{}, err
	}
	result.Rules = rules
	mandates, err := d.applicableMandates(ctx, opts, core.ApplicableMandateQuery{PersonIDs: []int64{personID}})
	if err != nil {
		return ContextPersonResult{}, err
	}
	result.ApplicableMandates = mandates
	return result, nil
}

// ContextCase is `context case` (contexte_dossier).
func (d *DB) ContextCase(ctx context.Context, caseID int64, opts ContextOptions) (ContextCaseResult, error) {
	profile, err := d.CaseShow(ctx, caseID, opts.Location)
	if err != nil {
		return ContextCaseResult{}, err
	}
	result := ContextCaseResult{
		Case: profile, People: []PersonProfile{}, RecentMessages: []MessageSummaryLine{},
		Rules: []RuleLine{}, RecentLog: []ContextLogLine{},
	}
	var messageRows []map[string]any
	var personIDs []int64
	var topicID *int64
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
		return ContextCaseResult{}, err
	}
	for _, pid := range personIDs {
		shown, err := d.PersonShow(ctx, strconv.FormatInt(pid, 10), opts.Location)
		if err != nil {
			return ContextCaseResult{}, err
		}
		profile := shown.Profile
		profile.FactHistory = []FactLine{}
		profile.TrustHistory = []TrustLine{}
		result.People = append(result.People, profile)
	}
	summaries, err := d.summarizeMessages(ctx, messageRows, opts)
	if err != nil {
		return ContextCaseResult{}, err
	}
	result.RecentMessages = summaries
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
		history, err := sendHistoryOnConn(ctx, c, channelList, messageIDs, 10, opts.Location)
		if err != nil {
			return err
		}
		result.ReplyHistory = history
		lines, err := recentLogOnConn(ctx, c, nil, &caseID, 10, opts.Location)
		if err != nil {
			return err
		}
		result.RecentLog = lines
		return nil
	})
	if err != nil {
		return ContextCaseResult{}, err
	}
	ruleSet := core.RuleTargetSet{Person: personIDs, Case: []int64{caseID}, Topic: nil}
	if topicID != nil && *topicID != 0 {
		ruleSet.Topic = []int64{*topicID}
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		groups, err := groupsOfPeople(ctx, c, personIDs)
		if err != nil {
			return err
		}
		ruleSet.Group = groups
		return nil
	})
	if err != nil {
		return ContextCaseResult{}, err
	}
	rules, err := d.contextRules(ctx, ruleSet, opts)
	if err != nil {
		return ContextCaseResult{}, err
	}
	result.Rules = rules
	mandates, err := d.applicableMandates(ctx, opts, core.ApplicableMandateQuery{PersonIDs: personIDs, TopicID: topicID})
	if err != nil {
		return ContextCaseResult{}, err
	}
	result.ApplicableMandates = mandates
	return result, nil
}
