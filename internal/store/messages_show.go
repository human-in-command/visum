// Strictly read-only: showing a message writes nothing. A stored body is never replaced by its preview, and a
// quoted end is cut only on the sure proof of `core.FindQuoted`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

var (
	ErrMessageNotFound    = errors.New("message not found")
	ErrEmptyMessageSearch = errors.New("empty search text")
)

// `CORPS_MAX` of the connector base: a body that long may be truncated, its quote with it.
const messageBodyMaxChars = 20000

type MessageSummaryLine struct {
	ID             int64          `json:"id"`
	Channel        *string        `json:"channel,omitempty"`
	ChannelType    *string        `json:"channel_type,omitempty"`
	Author         *string        `json:"author,omitempty"`
	FromOwner      bool           `json:"from_owner"`
	Sender         *string        `json:"sender,omitempty"`
	Label          *string        `json:"label,omitempty"`
	ReceivedLocal  *string        `json:"received_at_local,omitempty"`
	Subject        *string        `json:"subject,omitempty"`
	Preview        string         `json:"preview"`
	Status         string         `json:"status"`
	Urgency        *string        `json:"urgency,omitempty"`
	EditedLocal    *string        `json:"edited_at,omitempty"`
	HasAttachments bool           `json:"has_attachments"`
	TopicID        *int64         `json:"topic_id,omitempty"`
	CaseID         *int64         `json:"case_id,omitempty"`
	FollowUpLocal  *string        `json:"follow_up_local,omitempty"`
	SourceRead     *bool          `json:"source_read,omitempty"`
	Mode           *core.SendMode `json:"mode,omitempty"`
	FollowRule     *FollowLine    `json:"follow_rule,omitempty"`
}

type MessageAttachmentLine struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Type         *string `json:"type,omitempty"`
	Size         *int64  `json:"size,omitempty"`
	Kind         *string `json:"kind,omitempty"`
	ReadLocal    *string `json:"read_local,omitempty"`
	AgentSummary *string `json:"agent_summary,omitempty"`
}

type MessageRecipientLine struct {
	Role    string  `json:"role"`
	Name    *string `json:"name,omitempty"`
	Mail    *string `json:"mail,omitempty"`
	IsOwner bool    `json:"is_owner"`
}

// The owner is located by address, and being absent proves nothing: they are recorded only when the collection
// saw them.
type MessageRecipients struct {
	List        []MessageRecipientLine `json:"list"`
	OwnerListed bool                   `json:"owner_listed"`
}

type MessageStatusLine struct {
	Status *string `json:"status"`
	At     *string `json:"at,omitempty"`
	By     *string `json:"by,omitempty"`
	Reason *string `json:"reason,omitempty"`
}

type MessageReactionLine struct {
	Reaction  string  `json:"reaction"`
	Name      *string `json:"name,omitempty"`
	Sender    *string `json:"sender,omitempty"`
	At        *string `json:"at,omitempty"`
	RemovedAt *string `json:"removed_at,omitempty"`
}

type RecentMessageLine struct {
	ID            int64   `json:"id"`
	Author        *string `json:"author,omitempty"`
	Sender        *string `json:"sender,omitempty"`
	ReceivedLocal *string `json:"received_at_local,omitempty"`
	Preview       string  `json:"preview"`
	Status        string  `json:"status"`
}

type MessageQuoteCut struct {
	WordsRemoved int   `json:"words_removed"`
	SourceID     int64 `json:"source_id"`
}

type MessageLinks struct {
	MessageRef      *string `json:"message_ref,omitempty"`
	ConversationRef *string `json:"conversation_ref,omitempty"`
	InternetID      *string `json:"internet_message_id,omitempty"`
}

type MessageShowResult struct {
	MessageSummaryLine
	BodyText             string                  `json:"body_text"`
	QuotedCut            *MessageQuoteCut        `json:"quoted_cut,omitempty"`
	NoText               bool                    `json:"no_text"`
	SourceClass          *string                 `json:"source_class,omitempty"`
	EchoOf               *int64                  `json:"echo_of,omitempty"`
	AuthorEmail          *string                 `json:"author_email,omitempty"`
	AuthorPerson         *PersonBrief            `json:"author_person,omitempty"`
	Attachments          []MessageAttachmentLine `json:"attachments"`
	AttachmentsNotListed bool                    `json:"attachments_not_listed"`
	ToSummarise          []int64                 `json:"to_summarise,omitempty"`
	ImageAttachments     []int64                 `json:"image_attachments,omitempty"`
	Recipients           *MessageRecipients      `json:"recipients,omitempty"`
	Mail                 *core.SourceMailFacts   `json:"-"` // as stored, nil without typed fields
	Links                MessageLinks            `json:"links"`
	StatusHistory        []MessageStatusLine     `json:"status_history"`
	Reactions            []MessageReactionLine   `json:"reactions"`
	RecentConversation   []RecentMessageLine     `json:"recent_conversation"`
	Claim                *core.MessageClaim      `json:"-"` // the claim holding the message now, nil when free (#798)
}

type MessageShowOptions struct {
	Full        bool
	Location    *time.Location
	Now         string
	DefaultMark string
}

func messageSummaryFromRow(row map[string]any, channelTitle, channelType *string, loc *time.Location) MessageSummaryLine {
	author := textPtr(row, "auteur_nom")
	if author == nil {
		author = textPtr(row, "auteur_mail")
	}
	sender := textPtr(row, "emetteur")
	var label *string
	if sender != nil && containsString(core.AgentSenders, *sender) {
		tag := "[agent]"
		label = &tag
	}
	return MessageSummaryLine{
		ID: mustInt(row, "id"), Channel: channelTitle, ChannelType: channelType, Author: author,
		FromOwner: mustInt(row, "de_titulaire") != 0, Sender: sender, Label: label,
		ReceivedLocal: localPtr(rowString(row, "recu_le"), loc), Subject: textPtr(row, "objet"),
		Preview: core.PreviewText(rowString(row, "corps_texte"), 300), Status: rowString(row, "statut"),
		Urgency: textPtr(row, "urgence"), HasAttachments: mustInt(row, "a_pieces") != 0,
		TopicID: intPtr(row, "sujet_id"), CaseID: intPtr(row, "dossier_id"),
		FollowUpLocal: localPtr(rowString(row, "echeance_relance"), loc),
		EditedLocal:   localPtr(rowString(row, "edited_at"), loc),
	}
}

func quotedPrecedentsSQL() string {
	return "SELECT CASE WHEN " + unsealedMessageCondition("message") + " THEN message.id ELSE 0 END AS source_id, objet, corps_texte " +
		"FROM message WHERE canal_id=? AND message.id<>? AND recu_le<? ORDER BY recu_le DESC LIMIT 50"
}

func readableBody(body, subject string, precedents []core.QuotedPrecedent) (string, *MessageQuoteCut) {
	if body == "" {
		return body, nil
	}
	start, sourceID, found := core.FindQuoted(body, subject, precedents, utf8.RuneCountInString(body) >= messageBodyMaxChars)
	if !found {
		return body, nil
	}
	words := len(core.CitationWords(body[start:]))
	return strings.TrimRight(body[:start], " \t\r\n"), &MessageQuoteCut{WordsRemoved: words, SourceID: sourceID}
}

func (d *DB) MessageShow(ctx context.Context, id int64, opts MessageShowOptions) (MessageShowResult, error) {
	result := MessageShowResult{
		Attachments: []MessageAttachmentLine{}, StatusHistory: []MessageStatusLine{},
		Reactions: []MessageReactionLine{}, RecentConversation: []RecentMessageLine{},
	}
	var messageRow, channelRow map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, readableMessageByIDSQL(), id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
		}
		messageRow = row
		channelID, _ := mapInt(row, "canal_id")
		channelRow, err = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", channelID)
		if err != nil {
			return err
		}
		return d.fillMessageShow(ctx, c, &result, row, channelRow, opts)
	})
	if err != nil {
		return MessageShowResult{}, err
	}
	// The send mode reads the matrix on its own connection, after this read closed.
	if mode, merr := d.messageMode(ctx, messageRow, channelRow, opts); merr == nil && mode != nil {
		result.Mode = mode
	}
	return result, nil
}

func (d *DB) fillMessageShow(ctx context.Context, c *sql.Conn, result *MessageShowResult, row, channelRow map[string]any, opts MessageShowOptions) error {
	loc := opts.Location
	var channelTitle, channelType *string
	body := rowString(row, "corps_texte")
	subject := rowString(row, "objet")
	if channelRow != nil {
		channelTitle = textPtr(channelRow, "titre")
		channelType = textPtr(channelRow, "type")
	}
	result.MessageSummaryLine = messageSummaryFromRow(row, channelTitle, channelType, loc)
	isMail := channelType != nil && *channelType == "conversation_mail" //nolint:misspell // stored channel type, shared with Python
	if opts.Full || !isMail {
		result.BodyText = body
	} else {
		channelID, _ := mapInt(row, "canal_id")
		precedentRows, err := rowMap(ctx, c, quotedPrecedentsSQL(), channelID, result.ID, rowString(row, "recu_le"))
		if err != nil {
			return err
		}
		precedents := make([]core.QuotedPrecedent, 0, len(precedentRows))
		for _, precedent := range precedentRows {
			precedents = append(precedents, core.QuotedPrecedent{
				ID: mustInt(precedent, "source_id"), Subject: rowString(precedent, "objet"), Body: rowString(precedent, "corps_texte"),
			})
		}
		result.BodyText, result.QuotedCut = readableBody(body, subject, precedents)
	}
	result.NoText = strings.TrimSpace(body) == ""
	claim, err := readClaimOnConn(ctx, c, result.ID)
	if err != nil {
		return err
	}
	if now, err := core.ParseUTC(opts.Now); err == nil && claim.Active(now) {
		result.Claim = claim
	}
	result.SourceClass = textPtr(row, "source_class")
	result.AuthorEmail = textPtr(row, "auteur_mail")
	result.Links = MessageLinks{
		MessageRef: textPtr(row, "ref_message"), ConversationRef: textPtr(row, "ref_conversation"),
		InternetID: textPtr(row, "internet_message_id"),
	}
	if authorID, ok := mapInt(row, "auteur_personne_id"); ok && authorID != 0 {
		person, err := oneRow(ctx, c, "SELECT id, slug, nom FROM personne WHERE id=?", authorID)
		if err != nil {
			return err
		}
		if person != nil {
			result.AuthorPerson = &PersonBrief{ID: mustInt(person, "id"), Slug: rowString(person, "slug"), Name: rowString(person, "nom")}
		}
	}
	if sourceRead, err := messageSourceRead(ctx, c, result.ID); err != nil {
		return err
	} else if sourceRead != nil {
		result.SourceRead = sourceRead
	}
	if ruleID, ok := mapInt(row, "regle_suivi_id"); ok && ruleID != 0 {
		ruleRow, err := oneRow(ctx, c, followRulesQuery+" WHERE f.id=?", ruleID)
		if err != nil {
			return err
		}
		if ruleRow != nil {
			line := followLineOf(ruleRow)
			result.FollowRule = &line
		}
	}
	if isMail {
		if echoOf, err := d.messageEchoOf(ctx, c, row); err != nil {
			return err
		} else if echoOf != nil {
			result.EchoOf = echoOf
		}
		recipients, err := d.messageRecipients(ctx, c, result.ID)
		if err != nil {
			return err
		}
		result.Recipients = recipients
		if result.Mail, err = messageMail(ctx, c, result.ID); err != nil {
			return err
		}
	}
	if err := d.fillMessageAttachments(ctx, c, result, isMail, loc); err != nil {
		return err
	}
	statusRows, err := rowMap(ctx, c, "SELECT * FROM message_statut WHERE message_id=? ORDER BY id", result.ID)
	if err != nil {
		return err
	}
	for _, status := range statusRows {
		reason, err := statusReasonOnConn(ctx, c, textPtr(status, "raison"))
		if err != nil {
			return err
		}
		result.StatusHistory = append(result.StatusHistory, MessageStatusLine{
			Status: textPtr(status, "statut"), At: localPtr(rowString(status, "le"), loc),
			By: textPtr(status, "par"), Reason: reason,
		})
	}
	reactionRows, err := rowMap(ctx, c, "SELECT * FROM message_reaction WHERE message_id=? AND COALESCE(personne_id,0) NOT IN ("+sealedPersonIDsSQL+") ORDER BY le, id", result.ID)
	if err != nil {
		return err
	}
	for _, reaction := range reactionRows {
		result.Reactions = append(result.Reactions, MessageReactionLine{
			Reaction: rowString(reaction, "reaction"), Name: textPtr(reaction, "nom"), Sender: textPtr(reaction, "emetteur"),
			At: localPtr(rowString(reaction, "le"), loc), RemovedAt: localPtr(rowString(reaction, "retiree_le"), loc),
		})
	}
	recentRows, err := rowMap(ctx, c,
		"SELECT * FROM message WHERE canal_id=? AND id<>? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 8",
		mustInt(row, "canal_id"), result.ID)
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
			ReceivedLocal: localPtr(rowString(recent, "recu_le"), loc),
			Preview:       core.PreviewText(rowString(recent, "corps_texte"), 200), Status: rowString(recent, "statut"),
		})
	}
	return nil
}

// None listed for a mail that has some is a signal, never an empty list read as "no attachment".
func (d *DB) fillMessageAttachments(ctx context.Context, c *sql.Conn, result *MessageShowResult, isMail bool, loc *time.Location) error {
	block, err := loadMessageAttachments(ctx, c, result.ID, isMail, loc)
	if err != nil {
		return err
	}
	result.AttachmentsNotListed = block.NotListed
	result.Attachments = block.Lines
	result.ToSummarise = block.ToSummarise
	result.ImageAttachments = block.Images
	return nil
}

func loadMessageAttachments(ctx context.Context, c *sql.Conn, messageID int64, isMail bool, loc *time.Location) (MessageAttachments, error) {
	var block MessageAttachments
	var marker int64
	err := c.QueryRowContext(ctx, "SELECT a_pieces FROM message WHERE id=?", messageID).Scan(&marker)
	if err != nil {
		return block, fmt.Errorf("read the attachments flag of message %d: %w", messageID, err)
	}
	if marker != 0 {
		var anyPiece int64
		err := c.QueryRowContext(ctx, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", messageID).Scan(&anyPiece)
		if errors.Is(err, sql.ErrNoRows) {
			block.NotListed = true
			return block, nil
		}
		if err != nil {
			return block, fmt.Errorf("read the attachments of message %d: %w", messageID, err)
		}
	}
	pieceRows, err := rowMap(ctx, c, "SELECT * FROM piece WHERE message_id=? ORDER BY id", messageID)
	if err != nil {
		return block, err
	}
	for _, piece := range pieceRows {
		line := MessageAttachmentLine{
			ID: mustInt(piece, "id"), Name: rowString(piece, "nom"), Type: textPtr(piece, "type"),
			Size: intPtr(piece, "taille"), Kind: textPtr(piece, "genre"),
			ReadLocal: localPtr(rowString(piece, "lue_le"), loc),
		}
		note, err := oneRow(ctx, c,
			"SELECT texte FROM note WHERE objet_table='piece' AND objet_id=? AND auteur='assistant' AND valide_au IS NULL ORDER BY id DESC LIMIT 1",
			line.ID)
		if err != nil {
			return block, err
		}
		if note != nil {
			line.AgentSummary = textPtr(note, "texte")
		}
		block.Lines = append(block.Lines, line)
		if line.Kind != nil && *line.Kind == "image" {
			block.Images = append(block.Images, line.ID)
		}
		// An attachment still without an agent summary, and read — or not a mail image (a logo or
		// signature image counts only once read).
		if line.AgentSummary == nil && (line.ReadLocal != nil || !isMail || line.Kind == nil || *line.Kind != "image") {
			block.ToSummarise = append(block.ToSummarise, line.ID)
		}
	}
	return block, nil
}

// nil when no flag is stored.
func messageSourceRead(ctx context.Context, c *sql.Conn, messageID int64) (*bool, error) {
	row, err := oneRow(ctx, c,
		"SELECT valeur FROM lien WHERE objet_table='message' AND type='lu_source' AND objet_id=? ORDER BY id DESC LIMIT 1",
		messageID)
	if err != nil || row == nil {
		return nil, err
	}
	read := rowString(row, "valeur") == "1"
	return &read, nil
}

func (d *DB) messageEchoOf(ctx context.Context, c *sql.Conn, row map[string]any) (*int64, error) {
	info, ok := core.DetectEcho(core.EchoMessage{
		AuthorMail: rowString(row, "auteur_mail"), Subject: rowString(row, "objet"),
		AuthorName: rowString(row, "auteur_nom"), Body: rowString(row, "corps_texte"),
	})
	if !ok || rowString(row, "recu_le") == "" {
		return nil, nil
	}
	types := core.EchoChatChannelTypes[info.Platform]
	if len(types) == 0 {
		return nil, nil
	}
	from, to, err := core.EchoWindow(rowString(row, "recu_le"))
	if err != nil {
		return nil, fmt.Errorf("read the echo window of message %d: %w", mustInt(row, "id"), err)
	}
	args := []any{}
	for _, channelType := range types {
		args = append(args, channelType)
	}
	args = append(args, from, to)
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.corps_texte, m.recu_le, m.auteur_nom, c.type AS canal_type FROM message m "+
			"JOIN canal c ON c.id=m.canal_id WHERE c.type IN ("+placeHolders(len(types))+") AND m.recu_le BETWEEN ? AND ? AND "+unsealedMessageCondition("m"),
		args...)
	if err != nil {
		return nil, err
	}
	candidates := make([]core.EchoCandidate, 0, len(rows))
	for _, candidate := range rows {
		candidates = append(candidates, core.EchoCandidate{
			ID: mustInt(candidate, "id"), ChannelType: rowString(candidate, "canal_type"),
			ReceivedAt: rowString(candidate, "recu_le"), AuthorName: rowString(candidate, "auteur_nom"),
			Body: rowString(candidate, "corps_texte"),
		})
	}
	original, found := core.FindEchoOriginal(info, rowString(row, "recu_le"), candidates)
	if !found {
		return nil, nil
	}
	return &original, nil
}

// nil when it cannot be computed: the mode is a comfort of reading, never a failure of the command.
func (d *DB) messageMode(ctx context.Context, row, channelRow map[string]any, opts MessageShowOptions) (*core.SendMode, error) {
	now := d.governanceNow(opts.Now)
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return nil, err
	}
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return nil, err
	}
	var channelID *int64
	var channelType *string
	if channelRow != nil {
		id := mustInt(channelRow, "id")
		channelID = &id
		ctype := rowString(channelRow, "type")
		channelType = &ctype
	}
	var topicID *int64
	if rowString(row, "sujet_source") == "explicite" { //nolint:misspell // stored topic source, shared with Python
		topicID = intPtr(row, "sujet_id")
	}
	interlocutors := []core.SendInterlocutor{}
	if authorID, ok := mapInt(row, "auteur_personne_id"); ok && authorID != 0 {
		groups := []int64{}
		err := d.readConn(ctx, func(c *sql.Conn) error {
			rows, qerr := rowMap(ctx, c,
				"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", authorID)
			if qerr != nil {
				return qerr
			}
			for _, group := range rows {
				if gid, ok := mapInt(group, "groupe_id"); ok {
					groups = append(groups, gid)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		interlocutors = append(interlocutors, core.SendInterlocutor{PersonID: &authorID, Groups: groups})
	}
	sendCtx := core.SendContext{ChannelID: channelID, ChannelType: channelType, TopicID: topicID, Interlocutors: interlocutors}
	mode := core.ResolveSendMode(rules, sendCtx, defMark)
	if mode.Send == core.SendAuto && channelType != nil && *channelType != core.ChannelNotes && *channelType != core.ChannelAgenda {
		if mode.WithoutTopic {
			mode = core.OnOwnerAgreement(mode, core.AutoObstacleNoTopic, nil)
		} else {
			mode.Explanation = append(mode.Explanation, core.AutoConditionsNote)
		}
	}
	return &mode, nil
}

type MessageSearchHit struct {
	MessageSummaryLine
	Excerpt string `json:"excerpt"`
}

type MessageSearchResult struct {
	Query   string             `json:"query"`
	Results []MessageSearchHit `json:"results"`
}

// A limit of 0 or less reads 10.
func (d *DB) MessageSearch(ctx context.Context, text string, limit int, loc *time.Location) (MessageSearchResult, error) {
	query, err := core.FTSQuery(text)
	if err != nil {
		return MessageSearchResult{}, ErrEmptyMessageSearch
	}
	if limit <= 0 {
		limit = 10
	}
	result := MessageSearchResult{Query: text, Results: []MessageSearchHit{}}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type "+
				"FROM message_fts JOIN message m ON m.id=message_fts.rowid "+
				"LEFT JOIN canal c ON c.id=m.canal_id WHERE message_fts MATCH ? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC LIMIT ?",
			query, limit)
		if err != nil {
			return err
		}
		for _, row := range rows {
			hit := MessageSearchHit{
				MessageSummaryLine: messageSummaryFromRow(row, textPtr(row, "canal_titre"), textPtr(row, "canal_type"), loc),
				Excerpt:            core.MessageSearchExcerpt(rowString(row, "corps_texte"), text),
			}
			result.Results = append(result.Results, hit)
		}
		return nil
	})
	if err != nil {
		return MessageSearchResult{}, fmt.Errorf("search the messages: %w", err)
	}
	return result, nil
}
