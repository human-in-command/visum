// Strictly read-only: nothing is written and no column is added.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const triageReplySQL = "(%s.emetteur IN ('titulaire','assistant','assistant_presume') OR (%s.emetteur IS NULL AND %s.de_titulaire=1))"

const triageMessagesSQL = `SELECT m.*, c.type AS canal_type, c.ref_externe AS canal_ref, c.compte_id AS canal_compte_id, c.systeme AS canal_systeme,
    pe.nature AS auteur_nature, d.etat AS dossier_etat,
    s.par AS statut_par, s.raison AS statut_raison, s.le AS statut_le
    FROM message m
    LEFT JOIN canal c ON c.id=m.canal_id
    LEFT JOIN personne pe ON pe.id=m.auteur_personne_id
    LEFT JOIN dossier d ON d.id=m.dossier_id
    LEFT JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 WHERE s2.message_id=m.id
                                        ORDER BY s2.le DESC, s2.id DESC LIMIT 1)
    WHERE %s`

const triageKnownSQL = `WITH own AS MATERIALIZED (SELECT r.id, r.canal_id, r.recu_le FROM message r WHERE ` + triageReplyNamed + `),
    rep AS MATERIALIZED (SELECT canal_id, MAX(recu_le) AS der FROM own WHERE canal_id IS NOT NULL GROUP BY canal_id)
    SELECT a.auteur_personne_id AS id FROM rep
      CROSS JOIN canal c ON c.id=rep.canal_id
      CROSS JOIN message a ON a.canal_id=rep.canal_id
      WHERE a.auteur_personne_id IS NOT NULL AND (c.type='chat_1a1' OR a.recu_le < rep.der)
    UNION
    SELECT md.personne_id FROM own r
      CROSS JOIN message_destinataire md ON md.message_id=r.id
      WHERE md.personne_id IS NOT NULL AND md.` + addressedRoles

const triageReplyNamed = "(r.emetteur IN ('titulaire','assistant','assistant_presume') OR (r.emetteur IS NULL AND r.de_titulaire=1))"

const triageLastWrittenSQL = "SELECT canal_id, MAX(recu_le) AS le FROM message r WHERE " + triageReplyNamed + " GROUP BY canal_id"

const triageConversationsSQL = `WITH b AS (SELECT o.canal_id, MIN(o.recu_le) AS d FROM message o WHERE %s GROUP BY o.canal_id)
    SELECT m.id, m.canal_id, m.recu_le, m.emetteur, m.de_titulaire, m.statut, m.auteur_personne_id
    FROM message m JOIN b ON b.canal_id=m.canal_id AND m.recu_le>=b.d`

var OpenMessageStatuses = []string{"nouveau", "a_lire", "a_repondre", "propose"} //nolint:misspell // stored status values, shared with Python

func triageOpenWhere(alias string) string {
	quoted := make([]string, len(OpenMessageStatuses))
	for i, status := range OpenMessageStatuses {
		quoted[i] = "'" + status + "'"
	}
	return alias + ".statut IN (" + strings.Join(quoted, ",") + ")"
}

func triageOpenUnionSQL(cols string) string {
	parts := make([]string, len(OpenMessageStatuses))
	for i, status := range OpenMessageStatuses {
		parts[i] = "SELECT " + cols + " FROM message WHERE statut='" + status + "'"
	}
	return strings.Join(parts, " UNION ALL ")
}

func triageOpenMessagesQuery(unsealed string) string {
	return "WITH open_ids(id) AS MATERIALIZED (" + triageOpenUnionSQL("id") + ") " +
		`SELECT m.*, c.type AS canal_type, c.ref_externe AS canal_ref, c.compte_id AS canal_compte_id, c.systeme AS canal_systeme,
    pe.nature AS auteur_nature, d.etat AS dossier_etat,
    s.par AS statut_par, s.raison AS statut_raison, s.le AS statut_le
    FROM open_ids
    CROSS JOIN message m ON m.id=open_ids.id
    LEFT JOIN canal c ON c.id=m.canal_id
    LEFT JOIN personne pe ON pe.id=m.auteur_personne_id
    LEFT JOIN dossier d ON d.id=m.dossier_id
    LEFT JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 WHERE s2.message_id=m.id
                                        ORDER BY s2.le DESC, s2.id DESC LIMIT 1)
    WHERE ` + unsealed
}

func triageOpenConversationsQuery() string {
	return "WITH open_msgs AS MATERIALIZED (" + triageOpenUnionSQL("canal_id, recu_le") + "), " +
		"b AS MATERIALIZED (SELECT canal_id, MIN(recu_le) AS d FROM open_msgs GROUP BY canal_id) " +
		"SELECT m.id, m.canal_id, m.recu_le, m.emetteur, m.de_titulaire, m.statut, m.auteur_personne_id " +
		"FROM b CROSS JOIN message m ON m.canal_id=b.canal_id AND m.recu_le>=b.d"
}

type TriageRow struct {
	ID              int64
	ChannelID       *int64
	ChannelType     *string
	ChannelRef      *string
	ChannelAccount  *int64
	ChannelSystem   *string
	AuthorPersonID  *int64
	AuthorName      *string
	AuthorMail      *string
	AuthorNature    *string
	CaseID          *int64
	CaseState       *string
	Status          string
	StatusBy        *string
	StatusReason    *string
	StatusAt        *string
	ReceivedAt      *string
	CreatedAt       *string
	Sender          *string
	FromOwner       bool
	Urgency         string
	Subject         *string
	Body            *string
	TopicID         *int64
	TopicSource     *string
	HasAttachments  bool
	FollowRuleID    *int64
	UrgencyRuleID   *int64
	SourceClass     *string
	FollowUpDue     *string
	MeetingResponse *string
	AccountID       *int64
}

type TriagePair struct {
	Message TriageRow
	State   core.ProcessingState
	Follow  core.FollowExplanation
	Mail    *core.FollowMailWhy // nil when none
}

// A nil ParticipationDays reads the `group_active_days` setting from the base.
type TriageOptions struct {
	ParticipationDays *int
}

type TriageWhyEntry struct {
	ID        int64
	State     *string
	Cause     string
	CoveredBy *int64
	Level     string
	HasLevel  bool
	Rule      *core.TriageRuleLabel
	Status    string
	Found     bool
	Follow    core.FollowExplanation
	Mail      *core.FollowMailWhy
}

func triageRowOf(row map[string]any) TriageRow {
	var accountID *int64
	if id, ok := mapInt(row, "compte_id"); ok {
		accountID = &id
	}
	return TriageRow{
		ID: mustInt(row, "id"), ChannelID: intPtr(row, "canal_id"),
		ChannelType: textPtr(row, "canal_type"), ChannelRef: textPtr(row, "canal_ref"),
		ChannelAccount: intPtr(row, "canal_compte_id"), ChannelSystem: textPtr(row, "canal_systeme"),
		AuthorPersonID: intPtr(row, "auteur_personne_id"), AuthorName: textPtr(row, "auteur_nom"),
		AuthorMail: textPtr(row, "auteur_mail"), AuthorNature: textPtr(row, "auteur_nature"),
		CaseID: intPtr(row, "dossier_id"), CaseState: textPtr(row, "dossier_etat"),
		Status: rowString(row, "statut"), StatusBy: textPtr(row, "statut_par"),
		StatusReason: textPtr(row, "statut_raison"), StatusAt: textPtr(row, "statut_le"),
		ReceivedAt: textPtr(row, "recu_le"), CreatedAt: textPtr(row, "cree_le"),
		Sender: textPtr(row, "emetteur"), FromOwner: mustInt(row, "de_titulaire") != 0,
		Urgency: rowString(row, "urgence"), Subject: textPtr(row, "objet"), Body: textPtr(row, "corps_texte"),
		TopicID: intPtr(row, "sujet_id"), TopicSource: textPtr(row, "sujet_source"),
		HasAttachments: mustInt(row, "a_pieces") != 0, FollowRuleID: intPtr(row, "regle_suivi_id"),
		UrgencyRuleID: intPtr(row, "regle_urgence_id"), SourceClass: textPtr(row, "source_class"),
		FollowUpDue: textPtr(row, "echeance_relance"), MeetingResponse: textPtr(row, "meeting_response"),
		AccountID: accountID,
	}
}

func (d *DB) triageParticipationDays(ctx context.Context, opts TriageOptions) (int, error) {
	if opts.ParticipationDays != nil {
		return *opts.ParticipationDays, nil
	}
	rows, err := d.SettingRows(ctx, core.SettingPrefix)
	if err != nil {
		return 0, err
	}
	days, err := core.SettingInt(core.SettingsFromKeys(rows), "group_active_days")
	if err == nil {
		return days, nil
	}
	return core.DefaultFollowParticipationDays, nil
}

func (d *DB) TriageList(ctx context.Context, opts TriageOptions) ([]TriagePair, error) {
	return d.triageList(ctx, opts, &knownPeople{})
}

func (d *DB) triageList(ctx context.Context, opts TriageOptions, people *knownPeople) ([]TriagePair, error) {
	return d.triageRead(ctx, opts, triageOpenWhere("m"), triageOpenWhere("o"), people)
}

func (d *DB) TriageWhy(ctx context.Context, ids []int64, opts TriageOptions) ([]TriageWhyEntry, error) {
	quoted := make([]string, 0, len(ids))
	for _, id := range ids {
		quoted = append(quoted, fmt.Sprintf("%d", id))
	}
	inList := "0"
	if len(ids) > 0 {
		inList = "m.id IN (" + strings.Join(quoted, ",") + ")"
	}
	inConv := "0"
	if len(ids) > 0 {
		inConv = "o.id IN (" + strings.Join(quoted, ",") + ")"
	}
	pairs, err := d.triageRead(ctx, opts, inList, "("+inConv+" AND "+triageOpenWhere("o")+")", &knownPeople{})
	if err != nil {
		return nil, err
	}
	byID := map[int64]TriagePair{}
	for _, pair := range pairs {
		byID[pair.Message.ID] = pair
	}
	out := make([]TriageWhyEntry, 0, len(ids))
	for _, id := range ids {
		pair, found := byID[id]
		if !found {
			out = append(out, TriageWhyEntry{ID: id, Cause: "not_found"})
			continue
		}
		entry := TriageWhyEntry{
			ID: id, Cause: pair.State.Cause, CoveredBy: pair.State.CoveredBy,
			Level: pair.State.Level, HasLevel: pair.State.HasLevel, Rule: pair.State.Rule,
			Status: pair.Message.Status, Found: true, Follow: pair.Follow, Mail: pair.Mail,
		}
		if pair.State.State != "" {
			state := pair.State.State
			entry.State = &state
		}
		out = append(out, entry)
	}
	return out, nil
}

func (d *DB) triageRead(ctx context.Context, opts TriageOptions, filterRows, filterConv string,
	people *knownPeople) ([]TriagePair, error) {
	days, err := d.triageParticipationDays(ctx, opts)
	if err != nil {
		return nil, err
	}
	var pairs []TriagePair
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		pairs, rerr = triageReadOnConn(ctx, c, d.keyCaller.ID, days, filterRows, filterConv, people)
		return rerr
	})
	if err != nil {
		return nil, fmt.Errorf("read the triage list: %w", err)
	}
	return pairs, nil
}

func triageReadOnConn(ctx context.Context, c *sql.Conn, keyID int64, days int, filterRows, filterConv string,
	people *knownPeople) ([]TriagePair, error) {
	query := fmt.Sprintf(triageMessagesSQL, "("+filterRows+") AND "+unsealedMessageCondition("m"))
	if filterRows == triageOpenWhere("m") {
		query = triageOpenMessagesQuery(unsealedMessageCondition("m"))
	}
	rows, err := rowMap(ctx, c, query)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []TriagePair{}, nil
	}
	common, err := triageCommonForRows(ctx, c, keyID, people, rows)
	if err != nil {
		return nil, err
	}
	conversations, err := triageConversations(ctx, c, filterConv)
	if err != nil {
		return nil, err
	}
	mails := make([]int64, 0)
	for _, row := range rows {
		if rowString(row, "canal_type") == "conversation_mail" { //nolint:misspell // stored channel type, shared with Python
			mails = append(mails, mustInt(row, "id"))
		}
	}
	recipients, err := triageRecipients(ctx, c, mails)
	if err != nil {
		return nil, err
	}
	terminals := make([]int64, 0)
	for _, row := range rows {
		if containsString(core.TerminalMessageStatuses, rowString(row, "statut")) {
			terminals = append(terminals, mustInt(row, "id"))
		}
	}
	modes, modesByMessage, reactions, err := triageSendContext(ctx, c, terminals)
	if err != nil {
		return nil, err
	}
	echoes, err := triageEchoes(ctx, c, rows)
	if err != nil {
		return nil, err
	}
	facts, err := triageFollowFacts(ctx, c, rows, common, recipients)
	if err != nil {
		return nil, err
	}
	var pairs []TriagePair
	if err := triagePairs(rows, common, conversations, recipients, modes, modesByMessage, reactions, echoes, facts, days, &pairs); err != nil {
		return nil, err
	}
	if pairs == nil {
		pairs = []TriagePair{}
	}
	return pairs, nil
}

func triageConversations(ctx context.Context, c *sql.Conn, filter string) (map[int64][]core.TriageMessage, error) {
	query := fmt.Sprintf(triageConversationsSQL, filter)
	if filter == triageOpenWhere("o") {
		query = triageOpenConversationsQuery()
	}
	rows, err := rowMap(ctx, c, query)
	if err != nil {
		return nil, err
	}
	out := map[int64][]core.TriageMessage{}
	for _, row := range rows {
		channelID := mustInt(row, "canal_id")
		msg := core.TriageMessage{
			ID: mustInt(row, "id"), Status: rowString(row, "statut"),
			ReceivedAt: rowString(row, "recu_le"), FromOwner: mustInt(row, "de_titulaire") != 0,
			AuthorPersonID: intPtr(row, "auteur_personne_id"),
		}
		if sender := textPtr(row, "emetteur"); sender != nil {
			msg.Sender = *sender
			msg.HasSender = true
		}
		out[channelID] = append(out[channelID], msg)
	}
	return out, nil
}

func triageRecipients(ctx context.Context, c *sql.Conn, mails []int64) (map[int64][]core.MessageRecipient, error) {
	out := map[int64][]core.MessageRecipient{}
	if len(mails) == 0 {
		return out, nil
	}
	args := make([]any, len(mails))
	for i, id := range mails {
		args[i] = id
	}
	rows, err := rowMap(ctx, c,
		"SELECT message_id, mail, role FROM message_destinataire WHERE message_id IN ("+placeHolders(len(mails))+")", args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		id := mustInt(row, "message_id")
		out[id] = append(out[id], core.MessageRecipient{Mail: rowString(row, "mail"), Role: rowString(row, "role")})
	}
	return out, nil
}

func triageSendContext(ctx context.Context, c *sql.Conn, terminals []int64) (map[int64]string, map[int64]string, map[int64]bool, error) {
	modes := map[int64]string{}
	modesByMessage := map[int64]string{}
	reactions := map[int64]bool{}
	if len(terminals) == 0 {
		return modes, modesByMessage, reactions, nil
	}
	rows, err := rowMap(ctx, c, "SELECT id, message_id, mode FROM envoi WHERE simule=0 ORDER BY id")
	if err != nil {
		return nil, nil, nil, err
	}
	for _, row := range rows {
		modes[mustInt(row, "id")] = rowString(row, "mode")
		if messageID, ok := mapInt(row, "message_id"); ok {
			modesByMessage[messageID] = rowString(row, "mode")
		}
	}
	args := make([]any, len(terminals))
	for i, id := range terminals {
		args[i] = id
	}
	reactionRows, err := rowMap(ctx, c,
		"SELECT DISTINCT message_id FROM message_reaction WHERE emetteur='titulaire' AND retiree_le IS NULL "+
			"AND message_id IN ("+placeHolders(len(terminals))+")", args...)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, row := range reactionRows {
		reactions[mustInt(row, "message_id")] = true
	}
	return modes, modesByMessage, reactions, nil
}

func triageEchoes(ctx context.Context, c *sql.Conn, rows []map[string]any) (map[int64]int64, error) {
	out := map[int64]int64{}
	for _, row := range rows {
		if rowString(row, "canal_type") != "conversation_mail" { //nolint:misspell // stored channel type, shared with Python
			continue
		}
		info, ok := core.DetectEcho(core.EchoMessage{
			AuthorMail: rowString(row, "auteur_mail"), Subject: rowString(row, "objet"),
			AuthorName: rowString(row, "auteur_nom"), Body: rowString(row, "corps_texte"),
		})
		received := rowString(row, "recu_le")
		if !ok || received == "" {
			continue
		}
		types := core.EchoChatChannelTypes[info.Platform]
		if len(types) == 0 {
			continue
		}
		from, to, err := core.EchoWindow(received)
		if err != nil {
			return nil, fmt.Errorf("read the echo window of message %d: %w", mustInt(row, "id"), err)
		}
		args := make([]any, 0, len(types)+2)
		for _, channelType := range types {
			args = append(args, channelType)
		}
		args = append(args, from, to)
		candidates, err := rowMap(ctx, c,
			"SELECT m.id, m.corps_texte, m.recu_le, m.auteur_nom, c.type AS canal_type FROM message m "+
				"JOIN canal c ON c.id=m.canal_id WHERE c.type IN ("+placeHolders(len(types))+") AND m.recu_le BETWEEN ? AND ? AND "+unsealedMessageCondition("m"),
			args...)
		if err != nil {
			return nil, err
		}
		list := make([]core.EchoCandidate, 0, len(candidates))
		for _, candidate := range candidates {
			list = append(list, core.EchoCandidate{
				ID: mustInt(candidate, "id"), ChannelType: rowString(candidate, "canal_type"),
				ReceivedAt: rowString(candidate, "recu_le"), AuthorName: rowString(candidate, "auteur_nom"),
				Body: rowString(candidate, "corps_texte"),
			})
		}
		if original, found := core.FindEchoOriginal(info, received, list); found {
			out[mustInt(row, "id")] = original
		}
	}
	return out, nil
}

// Reads the social-network flag from the connector catalog for the given system.
func socialNetworkOf(system string) bool { return core.IsSocialNetwork(system) }

func triagePairs(rows []map[string]any, common triageCommonContext,
	conversations map[int64][]core.TriageMessage, recipients map[int64][]core.MessageRecipient,
	modes, modesByMessage map[int64]string, reactions map[int64]bool, echoes map[int64]int64,
	facts map[int64]core.FollowStoredFacts, days int, pairs *[]TriagePair) error {
	out := make([]TriagePair, 0, len(rows))
	for _, row := range rows {
		triageRow := triageRowOf(row)
		ownerRole := ""
		if textValue(triageRow.ChannelType) == "conversation_mail" { //nolint:misspell // stored channel type, shared with Python
			ownerRole = core.RecipientRole(recipients[triageRow.ID], common.ownerMail)
		}
		msg := triageMessageOf(triageRow, ownerRole)
		features := core.FollowMessageFeatures{
			AuthorPersonID: triageRow.AuthorPersonID, ChannelID: triageRow.ChannelID,
			AuthorMail: textValue(triageRow.AuthorMail), ChannelType: textValue(triageRow.ChannelType),
			ExternalRef: textValue(triageRow.ChannelRef), TopicID: triageRow.TopicID,
			AccountID: triageRow.AccountID, SourceClass: textValue(triageRow.SourceClass),
			SocialNetwork: socialNetworkOf(textValue(triageRow.ChannelSystem)),
		}
		if features.AccountID == nil {
			features.AccountID = triageRow.ChannelAccount
		}
		features = features.WithStoredFacts(facts[triageRow.ID])
		var channelID int64
		if triageRow.ChannelID != nil {
			channelID = *triageRow.ChannelID
		}
		participates := core.FollowOwnerParticipates(common.lastWritten[channelID], msg.ReceivedAt, days)
		resolution, features, rules, own := resolveForReader(common, features, participates)
		var ruleLabel, urgencyRule *core.TriageRuleLabel
		if resolution.Rule != nil {
			label := resolution.Rule.Label()
			ruleLabel = &label
		}
		if triageRow.FollowRuleID != nil {
			if rule, ok := common.rulesByID[*triageRow.FollowRuleID]; ok {
				label := rule.Label()
				urgencyRule = &label
			}
		}
		if own && !msg.FromOwner {
			msg.Urgency, urgencyRule = core.FollowResolutionUrgency(resolution), ruleLabel
		} else {
			msg.Urgency = core.UrgencyActive(msg, resolution.Level, common.rules)
		}
		triageRow.Urgency = msg.Urgency
		var echoOf *int64
		if original, ok := echoes[triageRow.ID]; ok {
			echoOf = &original
		}
		ctx := core.TriageContext{
			ChannelType: textValue(triageRow.ChannelType), Known: common.known,
			OwnerParticipates: participates,
			Level:             resolution.Level, Rule: ruleLabel, UrgencyRule: urgencyRule,
			LevelIsDefault: resolution.Rule != nil && resolution.Rule.IsDefault(),
			AnswerFromBeforeDefaults: common.defaultsSince != "" &&
				textValue(triageRow.CreatedAt) <= common.defaultsSince,
			SourceClass:   textValue(triageRow.SourceClass),
			SocialNetwork: socialNetworkOf(textValue(triageRow.ChannelSystem)),
			SendModes:     modes, SendModesByMessage: modesByMessage,
			OwnerReacted: reactions[triageRow.ID], EchoOf: echoOf,
		}
		state := core.ProcessingStateOf(msg, conversations[channelID], ctx)
		out = append(out, TriagePair{Message: triageRow, State: state, Mail: core.ExplainFollowMail(rules, features),
			Follow: core.ExplainFollowRules(core.RulesThatExplain(rules, msg, ctx.ChannelType), features, "")})
	}
	*pairs = out
	return nil
}
