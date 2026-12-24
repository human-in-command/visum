// Opening a pre-flight in SQLite — entity resolution, send mode and writes (ported from `trouver_canal`,
// `trouver_sujet`, `_mode`, `_mandat`, `cmd_ouvrir` of `assistant/services_preflight.py`, plus
// `services_qualification.enregistrer_ouverture` and `usages_precedents_contact`). Read helpers stay
// side-effect-free; `InsertPreflightOpen` writes in one transaction and `TracePreflightRules` records
// `rule_shown` separately, never blocking the command.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PreflightChannelFull is a channel row as `preflight open` reads it.
type PreflightChannelFull struct {
	ID        int64
	System    string
	Type      string
	Ref       string
	Title     string
	TitlePtr  *string
	AccountID *int64
	SpaceID   *int64
	Tool      string
	ToolPtr   *string
}

// PreflightMessageRow is a message row as `preflight open` reads it.
type PreflightMessageRow struct {
	ID                int64
	ChannelID         int64
	RefMessage        string
	InternetMessageID string
	AuthorPersonID    *int64
	AuthorMail        string
	Subject           string
	FromOwner         bool
	Sender            *string
	ReceivedAt        string
	Status            string
	TopicID           *int64
	TopicSource       string
	CaseID            *int64
	Raw               map[string]any
}

// PreflightTopicRow is a known topic row as `preflight open` reads it.
type PreflightTopicRow struct {
	ID        int64
	Slug      string
	Label     string
	Perimeter string
}

// PreflightPersonRow is a person row resolved for `preflight open`.
type PreflightPersonRow struct {
	ID      int64
	Slug    string
	Name    string
	Nature  string
	IsOwner bool
}

// FindPreflightChannel resolves a channel by numeric id, exact external ref, or exact title (`trouver_canal`).
func (d *DB) FindPreflightChannel(ctx context.Context, ref string, tr *core.Translator) (*PreflightChannelFull, error) {
	ref = strings.TrimSpace(ref)
	var out *PreflightChannelFull
	err := d.readConn(ctx, func(c *sql.Conn) error {
		if isDigits(ref) {
			id, _ := strconv.ParseInt(ref, 10, 64)
			row, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", id)
			if err != nil {
				return err
			}
			if row != nil {
				out = channelFullFromRow(row)
				return nil
			}
		}
		rows, err := rowMap(ctx, c, "SELECT * FROM canal WHERE ref_externe=?", ref)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			rows, err = rowMap(ctx, c, "SELECT * FROM canal WHERE titre=?", ref)
			if err != nil {
				return err
			}
		}
		if len(rows) == 0 {
			return &core.AppError{Code: "canal_introuvable",
				Reason: tr.M("msg.services_preflight.channel_unknown", core.StringParam("ref", ref))}
		}
		if len(rows) > 1 {
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = strconv.FormatInt(mustInt(r, "id"), 10)
			}
			return &core.AppError{Code: "reference_ambigue",
				Reason: tr.T("msg.services_preflight.channel_ambiguous", core.StringParam("ref", ref),
					core.IntParam("n", int64(len(rows))), core.StringParam("ids", strings.Join(ids, ", ")))}
		}
		out = channelFullFromRow(rows[0])
		return nil
	})
	return out, err
}

func channelFullFromRow(row map[string]any) *PreflightChannelFull {
	return &PreflightChannelFull{
		ID: mustInt(row, "id"), System: rowString(row, "systeme"), Type: rowString(row, "type"),
		Ref: rowString(row, "ref_externe"), Title: rowString(row, "titre"), TitlePtr: textPtr(row, "titre"),
		AccountID: intPtr(row, "compte_id"), SpaceID: intPtr(row, "espace_id"),
		Tool: rowString(row, "outil"), ToolPtr: textPtr(row, "outil"),
	}
}

// PreflightChannelFullOf reads one channel by id, nil when absent.
func (d *DB) PreflightChannelFullOf(ctx context.Context, id int64) (*PreflightChannelFull, error) {
	var out *PreflightChannelFull
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		out = channelFullFromRow(row)
		return nil
	})
	return out, err
}

// FindPreflightMessage loads a message by id (`trouver(con, "message", id, "message")`).
func (d *DB) FindPreflightMessage(ctx context.Context, id int64, tr *core.Translator) (*PreflightMessageRow, error) {
	var out *PreflightMessageRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, readableMessageByIDSQL(), id)
		if err != nil {
			return err
		}
		if row == nil {
			return &core.AppError{Code: "message_introuvable",
				Reason: tr.T("msg.services_memoire.not_found", core.StringParam("nom", "message"), core.IntParam("id", id))}
		}
		out = &PreflightMessageRow{
			ID: mustInt(row, "id"), ChannelID: mustInt(row, "canal_id"), RefMessage: rowString(row, "ref_message"),
			InternetMessageID: rowString(row, "internet_message_id"),
			AuthorPersonID:    intPtr(row, "auteur_personne_id"), AuthorMail: rowString(row, "auteur_mail"),
			Subject: rowString(row, "objet"), FromOwner: mustInt(row, "de_titulaire") != 0,
			Sender: textPtr(row, "emetteur"), ReceivedAt: rowString(row, "recu_le"),
			Status: rowString(row, "statut"), TopicID: intPtr(row, "sujet_id"),
			TopicSource: rowString(row, "sujet_source"), CaseID: intPtr(row, "dossier_id"), Raw: row,
		}
		return nil
	})
	return out, err
}

// FindPreflightTopic resolves a topic by exact slug or case-insensitive caption (`trouver_sujet`).
func (d *DB) FindPreflightTopic(ctx context.Context, ref string) (*PreflightTopicRow, string, error) {
	text := strings.TrimSpace(ref)
	var out *PreflightTopicRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM sujet WHERE slug=?"+d.namedTopic(), text)
		if err != nil {
			return err
		}
		if row == nil {
			row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE lower(libelle)=lower(?)"+d.namedTopic(), text)
			if err != nil {
				return err
			}
		}
		if row != nil {
			out = &PreflightTopicRow{ID: mustInt(row, "id"), Slug: rowString(row, "slug"),
				Label: rowString(row, "libelle"), Perimeter: rowString(row, "perimetre")}
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if out != nil {
		return out, out.Slug, nil
	}
	return nil, text, nil
}

// ResolvePersonExact resolves a person strictly (`resoudre_personne(..., exact=True)`): never accepts a fuzzy score
// below 1.0.
func (d *DB) ResolvePersonExact(ctx context.Context, ref string, tr *core.Translator) (*PreflightPersonRow, error) {
	ref = strings.TrimSpace(ref)
	var out *PreflightPersonRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var row map[string]any
		var err error
		if isDigits(ref) {
			id, _ := strconv.ParseInt(ref, 10, 64)
			row, err = oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", id)
		} else {
			row, err = oneRow(ctx, c, "SELECT * FROM personne WHERE slug=?", ref)
			if err == nil && row == nil {
				row, err = personBySlugOfName(ctx, c, ref)
			}
		}
		if err != nil {
			return err
		}
		if row != nil {
			out = personRowFromMap(row)
			return nil
		}
		if isDigits(ref) || core.NormalizeName(ref) == "" {
			return &core.AppError{Code: "personne_introuvable",
				Reason: tr.M("msg.services_memoire.person_not_found", core.StringParam("ref", ref))}
		}
		return resolvePersonScoredExactOnConn(ctx, c, ref, tr, &out)
	})
	return out, err
}

func resolvePersonScoredExactOnConn(ctx context.Context, c *sql.Conn, ref string, tr *core.Translator,
	out **PreflightPersonRow) error {
	scores, byID, bestScore, _, err := scoredPersons(ctx, c, ref)
	if err != nil {
		return err
	}
	verdict, ids := core.DecideResolution(scores, ResolutionScoreThreshold)
	switch verdict {
	case core.ResolutionUnique:
		id := ids[0]
		if bestScore[id] < 1.0 {
			return &core.AppError{Code: "reference_ambigue",
				Reason: tr.T("msg.services_memoire.fuzzy_write_refused", core.StringParam("ref", ref),
					core.IntParam("id", id), core.StringParam("nom", personNameOf(byID[id])),
					core.StringParam("slug", rowString(byID[id], "slug")))}
		}
		found, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", id)
		if err != nil {
			return err
		}
		if found == nil {
			return &core.AppError{Code: "personne_introuvable",
				Reason: tr.M("msg.services_memoire.person_not_found", core.StringParam("ref", ref))}
		}
		*out = personRowFromMap(found)
		return nil
	case core.ResolutionAmbiguous:
		parts := make([]string, len(ids))
		for i, id := range ids {
			r := byID[id]
			parts[i] = fmt.Sprintf("#%d %s [%s] (%.2f)", id, personNameOf(r), rowString(r, "slug"), bestScore[id])
		}
		return &core.AppError{Code: "reference_ambigue",
			Reason: tr.T("msg.services_memoire.ambiguous_person", core.StringParam("ref", ref),
				core.StringParam("candidats", strings.Join(parts, tr.ListSeparator())))}
	case core.ResolutionNone:
		return &core.AppError{Code: "personne_introuvable",
			Reason: tr.M("msg.services_memoire.person_not_found", core.StringParam("ref", ref))}
	default:
		return &core.AppError{Code: "personne_introuvable",
			Reason: tr.M("msg.services_memoire.person_not_found", core.StringParam("ref", ref))}
	}
}

func personRowFromMap(row map[string]any) *PreflightPersonRow {
	return &PreflightPersonRow{
		ID: mustInt(row, "id"), Slug: rowString(row, "slug"), Name: personNameOf(row),
		Nature: rowString(row, "nature"), IsOwner: mustInt(row, "est_titulaire") != 0,
	}
}

// PreflightModeResult carries the resolved send mode, whether an active mandate allows commitments, and the rendered
// mandate summary for output.
type PreflightModeResult struct {
	Mode              core.SendMode
	CommitmentMandate bool
	MandateValue      core.Value
}

// PreflightModeFor resolves `_mode`, `sr.en_reponse`, `engagement_du_mandat`, and `_mandat` for `preflight open`.
func (d *DB) PreflightModeFor(ctx context.Context, channel PreflightChannelFull, pids []int64, topicID *int64,
	msg *PreflightMessageRow, action string, isMail bool, defaultMark, now string, loc *time.Location,
	tr *core.Translator) (PreflightModeResult, error) {
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return PreflightModeResult{}, err
	}
	filtered := make([]core.SendRule, 0, len(rules))
	for _, r := range rules {
		if (r.SpaceID == nil || channel.SpaceID == nil || *r.SpaceID == *channel.SpaceID) &&
			(r.AccountID == nil || channel.AccountID == nil || *r.AccountID == *channel.AccountID) &&
			(r.Tool == nil || *r.Tool == "" || channel.Tool == "" || *r.Tool == channel.Tool) {
			filtered = append(filtered, r)
		}
	}
	if isMail {
		filtered = core.WithoutMailDefault(filtered)
	}
	var inter, held []core.SendInterlocutor
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if inter, err = interlocutorsOf(ctx, c, pids); err != nil {
			return err
		}
		held, err = d.interlocutorsHeldOnConn(ctx, c, pids)
		return err
	})
	if err != nil {
		return PreflightModeResult{}, err
	}
	topicID = cmp.Or(obeyedTopic(msg), topicID) // the send reads the topic of the message answered, not the declared one
	cid, ctype := channel.ID, channel.Type
	sendCtx := core.SendContext{ChannelID: &cid, ChannelType: &ctype, TopicID: topicID, Interlocutors: inter}
	mode := core.ResolveSendMode(filtered, sendCtx, defaultMark)
	if held != nil {
		sendCtx.Interlocutors = held
		mode = core.HeldByUnseen(mode, core.ResolveSendMode(filtered, sendCtx, defaultMark))
	}
	if isMail || channel.Type == core.ChannelMail {
		mode = core.WithoutMailMark(mode)
	}
	if channel.Type == core.ChannelNotes && mode.Mark != core.MarkMarquee {
		mode.Mark = core.MarkMarquee
		mode.MarkedText = nil
		mode.Explanation = append(mode.Explanation, tr.T("msg.services_preflight.notes_tag_enforced",
			core.StringParam("marque", core.DefaultMarkText)))
	}
	if topicID != nil {
		mode.Explanation = append(mode.Explanation, tr.M("msg.services_preflight.topic_declared_note"))
	}
	if action == core.PreflightActionMessage && mode.Send == core.SendAuto {
		if mode, err = d.applyReplyAutoGuard(ctx, mode, channel, msg); err != nil {
			return PreflightModeResult{}, err
		}
	}
	if isMail && mode.Send == core.SendAuto {
		mode.Send = core.SendProposal
		mode.Explanation = append(mode.Explanation, tr.T("msg.services_preflight.mail_never_auto"))
	}
	var commitMandate bool
	if mode.Send != core.SendNever {
		commitMandate, err = d.ActiveCommitmentMandate(ctx, mode.CommitmentMandateID)
		if err != nil {
			return PreflightModeResult{}, err
		}
	}
	mandateVal := core.NullValue()
	if mode.MandateID != nil {
		if mandateVal, err = d.preflightMandateValue(ctx, *mode.MandateID, loc); err != nil {
			return PreflightModeResult{}, err
		}
	}
	hidden, err := d.HiddenMessageTopic(ctx, msg)
	if err != nil {
		return PreflightModeResult{}, err
	}
	if hidden != nil {
		var onTopic bool
		if mode, onTopic = core.WithoutHiddenTopic(mode, hidden.ID, tr.T("msg.services_preflight.hidden_topic_mode")); onTopic {
			mandateVal = core.NullValue()
		}
	}
	return PreflightModeResult{Mode: mode, CommitmentMandate: commitMandate, MandateValue: mandateVal}, nil
}

// applyReplyAutoGuard mirrors `services_regles.en_reponse`: an automatic mode only sends alone to answer an open
// message from someone else on an allowed topic.
func (d *DB) applyReplyAutoGuard(ctx context.Context, mode core.SendMode, channel PreflightChannelFull,
	msg *PreflightMessageRow) (core.SendMode, error) {
	if msg == nil {
		if obstacle := core.AutoObstacle(mode, channel.Type, nil, false, nil); obstacle != "" {
			return core.OnOwnerAgreement(mode, obstacle, nil), nil
		}
		return mode, nil
	}
	var fromOwner, answeredAfter bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		fromOwner = msg.FromOwner
		if !fromOwner && msg.AuthorPersonID != nil {
			row, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", *msg.AuthorPersonID)
			if err != nil {
				return err
			}
			if row != nil && mustInt(row, "est_titulaire") != 0 {
				fromOwner = true
			}
		}
		row, err := oneRow(ctx, c,
			guardAnsweredAfterSQL,
			channel.ID, msg.ReceivedAt, channel.ID, msg.ReceivedAt)
		if err != nil {
			return err
		}
		answeredAfter = row != nil
		return nil
	})
	if err != nil {
		return mode, err
	}
	autoMsg := &core.MessageForAuto{ID: msg.ID, Status: msg.Status, Sender: msg.Sender, FromOwner: fromOwner}
	declaredTopics := []int64{0}
	if msg.TopicSource == "explicite" && msg.TopicID != nil {
		declaredTopics = []int64{*msg.TopicID}
	}
	if obstacle := core.AutoObstacle(mode, channel.Type, autoMsg, answeredAfter, declaredTopics); obstacle != "" {
		return core.OnOwnerAgreement(mode, obstacle, &msg.ID), nil
	}
	return mode, nil
}

func (d *DB) preflightMandateValue(ctx context.Context, mandateID int64, loc *time.Location) (core.Value, error) {
	val := core.NullValue()
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, titre, engagement, parole_id, expire_le, supervision FROM mandat WHERE id=?", mandateID)
		if err != nil || row == nil {
			return err
		}
		var approval *string
		if pid, ok := mapInt(row, "parole_id"); ok && pid != 0 {
			approval, err = approvalLabel(ctx, c, pid)
			if err != nil {
				return err
			}
		}
		val = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mustInt(row, "id"))},
			core.Field{Key: "titre", Value: nullableText(textPtr(row, "titre"))},
			core.Field{Key: "engagement", Value: core.BoolValue(mustInt(row, "engagement") != 0)},
			core.Field{Key: "expire_paris", Value: nullableText(localPtr(rowString(row, "expire_le"), loc))},
			core.Field{Key: "parole", Value: nullableText(approval)},
			core.Field{Key: "supervision", Value: nullableText(textPtr(row, "supervision"))},
		))
		return nil
	})
	return val, err
}

// PreflightOpenInsert is the row written by `preflight open`, plus any deferred qualification debts.
type PreflightOpenInsert struct {
	Now                string
	ExpiresAt          string
	Action             string
	ChannelID          int64
	AccountID          *int64
	SpaceID            *int64
	RecipientsJSON     string
	TopicID            *int64
	TopicText          string
	Commitment         string
	MessageID          *int64
	EventID            *int64
	ContextJSON        string
	ModeJSON           string
	By                 string
	MailOperation      *string
	MailRecipientsJSON *string
	Attachments        *string
	Deferred           []core.DeferredQualification
}

// InsertPreflightOpen expires stale pre-flights, inserts the new `preflight` row (and any `--qualify-later` debts) in
// one transaction, and returns warnings for contacts previously deferred.
func (d *DB) InsertPreflightOpen(ctx context.Context, in PreflightOpenInsert, tr *core.Translator) (int64, []string, error) {
	var pid int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='expire' WHERE etat IN ('ouvert','confirme') AND expire_le<=?", in.Now); err != nil {
			return err
		}
		fields := []Field{
			{Name: "expire_le", Value: in.ExpiresAt}, {Name: "action", Value: in.Action},
			{Name: "canal_id", Value: in.ChannelID}, {Name: "compte_id", Value: nullInt64Ptr(in.AccountID)},
			{Name: "espace_id", Value: nullInt64Ptr(in.SpaceID)}, {Name: "destinataires", Value: in.RecipientsJSON},
			{Name: "sujet_id", Value: nullInt64Ptr(in.TopicID)}, {Name: "sujet_texte", Value: in.TopicText},
			{Name: "engagement", Value: in.Commitment}, {Name: "message_id", Value: nullInt64Ptr(in.MessageID)},
			{Name: "evenement_id", Value: nullInt64Ptr(in.EventID)}, {Name: "contexte", Value: in.ContextJSON},
			{Name: "mode", Value: in.ModeJSON}, {Name: "etat", Value: core.PreflightStateOpen},
			{Name: "par", Value: in.By}, {Name: "cree_le", Value: in.Now},
		}
		if in.MailOperation != nil {
			fields = append(fields, Field{Name: "mail_operation", Value: *in.MailOperation})
		}
		if in.MailRecipientsJSON != nil {
			fields = append(fields, Field{Name: "destinataires_mail", Value: *in.MailRecipientsJSON})
		}
		if in.Attachments != nil {
			fields = append(fields, Field{Name: "pieces_jointes", Value: *in.Attachments})
		}
		var err error
		if pid, err = d.insertOnConn(ctx, c, "preflight", in.By, 0, false, fields...); err != nil {
			return err
		}
		for _, debt := range in.Deferred {
			if _, err = d.insertOnConn(ctx, c, "qualification_differee", "code", 0, false,
				Field{Name: "type", Value: debt.Kind},
				Field{Name: "personne_id", Value: nullInt64Ptr(debt.PersonID)},
				Field{Name: "identifiant", Value: debt.Identifier},
				Field{Name: "libelle", Value: debt.Label},
				Field{Name: "espace_id", Value: nullInt64Ptr(debt.SpaceID)},
				Field{Name: "preflight_id", Value: pid},
				Field{Name: "envoi_id", Value: nil},
				Field{Name: "cree_le", Value: in.Now},
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return pid, d.deferredWarnings(ctx, in.Deferred, tr), nil
}

func (d *DB) deferredWarnings(ctx context.Context, deferred []core.DeferredQualification, tr *core.Translator) []string {
	var warnings []string
	for _, debt := range deferred {
		if debt.Kind != core.DeferredPerson {
			continue
		}
		n, err := d.previousDeferredUses(ctx, debt.PersonID, debt.Identifier)
		if err != nil || n < 1 {
			continue
		}
		label := debt.Label
		if label == "" {
			label = debt.Identifier
		}
		warnings = append(warnings, tr.M("msg.qualification.already_deferred",
			core.StringParam("nom", label), core.IntParam("n", n)))
	}
	return warnings
}

func (d *DB) previousDeferredUses(ctx context.Context, personID *int64, identifier string) (int64, error) {
	var count int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		count, err = previousDeferredUsesOnConn(ctx, c, personID, identifier)
		return err
	})
	return count, err
}

// previousDeferredUsesOnConn is `usages_precedents_contact`: how many sends already went out to this contact with its
// qualification put off.
func previousDeferredUsesOnConn(ctx context.Context, c *sql.Conn, personID *int64, identifier string) (int64, error) {
	row, err := oneRow(ctx, c, "SELECT COUNT(DISTINCT envoi_id) AS n FROM qualification_differee "+
		"WHERE type='personne' AND envoi_id IS NOT NULL AND (personne_id=? OR lower(identifiant)=lower(?))",
		nullInt64Ptr(personID), identifier)
	if err != nil || row == nil {
		return 0, err
	}
	return mustInt(row, "n"), nil
}

// TracePreflightRules records the `rule_shown` rows for a `preflight open` (`services_brief.tracer` +
// `proposition_du_message`).
func (d *DB) TracePreflightRules(ctx context.Context, trace []ruleTraceEntry, messageID *int64, now string) error {
	if len(trace) == 0 {
		return nil
	}
	var propID *int64
	if messageID != nil {
		if err := d.readConn(ctx, func(c *sql.Conn) error {
			row, err := oneRow(ctx, c, "SELECT id FROM proposition WHERE message_id=? AND action='propose' "+
				"AND etat IN ('ouverte','decidee') ORDER BY id DESC LIMIT 1", *messageID)
			if err == nil && row != nil {
				id := mustInt(row, "id")
				propID = &id
			}
			return err
		}); err != nil {
			return err
		}
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, item := range trace {
			if _, err := c.ExecContext(ctx,
				"INSERT INTO rule_shown (rule_id, moment, proposition_id, cree_le) VALUES (?,?,?,?)",
				item.ruleID, item.moment, nullInt64Ptr(propID), now); err != nil {
				return fmt.Errorf("trace rule_shown #%d: %w", item.ruleID, err)
			}
		}
		return nil
	})
}

func nullInt64Ptr(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}
