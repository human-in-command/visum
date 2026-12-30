// Strictly read-only: every block is a SELECT on a read connection.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type ContextOptions struct {
	Location    *time.Location
	Now         string
	DefaultMark string
	Translator  *core.Translator
}

type ContextMessageLine struct {
	MessageSummaryLine
	BodyText             string           `json:"body_text"`
	QuotedCut            *MessageQuoteCut `json:"quoted_cut,omitempty"`
	AttachmentsNotListed bool             `json:"attachments_not_listed,omitempty"`
}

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

type SendHistoryLine struct {
	ID        int64   `json:"id"`
	At        *string `json:"at,omitempty"`
	Mode      *string `json:"mode,omitempty"`
	Mark      *string `json:"mark,omitempty"`
	Simulated bool    `json:"simulated"`
	MessageID *int64  `json:"message_id,omitempty"`
	Type      *string `json:"type,omitempty"`
}

type SendHistory struct {
	Proposals []ProposalHistoryLine `json:"proposals"`
	Sends     []SendHistoryLine     `json:"sends"`
}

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

type ApplicableMandateLine struct {
	RuleID        int64   `json:"rule_id"`
	Send          string  `json:"send"`
	Mark          string  `json:"mark"`
	MandateID     *int64  `json:"mandate_id,omitempty"`
	MandateTitle  *string `json:"mandate_title,omitempty"`
	SystemDefault bool    `json:"system_default"`
	Approval      *string `json:"approval,omitempty"`
}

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

type ContextCaseResult struct {
	Case               CaseProfile             `json:"case"`
	People             []PersonProfile         `json:"people"`
	RecentMessages     []MessageSummaryLine    `json:"recent_messages"`
	Rules              []RuleLine              `json:"rules"`
	ApplicableMandates []ApplicableMandateLine `json:"applicable_mandates,omitempty"`
	ReplyHistory       SendHistory             `json:"reply_history"`
	RecentLog          []ContextLogLine        `json:"recent_log"`
}

func (d *DB) ContextMessage(ctx context.Context, id int64, opts ContextOptions) (ContextMessageResult, error) {
	var summaryRowValue, channelRow map[string]any
	result := ContextMessageResult{RecentConversation: []RecentMessageLine{}, RecentLog: []ContextLogLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		summaryRowValue, channelRow, err = loadContextMessage(ctx, c, id, opts, &result)
		return err
	})
	if err != nil {
		return ContextMessageResult{}, err
	}
	authorPersonID := intPtr(summaryRowValue, "auteur_personne_id")
	caseID := intPtr(summaryRowValue, "dossier_id")
	topicID := intPtr(summaryRowValue, "sujet_id")
	if err := d.summarizeContextMessage(ctx, summaryRowValue, channelRow, opts, &result); err != nil {
		return ContextMessageResult{}, err
	}
	personIDs, err := d.fillContextAuthor(ctx, authorPersonID, opts, &result)
	if err != nil {
		return ContextMessageResult{}, err
	}
	if caseID != nil && *caseID != 0 {
		profile, err := d.CaseShow(ctx, *caseID, opts.Location)
		if err != nil {
			return ContextMessageResult{}, err
		}
		result.Case = &profile
	}
	if result.Topic, err = d.contextTopic(ctx, topicID); err != nil {
		return ContextMessageResult{}, err
	}
	result.ApplicableMandates, err = d.contextMessageMandates(ctx, channelRow, personIDs, topicID, opts)
	if err != nil {
		return ContextMessageResult{}, err
	}
	if err := d.fillContextMessageHistory(ctx, id, channelRow, authorPersonID, opts, &result); err != nil {
		return ContextMessageResult{}, err
	}
	return result, nil
}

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
	messageRows, caseRows, err := d.contextPersonRows(ctx, personID, opts, &result)
	if err != nil {
		return ContextPersonResult{}, err
	}
	result.RecentMessages, err = d.summarizeMessages(ctx, messageRows, opts)
	if err != nil {
		return ContextPersonResult{}, err
	}
	caseIDs := []int64{}
	for _, row := range caseRows {
		caseIDs = append(caseIDs, mustInt(row, "id"))
	}
	result.ReplyHistory, result.RecentLog, err = d.contextActivity(ctx, messageRows, &personID, nil, opts)
	if err != nil {
		return ContextPersonResult{}, err
	}
	ruleSet := core.RuleTargetSet{Person: []int64{personID}, Case: caseIDs}
	result.Rules, err = d.contextRulesWithGroups(ctx, ruleSet, []int64{personID}, opts)
	if err != nil {
		return ContextPersonResult{}, err
	}
	mandates, err := d.applicableMandates(ctx, opts, core.ApplicableMandateQuery{PersonIDs: []int64{personID}})
	if err != nil {
		return ContextPersonResult{}, err
	}
	result.ApplicableMandates = mandates
	return result, nil
}

func (d *DB) ContextCase(ctx context.Context, caseID int64, opts ContextOptions) (ContextCaseResult, error) {
	profile, err := d.CaseShow(ctx, caseID, opts.Location)
	if err != nil {
		return ContextCaseResult{}, err
	}
	result := ContextCaseResult{
		Case: profile, People: []PersonProfile{}, RecentMessages: []MessageSummaryLine{},
		Rules: []RuleLine{}, RecentLog: []ContextLogLine{},
	}
	messageRows, personIDs, topicID, err := d.contextCaseRows(ctx, caseID)
	if err != nil {
		return ContextCaseResult{}, err
	}
	for _, pid := range personIDs {
		profile, err := d.contextPersonProfile(ctx, pid, opts)
		if err != nil {
			return ContextCaseResult{}, err
		}
		result.People = append(result.People, profile)
	}
	result.RecentMessages, err = d.summarizeMessages(ctx, messageRows, opts)
	if err != nil {
		return ContextCaseResult{}, err
	}
	result.ReplyHistory, result.RecentLog, err = d.contextActivity(ctx, messageRows, nil, &caseID, opts)
	if err != nil {
		return ContextCaseResult{}, err
	}
	ruleSet := core.RuleTargetSet{Person: personIDs, Case: []int64{caseID}, Topic: nil}
	if topicID != nil && *topicID != 0 {
		ruleSet.Topic = []int64{*topicID}
	}
	result.Rules, err = d.contextRulesWithGroups(ctx, ruleSet, personIDs, opts)
	if err != nil {
		return ContextCaseResult{}, err
	}
	mandates, err := d.applicableMandates(ctx, opts, core.ApplicableMandateQuery{PersonIDs: personIDs, TopicID: topicID})
	if err != nil {
		return ContextCaseResult{}, err
	}
	result.ApplicableMandates = mandates
	return result, nil
}
