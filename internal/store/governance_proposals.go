//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	ErrInvalidProposalState = errors.New("unknown proposal state")
	ErrProposalNotFound     = errors.New("proposal not found")
)

type ProposalLine struct {
	ID            int64   `json:"id"`
	CreatedAt     string  `json:"created_at"`
	MessageID     *int64  `json:"message_id"`
	ChannelID     *int64  `json:"channel_id"`
	Recipients    *string `json:"recipients"`
	Action        string  `json:"action"`
	State         string  `json:"state"`
	ComputedSend  *string `json:"computed_send"`
	AutoJudgment  *string `json:"auto_judgment"`
	ChannelThread *int64  `json:"channel_thread"`
	ChannelMsg    *int64  `json:"channel_msg"`
	ToNote        *string `json:"to_note,omitempty"`
}

type ProposalListOptions struct {
	State      string
	MessageID  *int64
	All        bool // include the decision-log entries that propose nothing
	Limit      *int
	Location   *time.Location
	Translator *core.Translator
	Warn       func(string)
}

type ProposalListResult struct {
	Proposals []ProposalLine `json:"proposals"`
	Total     int            `json:"total"`
	Truncated bool           `json:"truncated"`
}

var validProposalStates = []string{"ouverte", "decidee", "envoyee", "abandonnee"} //nolint:misspell // stored states shared with Python

func (d *DB) draftNoteLine(ctx context.Context, c *sql.Conn, row map[string]any, loc *time.Location, tr *core.Translator) (*string, error) {
	channelID, ok := mapInt(row, "canal_id")
	if !ok {
		return nil, nil
	}
	//nolint:misspell // the stored sender values below are shared with Python
	replies := []core.DraftReply{}
	messageRows, err := rowMap(ctx, c,
		"SELECT COALESCE(emetteur,'titulaire') AS par, MAX(recu_le) AS le FROM message WHERE canal_id=? "+
			"AND (emetteur IN ('titulaire','assistant','assistant_presume') OR (emetteur IS NULL AND de_titulaire=1)) GROUP BY 1",
		channelID)
	if err != nil {
		return nil, err
	}
	for _, r := range messageRows {
		replies = append(replies, core.DraftReply{By: rowString(r, "par"), At: rowString(r, "le")})
	}
	//nolint:misspell // the stored send types below are shared with Python
	sendRows, err := rowMap(ctx, c,
		"SELECT 'assistant' AS par, le FROM envoi WHERE canal_id=? AND simule=0 AND type IN ('message','mail') "+
			"AND proposition_id IS NOT ? AND ((http IS NULL AND ref_message IS NOT NULL) OR http<300)",
		channelID, mustInt(row, "id"))
	if err != nil {
		return nil, err
	}
	for _, r := range sendRows {
		replies = append(replies, core.DraftReply{By: rowString(r, "par"), At: rowString(r, "le")})
	}
	reply, found := core.LatestDraftReply(replies, rowString(row, "cree_le"))
	if !found {
		return nil, nil
	}
	channelRow, err := oneRow(ctx, c, "SELECT type FROM canal WHERE id=?", channelID)
	if err != nil {
		return nil, err
	}
	channelType := ""
	if channelRow != nil {
		channelType = rowString(channelRow, "type")
	}
	if tr == nil {
		tr = d.keyTr
	}
	note := core.DraftAnnotationNote(mustInt(row, "id"), channelType, reply, loc, tr)
	creator, _, err := creatorOnConn(ctx, c, core.Designation{Table: core.OwnedProposal, ID: mustInt(row, "id")})
	if err != nil {
		return nil, err
	}
	if !core.MayDropDraft(creator.KeyID, d.keyCaller) {
		overtaken := core.ProposalReply(reply)
		_, note = core.ProposalOvertaken(&overtaken, channelType, textValue(localPtr(reply.At, loc)), mustInt(row, "id"),
			creator.KeyID, d.keyCaller, tr)
	}
	return &note, nil
}

func (d *DB) ProposalList(ctx context.Context, opts ProposalListOptions) (ProposalListResult, error) {
	if opts.State != "" && !containsString(validProposalStates, opts.State) {
		return ProposalListResult{}, fmt.Errorf("%w: %q", ErrInvalidProposalState, opts.State)
	}
	cond := []string{}
	args := []any{}
	if opts.State != "" {
		cond = append(cond, "pr.etat=?")
		args = append(args, opts.State)
	}
	if opts.MessageID != nil {
		cond = append(cond, "pr.message_id=?")
		args = append(args, *opts.MessageID)
	}
	if !opts.All {
		cond = append(cond, "pr.action<>'rien'")
	}
	// Sealed targets stay hidden (#695).
	cond = append(cond, unsealedProposalCondition("pr"))
	where := ""
	if len(cond) > 0 {
		where = "WHERE " + cond[0]
		for _, piece := range cond[1:] {
			where += " AND " + piece
		}
		where += " "
	}
	limit := listLimitValue(opts.Limit, 30)
	result := ProposalListResult{Proposals: []ProposalLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT pr.id, pr.cree_le, pr.message_id, pr.canal_id, pr.destinataires, pr.action, pr.etat, pr.envoi_calcule, "+
				"pr.jugement_auto, pr.canal_fil, pr.canal_msg FROM proposition pr "+where+
				"ORDER BY pr.id DESC LIMIT ?", append(args, limit)...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			line := ProposalLine{
				ID: mustInt(row, "id"), CreatedAt: rowString(row, "cree_le"), MessageID: intPtr(row, "message_id"),
				ChannelID: intPtr(row, "canal_id"), Recipients: textPtr(row, "destinataires"),
				Action: rowString(row, "action"), State: rowString(row, "etat"),
				ComputedSend: textPtr(row, "envoi_calcule"), AutoJudgment: textPtr(row, "jugement_auto"),
				ChannelThread: intPtr(row, "canal_fil"), ChannelMsg: intPtr(row, "canal_msg"),
			}
			if line.State == "ouverte" && line.Action == "propose" { //nolint:misspell // stored state and action shared with Python
				note, err := d.draftNoteLine(ctx, c, row, opts.Location, opts.Translator)
				if err != nil {
					return err
				}
				line.ToNote = note
			}
			result.Proposals = append(result.Proposals, line)
		}
		return nil
	})
	if err != nil {
		return ProposalListResult{}, err
	}
	info, err := d.ListCutoff(ctx, len(result.Proposals), "proposition pr "+where, args, opts.Warn)
	if err != nil {
		return ProposalListResult{}, err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

type ProposalProfile struct {
	ID             int64           `json:"id"`
	CreatedAt      string          `json:"created_at"`
	MessageID      *int64          `json:"message_id"`
	ChannelID      *int64          `json:"channel_id"`
	Recipients     *string         `json:"recipients"`
	Text           *string         `json:"text"`
	FirstDraft     *string         `json:"first_draft,omitempty"`
	Options        *string         `json:"options"`
	RuleID         *int64          `json:"mode_rule_id"`
	ComputedSend   *string         `json:"computed_send"`
	ComputedMark   *string         `json:"computed_mark"`
	AutoJudgment   *string         `json:"auto_judgment"`
	JudgmentReason *string         `json:"judgment_reason"`
	Action         string          `json:"action"`
	ChannelThread  *int64          `json:"channel_thread"`
	ChannelMsg     *int64          `json:"channel_msg"`
	State          string          `json:"state"`
	ToneCheck      json.RawMessage `json:"tone_check,omitempty"`
}

type OwnerAnswer struct {
	ID         int64   `json:"id"`
	CreatedAt  string  `json:"created_at"`
	ProposalID *int64  `json:"proposal_id"`
	FinalText  *string `json:"final_text"`
	ApprovalID *int64  `json:"approval_id"`
	Answer     string  `json:"answer"`
	Verdict    string  `json:"verdict"`
	Remark     *string `json:"remark"`
}

type ProposalSend struct {
	ID         int64   `json:"id"`
	CreatedAt  string  `json:"created_at"`
	ProposalID *int64  `json:"proposal_id"`
	MessageID  *int64  `json:"message_id"`
	ChannelID  *int64  `json:"channel_id"`
	MessageRef *string `json:"message_ref"`
	Mode       string  `json:"mode"`
	Mark       *string `json:"mark"`
	MandateID  *int64  `json:"mandate_id"`
	RuleID     *int64  `json:"mode_rule_id"`
	ApprovalID *int64  `json:"approval_id"`
	Size       *int64  `json:"size"`
	Http       *int64  `json:"http"`
	At         string  `json:"at"`
	Simulated  bool    `json:"simulated"`
	Type       string  `json:"type"`
	EventID    *int64  `json:"event_id"`
	Operation  *string `json:"operation"`
	AgendaKey  *string `json:"agenda_key"`
	MailKey    *string `json:"mail_key"`
	AccountID  *int64  `json:"account_id"`
	SpaceID    *int64  `json:"space_id"`
}

type ProposalMessageBrief struct {
	ID         int64   `json:"id"`
	ChannelID  *int64  `json:"channel_id"`
	Author     *string `json:"author_name"`
	ReceivedAt *string `json:"received_at"`
	Subject    *string `json:"subject"`
	Status     string  `json:"status"`
}

type ProposalShowResult struct {
	Proposal ProposalProfile       `json:"proposal"`
	Answers  []OwnerAnswer         `json:"answers"`
	Sends    []ProposalSend        `json:"sends"`
	Message  *ProposalMessageBrief `json:"message"`
	// nil when the draft was not dropped or no reason was given.
	DropReason *string          `json:"drop_reason,omitempty"`
	LaterReply *core.LaterReply `json:"later_reply,omitempty"`
}

// Sealed proposals are excluded (#695): they answer not found.
func proposalShowRowSQL() string {
	return "SELECT * FROM proposition WHERE id=? AND " + unsealedProposalCondition("proposition")
}

func proposalProfileOf(row map[string]any) ProposalProfile {
	return ProposalProfile{
		ID: mustInt(row, "id"), CreatedAt: rowString(row, "cree_le"), MessageID: intPtr(row, "message_id"),
		ChannelID: intPtr(row, "canal_id"), Recipients: textPtr(row, "destinataires"), Text: textPtr(row, "texte"),
		Options: textPtr(row, "options"), RuleID: intPtr(row, "regle_mode_id"),
		ComputedSend: textPtr(row, "envoi_calcule"), ComputedMark: textPtr(row, "marque_calculee"),
		AutoJudgment: textPtr(row, "jugement_auto"), JudgmentReason: textPtr(row, "jugement_raison"),
		Action: rowString(row, "action"), ChannelThread: intPtr(row, "canal_fil"), ChannelMsg: intPtr(row, "canal_msg"),
		State: rowString(row, "etat"),
	}
}

func shownTextOf(row map[string]any) string {
	return textValue(shownTextPtr(row))
}

func shownTextPtr(row map[string]any) *string {
	return core.ShownProposalText(textPtr(row, "texte"), rowString(row, "reponse"), textPtr(row, "texte_final"))
}

func (p *ProposalProfile) showDecidedText(answers []OwnerAnswer) {
	if len(answers) == 0 {
		return
	}
	draft := p.Text
	last := answers[len(answers)-1]
	p.Text = core.ShownProposalText(draft, last.Answer, last.FinalText)
	if draft != nil && *draft != *p.Text {
		p.FirstDraft = draft
	}
}

func toneCheckJSON(tone string, proposalID int64) (json.RawMessage, error) {
	if json.Valid([]byte(tone)) {
		return json.RawMessage(tone), nil
	}
	encoded, err := json.Marshal(tone)
	if err != nil {
		return nil, fmt.Errorf("read the tone check of proposal #%d: %w", proposalID, err)
	}
	return encoded, nil
}

func ownerAnswersOnConn(ctx context.Context, c *sql.Conn, proposalID int64) ([]OwnerAnswer, error) {
	answers := []OwnerAnswer{}
	answerRows, err := rowMap(ctx, c, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id", proposalID)
	if err != nil {
		return nil, err
	}
	for _, answerRow := range answerRows {
		answers = append(answers, OwnerAnswer{
			ID: mustInt(answerRow, "id"), CreatedAt: rowString(answerRow, "cree_le"),
			ProposalID: intPtr(answerRow, "proposition_id"),
			FinalText:  textPtr(answerRow, "texte_final"), ApprovalID: intPtr(answerRow, "parole_id"),
			Answer: rowString(answerRow, "reponse"), Verdict: rowString(answerRow, "verdict"),
			Remark: textPtr(answerRow, "remarque"),
		})
	}
	return answers, nil
}

func proposalSendsOnConn(ctx context.Context, c *sql.Conn, proposalID int64) ([]ProposalSend, error) {
	sends := []ProposalSend{}
	sendRows, err := rowMap(ctx, c, "SELECT * FROM envoi WHERE proposition_id=? ORDER BY id", proposalID)
	if err != nil {
		return nil, err
	}
	for _, sendRow := range sendRows {
		sends = append(sends, ProposalSend{
			ID: mustInt(sendRow, "id"), CreatedAt: rowString(sendRow, "cree_le"),
			ProposalID: intPtr(sendRow, "proposition_id"), MessageID: intPtr(sendRow, "message_id"),
			ChannelID: intPtr(sendRow, "canal_id"), MessageRef: textPtr(sendRow, "ref_message"),
			Mode: rowString(sendRow, "mode"), Mark: textPtr(sendRow, "marque"), MandateID: intPtr(sendRow, "mandat_id"),
			RuleID: intPtr(sendRow, "regle_mode_id"), ApprovalID: intPtr(sendRow, "parole_id"),
			Size: intPtr(sendRow, "taille"), Http: intPtr(sendRow, "http"), At: rowString(sendRow, "le"),
			Simulated: mustInt(sendRow, "simule") != 0, Type: rowString(sendRow, "type"),
			EventID: intPtr(sendRow, "evenement_id"), Operation: textPtr(sendRow, "operation"),
			AgendaKey: textPtr(sendRow, "cle_agenda"), MailKey: textPtr(sendRow, "cle_mail"),
			AccountID: intPtr(sendRow, "compte_id"), SpaceID: intPtr(sendRow, "espace_id"),
		})
	}
	return sends, nil
}

func proposalMessageOnConn(ctx context.Context, c *sql.Conn, messageID int64) (*ProposalMessageBrief, error) {
	messageRow, err := oneRow(ctx, c,
		"SELECT id, canal_id, auteur_nom, recu_le, objet, statut FROM message WHERE id=? AND "+unsealedMessageCondition("message"), messageID)
	if err != nil || messageRow == nil {
		return nil, err
	}
	return &ProposalMessageBrief{
		ID: mustInt(messageRow, "id"), ChannelID: intPtr(messageRow, "canal_id"),
		Author: textPtr(messageRow, "auteur_nom"), ReceivedAt: textPtr(messageRow, "recu_le"),
		Subject: textPtr(messageRow, "objet"), Status: rowString(messageRow, "statut"),
	}, nil
}

func (d *DB) ProposalShow(ctx context.Context, proposalID int64) (ProposalShowResult, error) {
	result := ProposalShowResult{Answers: []OwnerAnswer{}, Sends: []ProposalSend{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, proposalShowRowSQL(), proposalID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrProposalNotFound, proposalID)
		}
		profile := proposalProfileOf(row)
		if tone, ok := mapText(row, "tone_check"); ok && tone != "" {
			if profile.ToneCheck, err = toneCheckJSON(tone, proposalID); err != nil {
				return err
			}
		}
		result.Proposal = profile
		if result.DropReason, err = dropReasonOnConn(ctx, c, proposalID); err != nil {
			return err
		}
		if result.Answers, err = ownerAnswersOnConn(ctx, c, proposalID); err != nil {
			return err
		}
		result.Proposal.showDecidedText(result.Answers)
		if result.LaterReply, err = laterReplyOnConn(ctx, c, proposalID); err != nil {
			return err
		}
		if result.Sends, err = proposalSendsOnConn(ctx, c, proposalID); err != nil {
			return err
		}
		if profile.MessageID != nil {
			if result.Message, err = proposalMessageOnConn(ctx, c, *profile.MessageID); err != nil {
				return err
			}
		}
		return d.cutProposalOnConn(ctx, c, &result)
	})
	if err != nil {
		return ProposalShowResult{}, err
	}
	return result, nil
}
