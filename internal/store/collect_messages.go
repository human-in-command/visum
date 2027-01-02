//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The reason returned carries no message content. A channel absent from the batch does not skip the message:
// it is created on demand.
func messageSkipReason(m core.SourceMessage, rejectedChannels map[string]bool) string {
	if problem := core.ValidateIngestMessage(m); problem != "" {
		return problem
	}
	if rejectedChannels[m.ChannelRef] {
		return "channel rejected"
	}
	return ""
}

// One SAVEPOINT per message: a failure never aborts the batch nor leaks message content into warnings.
// A savepoint or context error aborts the whole batch.
func (b *ingestBatch) ingestMessages(ctx context.Context, c *sql.Conn,
	messages []core.SourceMessage, channelMap map[string]*core.SourceChannel,
	rejectedChannels map[string]bool, res *IngestResult) error {
	sorted := make([]core.SourceMessage, len(messages))
	copy(sorted, messages)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].ReceivedAt < sorted[j].ReceivedAt
	})
	for _, m := range sorted {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %w", errIngestAborted, err)
		}
		if reason := messageSkipReason(m, rejectedChannels); reason != "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("message skipped: %s", reason))
			res.FailedChannels = appendUniqueString(res.FailedChannels, m.ChannelRef)
			res.FailedMails = appendUniqueString(res.FailedMails, m.Ref)
			continue
		}
		var tmpWakeups []core.WakeupMessage
		var tmpCounts IngestCounts
		err := b.underSavepoint(ctx, c, "msg", func() error {
			cid, ctype, err := b.ensureChannel(ctx, c, m.ChannelRef, channelMap[m.ChannelRef])
			if err != nil {
				return err
			}
			seeding := b.initialSections[core.SectionForChannelType(ctype)]
			return b.ingestMessage(ctx, c, m, cid, ctype, seeding, &tmpWakeups, &tmpCounts)
		})
		if err != nil {
			if isFatalIngestError(ctx, err) {
				return err
			}
			res.Warnings = append(res.Warnings, b.tr.T("msg.collecte.message_skipped",
				core.StringParam("erreur", "store error"),
				core.StringParam("ref", m.Ref)))
			res.FailedChannels = appendUniqueString(res.FailedChannels, m.ChannelRef)
			res.FailedMails = appendUniqueString(res.FailedMails, m.Ref)
			continue
		}
		res.Messages = append(res.Messages, tmpWakeups...)
		addIngestCounts(&res.Counts, tmpCounts)
	}
	return nil
}

func addIngestCounts(dst *IngestCounts, add IngestCounts) {
	dst.Inserted += add.Inserted
	dst.AlreadyKnown += add.AlreadyKnown
	dst.Moved += add.Moved
	dst.Seeded += add.Seeded
	dst.FromOwner += add.FromOwner
}

func (b *ingestBatch) ingestMessage(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, channelType string, seeding bool,
	wakeups *[]core.WakeupMessage, counts *IngestCounts) error {
	// before anything else: neither insertion, nor edit, nor wake-up for a sealed message
	if drop, err := b.sealedMessage(ctx, c, m, channelID, channelType); err != nil || drop {
		return err
	}
	known, err := oneRow(ctx, c, "SELECT id, edited_at, objet, corps_texte FROM message WHERE ref_message=?", m.Ref)
	if err != nil {
		return err
	}
	if known != nil {
		return b.refreshKnownMessage(ctx, c, m, known, counts)
	}
	if moved, err := b.ingestMovedMail(ctx, c, m, channelID, counts); err != nil || moved {
		return err
	}
	title, err := b.channelTitleFor(ctx, c, channelID)
	if err != nil {
		return err
	}
	sender := core.DecideMessageSender(m, b.sentRefs, "", b.writeJournal, title)
	if m.FromOwner && m.InternetMessageID != "" {
		sent, err := oneRow(ctx, c, "SELECT 1 AS hit FROM envoi e JOIN canal c ON c.compte_id IS e.compte_id "+
			"WHERE c.id=? AND e.internet_message_id=?", channelID, m.InternetMessageID)
		if err != nil {
			return err
		}
		if sent != nil {
			sender = core.SenderAgent
		}
	}
	notes := channelType == core.ChannelNotes
	fromOwner, authorName := b.messageAuthorship(m, notes)
	pid, created, nature, err := b.resolveMessageAuthor(ctx, c, m, channelID, fromOwner, notes)
	if err != nil {
		return err
	}
	att, err := b.channelAttachmentFor(ctx, c, channelID)
	if err != nil {
		return err
	}
	closeReason := b.messageCloseReason(notes, fromOwner, seeding)
	meetingResp := core.StoredMeetingResponse(m.MeetingResponse)
	bare := core.IsBareMeetingResponse(core.TriageMessage{MeetingResponse: meetingResp, Body: m.Body})
	urgency, followRuleID, followUpDue, followRes, hasLevel, err := b.evaluateIncoming(
		ctx, c, m, channelID, channelType, pid, created, nature, att, closeReason, notes, bare)
	if err != nil {
		return err
	}
	mid, err := b.insertMessageRecords(ctx, c, m, channelID, channelType, authorName, pid, fromOwner,
		sender, att, urgency, followRuleID, followUpDue, meetingResp)
	if err != nil {
		return err
	}
	counts.Inserted++
	return b.routeInsertedMessage(ctx, c, m, insertedMessage{
		id: mid, channelID: channelID, channelType: channelType,
		pid: pid, created: created, nature: nature, sender: sender, urgency: urgency,
		att: att, followRes: followRes, hasLevel: hasLevel,
		fromOwner: fromOwner, notes: notes, seeding: seeding, bare: bare, closeReason: closeReason,
	}, wakeups, counts)
}

func (b *ingestBatch) resolveMessageAuthor(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, fromOwner, notes bool) (*int64, bool, string, error) {
	if fromOwner {
		pid, err := b.ownerID(ctx, c)
		return pid, false, core.NatureHuman, err
	}
	if notes {
		return nil, false, core.NatureHuman, nil
	}
	return b.attachAuthor(ctx, c, authorInput{
		Name: m.Author.Name, Mail: m.Author.Mail, AccountID: m.Author.AccountID,
		AppID: m.AuthorAppID, Phone: m.Author.Phone, MessagingID: m.Author.MessagingID,
		ChannelID: &channelID, Create: true,
	})
}

func (b *ingestBatch) messageCloseReason(notes, fromOwner, seeding bool) string {
	var reason string
	if notes {
		switch {
		case seeding:
			reason = b.tr.T("msg.collecte.reason_seeding")
		case !fromOwner:
			reason = b.tr.T("msg.collecte.reason_assistant_notes")
		}
	} else {
		switch {
		case fromOwner:
			reason = b.tr.T("msg.collecte.reason_owner_message")
		case seeding:
			reason = b.tr.T("msg.collecte.reason_seeding")
		}
	}
	if seeding && b.seedReason != "" {
		reason = b.seedReason
	}
	return reason
}

func (b *ingestBatch) evaluateIncoming(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, channelType string, pid *int64, created bool, nature string,
	att channelAttachment, closeReason string, notes, bare bool) (
	string, *int64, string, core.FollowResolution, bool, error) {
	if closeReason != "" || notes || bare {
		return "aucune", nil, "", core.FollowResolution{}, false, nil
	}
	res, err := b.resolveIncomingFollow(ctx, c, m, channelID, channelType, pid, created, nature, att.topicID)
	if err != nil {
		return "", nil, "", core.FollowResolution{}, false, err
	}
	urgency := core.FollowResolutionUrgency(res)
	ruleID := core.FollowRuleIDOfResolution(res)
	due := ""
	if att.caseID != nil {
		caseRow, err := oneRow(ctx, c, "SELECT etat, ne_jamais_relancer FROM main.dossier WHERE id=?", *att.caseID)
		if err != nil {
			return "", nil, "", core.FollowResolution{}, false, err
		}
		if caseRow != nil {
			due, err = core.FollowUpDue(core.FollowUpMessage{
				Status:     "nouveau",
				ReceivedAt: m.ReceivedAt,
				NeverChase: mustInt(caseRow, "ne_jamais_relancer") != 0,
				CaseState:  rowString(caseRow, "etat"),
			}, b.now, b.replyLateDays, b.loc, b.workingDays)
			if err != nil {
				return "", nil, "", core.FollowResolution{}, false, err
			}
		}
	}
	return urgency, ruleID, due, res, true, nil
}

func (b *ingestBatch) resolveIncomingFollow(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, channelType string, pid *int64, created bool, nature string,
	topicID *int64) (core.FollowResolution, error) {
	meta, err := b.followChannelMetaFor(ctx, c, channelID)
	if err != nil {
		return core.FollowResolution{}, err
	}
	lastWrite := ""
	if containsString(core.GroupChannelTypes, channelType) {
		row, err := oneRow(ctx, c,
			"SELECT MAX(recu_le) AS le FROM message r WHERE canal_id=? AND "+triageReplyNamed, channelID)
		if err != nil {
			return core.FollowResolution{}, err
		}
		if row != nil {
			lastWrite = rowString(row, "le")
		}
	}
	known := false
	if pid != nil && !created {
		var kerr error
		known, kerr = b.isPersonKnown(ctx, c, *pid)
		if kerr != nil {
			return core.FollowResolution{}, kerr
		}
	}
	accountID := b.accountID
	if accountID == nil {
		accountID = meta.accountID
	}
	cid := channelID
	replyToID, err := repliedMessage(ctx, c, m)
	if err != nil {
		return core.FollowResolution{}, err
	}
	facts, err := b.followFactsOfIncoming(ctx, c, core.FollowMessageFeatures{
		AuthorPersonID: pid, ChannelID: &cid, ChannelType: channelType,
	}, followMessage{
		ReceivedAt: m.ReceivedAt, Recipients: toMessageRecipients(m.Recipients), OwnerAddresses: b.ownerAddresses,
		ReplyToID: replyToID, HasAttachments: &m.HasAttachments, MentionsOwner: m.MentionsOwner, Mail: m.MailFacts,
	}, created)
	if err != nil {
		return core.FollowResolution{}, err
	}
	b.incomingFacts = core.IncomingFollowInput{
		Stored:             facts,
		AuthorPersonID:     pid,
		AuthorName:         m.Author.Name,
		AuthorMail:         m.Author.Mail,
		AuthorNature:       nature,
		Known:              known,
		ChannelID:          &cid,
		ChannelType:        channelType,
		ChannelExternalRef: meta.ref,
		TopicID:            topicID,
		AccountID:          accountID,
		SourceClass:        m.SourceClass,
		SocialNetwork:      b.socialNetwork,
		Recipients:         toMessageRecipients(m.Recipients),
		OwnerAddresses:     b.ownerAddresses,
		LastOwnerWriteISO:  lastWrite,
		ReceivedAt:         m.ReceivedAt,
		GroupActiveDays:    b.groupActiveDays,
		MeetingAnswer:      isBareMeetingAnswer(m, channelType),
	}
	return core.ResolveIncomingFollow(b.followRules, b.incomingFacts), nil
}

func (b *ingestBatch) insertMessageRecords(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, channelType, authorName string, pid *int64, fromOwner bool, sender string,
	att channelAttachment, urgency string, followRuleID *int64, followUpDue, meetingResp string) (int64, error) {
	replyToID, err := repliedMessage(ctx, c, m)
	if err != nil {
		return 0, err
	}
	topicSource := ""
	if att.topicID != nil {
		topicSource = "herite"
	}
	mid, err := b.db.insertOnConn(ctx, c, "message", "code", 0, false,
		Field{Name: "canal_id", Value: channelID},
		Field{Name: "ref_message", Value: m.Ref},
		Field{Name: "ref_conversation", Value: nullString(m.ConversationRef)},
		Field{Name: "internet_message_id", Value: nullString(m.InternetMessageID)},
		Field{Name: "repond_a_id", Value: int64PtrOrNil(replyToID)},
		Field{Name: "auteur_personne_id", Value: int64PtrOrNil(pid)},
		Field{Name: "auteur_nom", Value: nullString(authorName)},
		Field{Name: "auteur_mail", Value: nullString(m.Author.Mail)},
		Field{Name: "de_titulaire", Value: boolToInt(fromOwner)},
		Field{Name: "emetteur", Value: sender},
		Field{Name: "recu_le", Value: m.ReceivedAt},
		Field{Name: "objet", Value: nullString(m.Subject)},
		Field{Name: "corps_texte", Value: nullString(m.Body)},
		Field{Name: "edited_at", Value: nullString(m.EditedAt)},
		Field{Name: "a_pieces", Value: boolToInt(m.HasAttachments)},
		Field{Name: "mentionne_titulaire", Value: boolPtrOrNil(m.MentionsOwner)},
		Field{Name: "sujet_id", Value: int64PtrOrNil(att.topicID)},
		Field{Name: "dossier_id", Value: int64PtrOrNil(att.caseID)},
		Field{Name: "sujet_source", Value: nullString(topicSource)},
		Field{Name: "urgence", Value: urgency},
		Field{Name: "regle_suivi_id", Value: int64PtrOrNil(followRuleID)},
		Field{Name: "statut", Value: "nouveau"},
		Field{Name: "echeance_relance", Value: nullString(followUpDue)},
		Field{Name: "passe_id", Value: int64PtrOrNil(b.passID)},
		Field{Name: "source_class", Value: nullString(core.StoredSourceClass(m.SourceClass))},
		Field{Name: "meeting_response", Value: nullString(meetingResp)},
	)
	if err != nil {
		return 0, err
	}
	if err := b.db.AddStateOnConn(ctx, c, "message_statut", mid, "nouveau", "code", "collecte", 0, b.now); err != nil {
		return 0, err
	}
	if err := b.insertAttachments(ctx, c, mid, m); err != nil {
		return 0, err
	}
	if _, err := linkOnConn(ctx, c, "message", mid, b.system, "message_id", m.Ref, ""); err != nil {
		return 0, err
	}
	if m.Read != nil {
		if err := setUniqueLinkOnConn(ctx, c, "message", mid, b.system, "lu_source", boolOneZero(*m.Read)); err != nil {
			return 0, err
		}
	}
	if len(m.Recipients) > 0 {
		createUnknown := fromOwner && channelType == core.ChannelMail
		added, rerr := b.ingestRecipients(ctx, c, mid, m.Recipients, createUnknown, channelID)
		if rerr != nil {
			return 0, rerr
		}
		b.recipients += added
	}
	if err := b.recordMailFacts(ctx, c, mid, m.MailFacts); err != nil {
		return 0, err
	}
	createUnknown := fromOwner && channelType == core.ChannelMail
	if err := b.ingestMailAddresses(ctx, c, mid, m.MailFacts, createUnknown, channelID); err != nil {
		return 0, err
	}
	if err := b.updateKnownCacheAfterInsert(ctx, c, channelID, channelType, pid, fromOwner, sender, m.ReceivedAt); err != nil {
		return 0, err
	}
	return mid, nil
}

func (b *ingestBatch) insertAttachments(ctx context.Context, c *sql.Conn, mid int64, m core.SourceMessage) error {
	for _, p := range m.Attachments {
		if _, err := b.db.insertOnConn(ctx, c, "piece", "code", 0, false,
			Field{Name: "message_id", Value: mid},
			Field{Name: "ref_piece", Value: nullString(p.ID)},
			Field{Name: "nom", Value: nullString(p.Name)},
			Field{Name: "type", Value: nullString(p.Type)},
			Field{Name: "taille", Value: p.Size},
		); err != nil {
			return err
		}
	}
	for _, img := range m.Images {
		if _, err := b.db.insertOnConn(ctx, c, "piece", "code", 0, false,
			Field{Name: "message_id", Value: mid},
			Field{Name: "ref_piece", Value: nullString(img.ID)},
			Field{Name: "nom", Value: nullString(img.Name)},
			Field{Name: "type", Value: nullString(img.Type)},
			Field{Name: "taille", Value: img.Size},
			Field{Name: "genre", Value: core.AttachmentKindImage},
		); err != nil {
			return err
		}
	}
	return nil
}

func (b *ingestBatch) ingestRecipients(ctx context.Context, c *sql.Conn, messageID int64,
	recipients []core.SourceRecipient, createUnknown bool, channelID int64) (int64, error) {
	var added int64
	for _, d := range recipients {
		if (d.Mail == "" && d.Name == "") || (d.Role != "to" && d.Role != "cc") {
			continue
		}
		n, err := b.insertRecipient(ctx, c, messageID, d, createUnknown, channelID)
		if err != nil {
			return added, err
		}
		added += n
	}
	return added, nil
}

func (b *ingestBatch) insertRecipient(ctx context.Context, c *sql.Conn, messageID int64,
	d core.SourceRecipient, createUnknown bool, channelID int64) (int64, error) {
	mailLower := strings.ToLower(strings.TrimSpace(d.Mail))
	isOwner := mailLower != "" && b.ownerAddrSet[mailLower]
	pid, _, _, err := b.attachAuthor(ctx, c, authorInput{
		Name: d.Name, Mail: d.Mail, ChannelID: &channelID, Create: createUnknown && !isOwner,
	})
	if err != nil {
		return 0, err
	}
	res, err := c.ExecContext(ctx,
		"INSERT OR IGNORE INTO message_destinataire (message_id, personne_id, nom, mail, role) "+
			"VALUES (?,?,?,?,?)",
		messageID, int64PtrOrNil(pid), nullString(d.Name), nullString(mailLower), d.Role)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil //nolint:nilerr // the count is informative, the row is written
	}
	return n, nil
}

func (b *ingestBatch) handleClosedMessage(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	mid, channelID int64, channelType string, fromOwner, notes, seeding, bare bool,
	sender string, topicID *int64, closeReason string,
	wakeups *[]core.WakeupMessage, counts *IngestCounts) error {
	if err := b.db.AddStateOnConn(ctx, c, "message_statut", mid, "clos", "code", closeReason, 0, b.now); err != nil {
		return err
	}
	if fromOwner {
		counts.FromOwner++
	} else {
		counts.Seeded++
	}
	if fromOwner && !notes && !seeding && b.seedReason == "" && !bare && !containsString(core.AgentSenders, sender) {
		canWake, silent, err := b.canWakeOwnerExchange(ctx, c, channelID, channelType, topicID)
		if err != nil {
			return err
		}
		if canWake {
			if err := saveKeyFollows(ctx, c, mid, silent); err != nil {
				return err
			}
			*wakeups = append(*wakeups, core.WakeupMessage{
				ID: mid, ChannelID: channelID, ChannelType: channelType,
				ReceivedAt: m.ReceivedAt, Owner: true, Urgency: "aucune",
			})
		}
	}
	return nil
}

func (b *ingestBatch) appendIncomingWakeup(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	mid, channelID int64, channelType string, pid *int64, created bool, nature, sender, urgency string,
	att channelAttachment, followRes core.FollowResolution, hasLevel bool,
	wakeups *[]core.WakeupMessage) error {
	if _, cached := b.unattached[channelID]; !cached {
		b.unattached[channelID] = att.topicID == nil && att.caseID == nil
	}
	wakes, candidate, incoming := b.incomingWake(m, channelType, nature, sender, followRes, hasLevel)
	if hasLevel {
		if err := b.keepKeyFollows(ctx, c, m, mid, channelID, channelType, created, nature, sender); err != nil {
			return err
		}
	}
	covered, topicsToQualify, err := b.autoMandateCoverage(ctx, c, channelID, channelType, pid, att.topicID)
	if err != nil {
		return err
	}
	covered, topicsToQualify = core.WakeupMandateCoverage(covered, topicsToQualify, candidate)
	var mentionsCopy *bool
	if m.MentionsOwner != nil {
		v := *m.MentionsOwner
		mentionsCopy = &v
	}
	*wakeups = append(*wakeups, core.WakeupMessage{
		ID:              mid,
		ChannelID:       channelID,
		ChannelType:     channelType,
		ReceivedAt:      m.ReceivedAt,
		Urgency:         urgency,
		AutoMandate:     covered,
		TopicsToQualify: topicsToQualify,
		Incoming:        incoming,
		ToScope:         wakes && core.IsTopicToScope(urgency, nature, created, b.unattached[channelID]),
		MentionsOwner:   mentionsCopy,
	})
	return nil
}

func (b *ingestBatch) incomingWake(m core.SourceMessage, channelType, nature, sender string,
	res core.FollowResolution, hasLevel bool) (wakes, candidate, incoming bool) {
	wakes = !hasLevel || core.FollowWakeAllowed(res, "", false)
	mentioned := m.MentionsOwner != nil && *m.MentionsOwner
	candidate = wakes || (hasLevel && core.FollowWakeAllowed(res, channelType, mentioned))
	if b.incomingActive && candidate {
		incoming = core.IncomingMessageWakes(core.IncomingMessage{
			Sender:         sender,
			AuthorName:     m.Author.Name,
			AuthorMail:     m.Author.Mail,
			AuthorNature:   nature,
			Recipients:     toMessageRecipients(m.Recipients),
			Classification: core.StoredSourceClass(m.SourceClass),
			ChannelType:    channelType,
			OwnerAddresses: b.ownerAddresses,
			GroupFollowed:  candidate,
		})
	}
	return wakes, candidate, incoming
}

func (b *ingestBatch) keepKeyFollows(ctx context.Context, c *sql.Conn, m core.SourceMessage, mid, channelID int64,
	channelType string, created bool, nature, sender string) error {
	sets, err := b.keysReaching(ctx, c, channelID)
	if err != nil {
		return err
	}
	rows := []keyFollowRow{}
	for _, set := range sets {
		res := core.ResolveIncomingFollow(set.rules, b.incomingFacts)
		if res.Rule == nil || res.Rule.ID == nil {
			continue
		}
		urgency := core.FollowResolutionUrgency(res)
		wakes, _, incoming := b.incomingWake(m, channelType, nature, sender, res, true)
		rows = append(rows, keyFollowRow{keyID: set.keyID, ruleID: *res.Rule.ID, follows: core.KeyFollow{
			Urgency: urgency, Silent: slices.Contains(core.SilentFollowLevels, res.Level), Incoming: incoming,
			ToScope: wakes && core.IsTopicToScope(urgency, nature, created, b.unattached[channelID]),
		}})
	}
	return saveKeyFollows(ctx, c, mid, rows)
}

// A person this very message created is not known yet.
func (b *ingestBatch) followFactsOfIncoming(ctx context.Context, c *sql.Conn, f core.FollowMessageFeatures,
	m followMessage, created bool) (core.FollowStoredFacts, error) {
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return core.FollowStoredFacts{}, err
	}
	if reader.known, err = b.knownMapForAuthor(ctx, c, f.AuthorPersonID, created); err != nil {
		return core.FollowStoredFacts{}, err
	}
	facts, err := reader.message(ctx, c, f, m)
	if err == nil && created {
		unknown := false
		facts.Known = &unknown
	}
	return facts, err
}
