//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type insertedMessage struct {
	id          int64
	channelID   int64
	channelType string
	pid         *int64
	created     bool
	nature      string
	sender      string
	urgency     string
	att         channelAttachment
	followRes   core.FollowResolution
	hasLevel    bool
	fromOwner   bool
	notes       bool
	seeding     bool
	bare        bool
	closeReason string
}

func (d *DB) emptyIngestBatch(collection core.Collection, opts IngestOptions, now string) *ingestBatch {
	ownerAddrs, ownerAddrSet := normalizeOwnerAddresses(opts.OwnerAddresses)
	loc := opts.Location
	if loc == nil {
		loc = time.UTC
	}
	return &ingestBatch{
		db:                 d,
		system:             opts.System,
		accountID:          opts.AccountID,
		spaceID:            opts.SpaceID,
		passID:             opts.PassID,
		now:                now,
		seedReason:         opts.SeedReason,
		socialNetwork:      opts.SocialNetwork,
		defaultCountryCode: opts.DefaultCountryCode,
		defaultMark:        opts.DefaultMark,
		loc:                loc,
		workingDays:        opts.WorkingDays,
		tr:                 ruleTranslator(opts.Translator),
		ownerAddresses:     ownerAddrs,
		ownerAddrSet:       ownerAddrSet,
		ownerPhoneSet:      normalizeOwnerPhones(opts.OwnerPhones, opts.DefaultCountryCode),
		keyFollowsOf:       map[int64][]keyFollowSet{},
		initialSections:    resolveInitialSections(collection, opts.InitialSections),
		origins:            map[int64]channelOrigin{},
		followChannels:     map[int64]followChannelMeta{},
		knownCache:         map[int64]bool{},
		identCache:         map[string]*int64{},
		authors:            map[string]int64{},
		created:            map[int64]bool{},
		groups:             map[int64][]int64{},
		channels:           map[string]channelRefEntry{},
		channelTitles:      map[int64]string{},
		attachments:        map[int64]channelAttachment{},
		unattached:         map[int64]bool{},
		agendaSeries:       map[string]bool{},
	}
}

func (b *ingestBatch) loadRules(ctx context.Context, c *sql.Conn) error {
	var err error
	b.followRules, _, err = triageFollowRules(ctx, c)
	if err != nil {
		return fmt.Errorf("load follow rules: %w", err)
	}
	b.keyFollows, err = loadKeyFollowSets(ctx, c)
	if err != nil {
		return err
	}
	b.matrix, err = collectionModeRulesOnConn(ctx, c, b.now)
	if err != nil {
		return fmt.Errorf("load send matrix: %w", err)
	}
	b.incomingActive, err = incomingWakeupActiveOnConn(ctx, c)
	if err != nil {
		return err
	}
	b.groupActiveDays, b.replyLateDays, b.meetingChangeDays, err = ingestSettingsOnConn(ctx, c)
	return err
}

func (b *ingestBatch) loadHistory(ctx context.Context, c *sql.Conn,
	collection core.Collection, journal []core.WriteLogEntry) error {
	var err error
	b.sentRefs, err = loadSentRefsOnConn(ctx, c)
	if err != nil {
		return err
	}
	b.writeJournal, err = unexplainedWriteJournalOnConn(ctx, c, journal)
	if err != nil {
		return err
	}
	sealed, err := loadSealedPersonsOnConn(ctx, c)
	if err != nil {
		return err
	}
	b.passRefs = map[string]bool{}
	for _, m := range collection.Messages {
		if m.Ref != "" {
			b.passRefs[m.Ref] = true
		}
	}
	b.sealedIngest = newSealedIngest(sealed, collection)
	return nil
}

func (b *ingestBatch) refreshKnownMessage(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	known map[string]any, counts *IngestCounts) error {
	storedEdited := rowString(known, "edited_at")
	storedBody := rowString(known, "corps_texte")
	if m.EditedAt != "" && (storedEdited == "" || m.EditedAt > storedEdited || (m.EditedAt == storedEdited && storedBody != m.Body)) {
		if _, err := c.ExecContext(ctx,
			"UPDATE message SET corps_texte=?, edited_at=?, mentionne_titulaire=COALESCE(?, mentionne_titulaire) WHERE id=?",
			nullString(m.Body), m.EditedAt, boolPtrOrNil(m.MentionsOwner), mustInt(known, "id")); err != nil {
			return err
		}
		if err := syncMessageCJKOnConn(ctx, c, mustInt(known, "id"), rowString(known, "objet"), m.Body); err != nil {
			return err
		}
	}
	counts.AlreadyKnown++
	return b.recordMailFacts(ctx, c, mustInt(known, "id"), m.MailFacts)
}

func (b *ingestBatch) ingestMovedMail(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, counts *IngestCounts) (bool, error) {
	moved, err := b.tryMoveMail(ctx, c, m, channelID)
	if moved {
		counts.Moved++
		if err == nil {
			err = b.recordStoredMailFacts(ctx, c, m)
		}
	}
	return moved, err
}

func (b *ingestBatch) messageAuthorship(m core.SourceMessage, notes bool) (bool, string) {
	if !notes {
		return m.FromOwner, m.Author.Name
	}
	if core.NotesMessageAuthor(m.Body, b.sentRefs[m.Ref]) != core.SenderOwner {
		return false, core.SenderAgent
	}
	return m.FromOwner, m.Author.Name
}

func (b *ingestBatch) routeInsertedMessage(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	in insertedMessage, wakeups *[]core.WakeupMessage, counts *IngestCounts) error {
	if in.closeReason != "" {
		return b.handleClosedMessage(ctx, c, m, in.id, in.channelID, in.channelType, in.fromOwner, in.notes,
			in.seeding, in.bare, in.sender, in.att.topicID, in.closeReason, wakeups, counts)
	}
	if in.notes {
		*wakeups = append(*wakeups, core.WakeupMessage{
			ID: in.id, ChannelID: in.channelID, ChannelType: in.channelType,
			ReceivedAt: m.ReceivedAt, Owner: true, OwnerNotes: true, Urgency: "aucune",
		})
		return nil
	}
	if in.bare {
		return nil
	}
	if dup, err := b.handleMeetingInviteDedup(ctx, c, m, in.id); err != nil || dup {
		return err
	}
	return b.appendIncomingWakeup(ctx, c, m, in.id, in.channelID, in.channelType, in.pid, in.created, in.nature,
		in.sender, in.urgency, in.att, in.followRes, in.hasLevel, wakeups)
}
