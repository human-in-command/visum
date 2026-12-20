// Collection ingest in one SQLite transaction (ported from `ecrire_resultat` and
// `corriger_emetteurs_envoyes` of `assistant/collecte.py`): writes channels, members, messages,
// recipients, attachments, links and source read states from a core.Collection. Business rules
// (sender, author attachment, incoming follow level, moved mail, mandate wake gating) live in
// internal/core; this package owns SQL and transactional boundaries only.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// errIngestDryRun rolls back a dry-run transaction while letting IngestCollection return its report.
	errIngestDryRun = errors.New("ingest dry-run rollback")

	// errIngestAborted marks a fatal transaction/savepoint or cancellation failure that must abort
	// the entire batch instead of turning into per-item warnings.
	errIngestAborted = errors.New("ingest batch aborted")
)

func isFatalIngestError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errIngestAborted) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		ctx.Err() != nil
}

// IngestOptions configures one collection ingest batch.
type IngestOptions struct {
	System             string
	AccountID          *int64
	SpaceID            *int64
	PassID             *int64
	Now                string
	InitialSections    map[string]bool
	SeedReason         string
	OwnerAddresses     []string
	OwnerPhones        []string
	SocialNetwork      bool
	DefaultCountryCode string
	DefaultMark        string
	WriteJournal       []core.WriteLogEntry
	Location           *time.Location
	WorkingDays        []time.Weekday
	Translator         *core.Translator
	DryRun             bool
}

// IngestCounts summarizes the message outcomes of one collection batch.
type IngestCounts struct {
	Inserted     int
	AlreadyKnown int
	Moved        int
	Seeded       int
	FromOwner    int
}

// IngestResult is what one collection batch wrote (or computed on DryRun), with zero untrusted
// message text in any warning.
type IngestResult struct {
	Messages        []core.WakeupMessage
	Counts          IngestCounts
	Events          EventIngestCounts
	Reactions       ReactionIngestCounts
	ChannelsTouched []int64
	PersonsCreated  int
	ChannelsCount   int
	Recipients      int64 // the mail recipients written (to/cc), idempotently
	Warnings        []string
	FailedChannels  []string
	FailedMails     []string
	FailedEvents    []string
}

// channelRefEntry caches the stored id and type of one channel reference during a batch.
type channelRefEntry struct {
	id    int64
	ctype string
}

// channelAttachment caches the inherited (topic, case) pair of a channel.
type channelAttachment struct {
	topicID *int64
	caseID  *int64
}

// ingestBatch holds the per-batch caches and loaded rules inside one transaction.
type ingestBatch struct {
	db                 *DB
	system             string
	accountID          *int64
	spaceID            *int64
	passID             *int64
	now                string
	seedReason         string
	socialNetwork      bool
	defaultCountryCode string
	defaultMark        string
	writeJournal       []core.WriteLogEntry
	loc                *time.Location
	workingDays        []time.Weekday
	tr                 *core.Translator
	ownerAddresses     []string
	ownerAddrSet       map[string]bool
	ownerPhoneSet      map[string]bool
	followRules        []core.FollowRule
	matrix             []core.SendRule
	incomingActive     bool
	groupActiveDays    int
	replyLateDays      int
	meetingChangeDays  int
	sentRefs           map[string]bool
	passRefs           map[string]bool
	initialSections    map[string]bool
	recipients         int64 // the mail recipients written by the batch

	ownerLoaded      bool
	ownerIDVal       *int64
	knownLoaded      bool
	known            map[int64]bool
	unconfirmedReady bool
	unconfirmedIDs   map[int64]bool
	origins          map[int64]channelOrigin
	followChannels   map[int64]followChannelMeta

	// Mutable caches rolled back on savepoint failure.
	authors       map[string]int64
	created       map[int64]bool
	groups        map[int64][]int64
	channels      map[string]channelRefEntry
	channelTitles map[int64]string
	attachments   map[int64]channelAttachment
	unattached    map[int64]bool
	meetingMails  []core.EventDedupCandidate
	meetingAgenda []core.EventDedupCandidate
	agendaSeries  map[string]bool
}

type channelOrigin struct {
	system    string
	accountID *int64
	spaceID   *int64
}

type followChannelMeta struct {
	ref       string
	accountID *int64
}

// batchSnapshot captures the mutable batch caches before a savepoint.
type batchSnapshot struct {
	origins        map[int64]channelOrigin
	followChannels map[int64]followChannelMeta
	authors        map[string]int64
	created        map[int64]bool
	groups         map[int64][]int64
	channels       map[string]channelRefEntry
	channelTitles  map[int64]string
	attachments    map[int64]channelAttachment
	unattached     map[int64]bool
	meetingMails   []core.EventDedupCandidate
	meetingAgenda  []core.EventDedupCandidate
	agendaSeries   map[string]bool
}

func (b *ingestBatch) snapshot() batchSnapshot {
	groups := make(map[int64][]int64, len(b.groups))
	for k, v := range b.groups {
		groups[k] = append([]int64(nil), v...)
	}
	return batchSnapshot{
		origins:        maps.Clone(b.origins),
		followChannels: maps.Clone(b.followChannels),
		authors:        maps.Clone(b.authors),
		created:        maps.Clone(b.created),
		groups:         groups,
		channels:       maps.Clone(b.channels),
		channelTitles:  maps.Clone(b.channelTitles),
		attachments:    maps.Clone(b.attachments),
		unattached:     maps.Clone(b.unattached),
		meetingMails:   cloneDedupCandidates(b.meetingMails),
		meetingAgenda:  cloneDedupCandidates(b.meetingAgenda),
		agendaSeries:   maps.Clone(b.agendaSeries),
	}
}

func (b *ingestBatch) restore(snap batchSnapshot) {
	b.origins = snap.origins
	b.followChannels = snap.followChannels
	b.authors = snap.authors
	b.created = snap.created
	b.groups = snap.groups
	b.channels = snap.channels
	b.channelTitles = snap.channelTitles
	b.attachments = snap.attachments
	b.unattached = snap.unattached
	b.meetingMails = snap.meetingMails
	b.meetingAgenda = snap.meetingAgenda
	b.agendaSeries = snap.agendaSeries
}

func cloneDedupCandidates(in []core.EventDedupCandidate) []core.EventDedupCandidate {
	if len(in) == 0 {
		return nil
	}
	out := make([]core.EventDedupCandidate, len(in))
	for i, c := range in {
		c.Identifiers = append([]core.EventIdentifier(nil), c.Identifiers...)
		out[i] = c
	}
	return out
}

// IngestCollection writes a connector Collection into SQLite inside one BEGIN IMMEDIATE transaction
// (or rolls back on opts.DryRun). Every item runs in its own SAVEPOINT so a single unreadable or
// failing item yields a safe warning without losing the rest of the batch.
func (d *DB) IngestCollection(ctx context.Context, collection core.Collection, opts IngestOptions) (IngestResult, error) {
	if strings.TrimSpace(opts.System) == "" {
		return IngestResult{}, fmt.Errorf("ingest collection: system is required")
	}
	var result IngestResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		var ierr error
		result, ierr = d.ingestCollectionOnConn(ctx, c, collection, opts)
		if ierr != nil {
			return ierr
		}
		if opts.DryRun {
			return errIngestDryRun
		}
		return nil
	})
	if errors.Is(err, errIngestDryRun) {
		return result, nil
	}
	if err != nil {
		return IngestResult{}, err
	}
	return result, nil
}

// ingestCollectionOnConn runs the ingest inside an existing transaction connection (reused by
// collection passes so the entire pass stays in a single SQLite transaction).
func (d *DB) ingestCollectionOnConn(ctx context.Context, c *sql.Conn,
	collection core.Collection, opts IngestOptions) (IngestResult, error) {
	batch, err := d.newIngestBatch(ctx, c, collection, opts)
	if err != nil {
		return IngestResult{}, err
	}
	res := IngestResult{
		Messages:        []core.WakeupMessage{},
		Reactions:       ReactionIngestCounts{Closed: []int64{}},
		ChannelsTouched: []int64{},
		Warnings:        []string{},
		FailedChannels:  []string{},
		FailedMails:     []string{},
		FailedEvents:    []string{},
	}
	channelMap, rejectedChannels, err := batch.ingestChannels(ctx, c, collection.Channels, &res)
	if err != nil {
		return IngestResult{}, err
	}
	if err := batch.ingestMessages(ctx, c, collection.Messages, channelMap, rejectedChannels, &res); err != nil {
		return IngestResult{}, err
	}
	if err := batch.ingestEvents(ctx, c, collection, &res); err != nil {
		return IngestResult{}, err
	}
	var reacCounts ReactionIngestCounts
	if rerr := batch.underSavepoint(ctx, c, "reac", func() error {
		var err error
		reacCounts, err = batch.ingestReactions(ctx, c, collection)
		return err
	}); rerr != nil {
		if isFatalIngestError(ctx, rerr) {
			return IngestResult{}, rerr
		}
		res.Warnings = append(res.Warnings, batch.tr.T("msg.collecte.reactions_skipped",
			core.StringParam("erreur", "store error")))
	} else {
		res.Reactions = reacCounts
		res.Messages = filterSettledWakeups(res.Messages, reacCounts.Closed)
	}
	if len(collection.ReadStates) > 0 {
		if rerr := batch.underSavepoint(ctx, c, "lu", func() error {
			return batch.applyReadStates(ctx, c, collection.ReadStates)
		}); rerr != nil {
			if isFatalIngestError(ctx, rerr) {
				return IngestResult{}, rerr
			}
			res.Warnings = append(res.Warnings, "read states skipped: store error")
		}
	}
	if _, err := fixSentSendersOnConn(ctx, c); err != nil {
		return IngestResult{}, err
	}
	res.ChannelsCount = len(batch.channels)
	res.Recipients = batch.recipients
	res.PersonsCreated = len(batch.created)
	res.ChannelsTouched = touchedChannelIDs(batch.channels)
	return res, nil
}

func (d *DB) newIngestBatch(ctx context.Context, c *sql.Conn,
	collection core.Collection, opts IngestOptions) (*ingestBatch, error) {
	now := opts.Now
	if now == "" {
		now = d.nowISO()
	}
	followRules, _, err := triageFollowRules(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("load follow rules: %w", err)
	}
	matrix, err := loadActiveMatrixOnConn(ctx, c, now)
	if err != nil {
		return nil, fmt.Errorf("load send matrix: %w", err)
	}
	incomingActive, err := incomingWakeupActiveOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	groupDays, replyDays, meetingDays, err := ingestSettingsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	sentRefs, err := loadSentRefsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	ownerAddrs, ownerAddrSet := normalizeOwnerAddresses(opts.OwnerAddresses)
	ownerPhoneSet := normalizeOwnerPhones(opts.OwnerPhones, opts.DefaultCountryCode)
	passRefs := map[string]bool{}
	for _, m := range collection.Messages {
		if m.Ref != "" {
			passRefs[m.Ref] = true
		}
	}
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
		writeJournal:       opts.WriteJournal,
		loc:                loc,
		workingDays:        opts.WorkingDays,
		tr:                 ruleTranslator(opts.Translator),
		ownerAddresses:     ownerAddrs,
		ownerAddrSet:       ownerAddrSet,
		ownerPhoneSet:      ownerPhoneSet,
		followRules:        followRules,
		matrix:             matrix,
		incomingActive:     incomingActive,
		groupActiveDays:    groupDays,
		replyLateDays:      replyDays,
		meetingChangeDays:  meetingDays,
		sentRefs:           sentRefs,
		passRefs:           passRefs,
		initialSections:    resolveInitialSections(collection, opts.InitialSections),
		origins:            map[int64]channelOrigin{},
		followChannels:     map[int64]followChannelMeta{},
		authors:            map[string]int64{},
		created:            map[int64]bool{},
		groups:             map[int64][]int64{},
		channels:           map[string]channelRefEntry{},
		channelTitles:      map[int64]string{},
		attachments:        map[int64]channelAttachment{},
		unattached:         map[int64]bool{},
		agendaSeries:       map[string]bool{},
	}, nil
}

// underSavepoint runs fn inside a named SQLite SAVEPOINT, restoring batch caches on error. Any
// failure of SAVEPOINT, ROLLBACK TO, RELEASE or context cancellation wraps errIngestAborted so the
// whole batch aborts cleanly instead of silently committing outside the enclosing transaction.
func (b *ingestBatch) underSavepoint(ctx context.Context, c *sql.Conn, name string, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", errIngestAborted, err)
	}
	if err := checkIdentifier(name); err != nil {
		return fmt.Errorf("%w: %w", errIngestAborted, err)
	}
	snap := b.snapshot()
	if _, err := c.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		return fmt.Errorf("%w: savepoint %s: %w", errIngestAborted, name, err)
	}
	if err := fn(); err != nil {
		return b.rollbackSavepoint(ctx, c, name, snap, err)
	}
	if _, err := c.ExecContext(ctx, "RELEASE "+name); err != nil {
		b.restore(snap)
		return fmt.Errorf("%w: release savepoint %s: %w", errIngestAborted, name, err)
	}
	return nil
}

func (b *ingestBatch) rollbackSavepoint(ctx context.Context, c *sql.Conn, name string,
	snap batchSnapshot, cause error) error {
	cleanup := context.WithoutCancel(ctx)
	if _, rbErr := c.ExecContext(cleanup, "ROLLBACK TO "+name); rbErr != nil {
		b.restore(snap)
		return fmt.Errorf("%w: rollback savepoint %s: %w (cause: %w)", errIngestAborted, name, rbErr, cause)
	}
	if _, relErr := c.ExecContext(cleanup, "RELEASE "+name); relErr != nil {
		b.restore(snap)
		return fmt.Errorf("%w: release rolled-back savepoint %s: %w (cause: %w)", errIngestAborted, name, relErr, cause)
	}
	b.restore(snap)
	if isFatalIngestError(ctx, cause) {
		return fmt.Errorf("%w: %w", errIngestAborted, cause)
	}
	return cause
}

func loadActiveMatrixOnConn(ctx context.Context, c *sql.Conn, now string) ([]core.SendRule, error) {
	rows, err := rowMap(ctx, c,
		"SELECT v.*, COALESCE(m.engagement, 0) AS mandat_engagement FROM v_matrice v "+
			"LEFT JOIN mandat m ON m.id=v.mandat_id "+
			"WHERE v.mandat_id IS NULL OR (m.expire_le IS NULL OR m.expire_le>?) ORDER BY v.id", now)
	if err != nil {
		return nil, err
	}
	rules := make([]core.SendRule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, sendRuleFromRow(row))
	}
	return rules, nil
}

func incomingWakeupActiveOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	phase, err := settingOnConn(ctx, c, "phase")
	if err != nil {
		return false, err
	}
	if phase != nil && valueText(phase) != "adoption" {
		return false, nil
	}
	flag, err := settingOnConn(ctx, c, "reveil_message_entrant")
	if err != nil {
		return false, err
	}
	return flag == nil || valueText(flag) == "1", nil
}

func ingestSettingsOnConn(ctx context.Context, c *sql.Conn) (int, int, int, error) {
	rows, err := rowMap(ctx, c,
		"SELECT cle, valeur FROM reglage WHERE substr(cle, 1, ?)=?",
		len(core.SettingPrefix), core.SettingPrefix)
	if err != nil {
		return 0, 0, 0, err
	}
	raw := make(map[string]string, len(rows))
	for _, row := range rows {
		raw[rowString(row, "cle")] = rowString(row, "valeur")
	}
	posed := core.SettingsFromKeys(raw)
	groupDays, err := core.SettingInt(posed, "group_active_days")
	if err != nil {
		groupDays = core.DefaultFollowParticipationDays
	}
	replyDays, err := core.SettingInt(posed, "reply_late_days")
	if err != nil {
		replyDays = core.FollowUpWorkingDays
	}
	meetingDays, err := core.SettingInt(posed, "meeting_change_days")
	if err != nil {
		meetingDays = 7
	}
	return groupDays, replyDays, meetingDays, nil
}

func loadSentRefsOnConn(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	rows, err := rowMap(ctx, c, "SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL")
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, row := range rows {
		if ref := rowString(row, "ref_message"); ref != "" {
			out[ref] = true
		}
	}
	return out, nil
}

// fixSentSendersOnConn corrects the race where a send ref is recorded after the message was
// collected (`collecte.corriger_emetteurs_envoyes`).
func fixSentSendersOnConn(ctx context.Context, c *sql.Conn) (int64, error) {
	res, err := c.ExecContext(ctx,
		"UPDATE message SET emetteur='assistant' "+
			"WHERE ref_message IN (SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL) "+
			"AND (emetteur IS NULL OR emetteur<>'assistant')")
	if err != nil {
		return 0, fmt.Errorf("fix sent message senders: %w", err)
	}
	return res.RowsAffected()
}

func resolveInitialSections(collection core.Collection, explicit map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k, v := range explicit {
		if v {
			out[k] = true
		}
	}
	for _, s := range collection.InitialSections {
		if s != "" {
			out[s] = true
		}
	}
	if len(out) == 0 && collection.FirstPass {
		for _, s := range []string{"mails", "chats", "canaux_equipe", "agenda"} {
			out[s] = true
		}
	}
	return out
}

func normalizeOwnerAddresses(addrs []string) ([]string, map[string]bool) {
	set := make(map[string]bool, len(addrs))
	list := make([]string, 0, len(addrs))
	for _, a := range addrs {
		lower := strings.ToLower(strings.TrimSpace(a))
		if lower != "" && !set[lower] {
			set[lower] = true
			list = append(list, lower)
		}
	}
	return list, set
}

func normalizeOwnerPhones(phones []string, defaultCountryCode string) map[string]bool {
	set := make(map[string]bool, len(phones))
	for _, p := range phones {
		if norm, ok := core.TryNormalizePhoneNumber(p, nil, defaultCountryCode); ok {
			set[norm] = true
		}
	}
	return set
}

func touchedChannelIDs(channels map[string]channelRefEntry) []int64 {
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(channels))
	for _, ch := range channels {
		if !seen[ch.id] {
			seen[ch.id] = true
			ids = append(ids, ch.id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func boolOneZero(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func boolToInt(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

func int64PtrOrNil(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
