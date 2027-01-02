// Texts are given whole with secrets masked, bounded at 6,000 characters, never a preview in their place.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	ErrChannelNotFound      = errors.New("channel not found")
	ErrInvalidExchangeCount = errors.New("exchange count must be at least 1")
)

const exchangeTruncationNote = "[truncated at 6,000 chars; `visum message show ID` for the full text]"

const exchangeMetaColumns = "m.id, m.canal_id, c.type AS canal_type, m.recu_le, m.emetteur, m.de_titulaire, m.auteur_personne_id"

const exchangeOwnerSide = "(m.de_titulaire=1 OR m.emetteur IN ('titulaire','assistant','assistant_presume'))" //nolint:misspell // stored sender values, shared with Python

type ExchangePerson struct {
	ID     int64  `json:"id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Nature string `json:"nature"`
}

type ExchangePeriod struct {
	SinceLocal *string `json:"since_local,omitempty"`
	N          int     `json:"n"`
	Channel    *string `json:"channel,omitempty"`
}

type PartialReadingLine struct {
	MessageID   int64   `json:"message_id"`
	ChannelType string  `json:"channel_type"`
	WhenLocal   *string `json:"when_local,omitempty"`
}

type ExchangesResult struct {
	Person ExchangePerson `json:"person"`
	// Conversation is set instead of Person by `exchanges --conversation`.
	Conversation   *ExchangeConversation `json:"conversation,omitempty"`
	Period         ExchangePeriod        `json:"period"`
	TotalFound     int                   `json:"total_found"`
	Returned       int                   `json:"returned"`
	Order          string                `json:"order"`
	Exchanges      []core.ExchangeEntry  `json:"exchanges"`
	PartialReading *PartialReadingLine   `json:"partial_reading,omitempty"`
	ResolutionNote string                `json:"-"`
}

type ExchangeOptions struct {
	PersonRef   string
	N           *int
	Since       *string
	ChannelRef  *string
	Space       *string
	Category    *string
	Account     *string
	Tool        *string
	SpaceTarget *int64
	Location    *time.Location
	Now         string
}

func exchangeCandidateOf(row map[string]any) core.ExchangeCandidate {
	candidate := core.ExchangeCandidate{
		ID: mustInt(row, "id"), ChannelID: mustInt(row, "canal_id"), ChannelType: rowString(row, "canal_type"),
		ReceivedAt: rowString(row, "recu_le"), FromOwner: mustInt(row, "de_titulaire") != 0,
		Sender: textPtr(row, "emetteur"),
	}
	if authorID, ok := mapInt(row, "auteur_personne_id"); ok && authorID != 0 {
		candidate.AuthorPersonID = &authorID
		candidate.HasAuthorPerson = true
	}
	return candidate
}

func exchangeCandidates(rows []map[string]any) []core.ExchangeCandidate {
	out := make([]core.ExchangeCandidate, 0, len(rows))
	for _, row := range rows {
		out = append(out, exchangeCandidateOf(row))
	}
	return out
}

func exchangeSpaceClause(hasSpace bool) string {
	if hasSpace {
		return " AND c.espace_id=?"
	}
	return ""
}

func exchangeAuthorSQL(hasSpace bool) string {
	return "SELECT " + exchangeMetaColumns + " FROM message m CROSS JOIN canal c ON c.id=m.canal_id " +
		"WHERE m.auteur_personne_id=? AND " + unsealedMessageCondition("m") + exchangeSpaceClause(hasSpace)
}

func exchangeDirectOneSQL(hasSpace bool) string {
	return "WITH ch(id) AS MATERIALIZED (" +
		"SELECT canal_id FROM canal_membre WHERE personne_id=? " +
		"UNION SELECT canal_id FROM message WHERE auteur_personne_id=?" +
		") SELECT " + exchangeMetaColumns + " FROM ch CROSS JOIN canal c ON c.id=ch.id " +
		"CROSS JOIN message m ON m.canal_id=c.id " +
		"WHERE c.type='chat_1a1' AND " + exchangeOwnerSide + " AND " + unsealedMessageCondition("m") +
		exchangeSpaceClause(hasSpace)
}

func exchangeDirectMailSQL(hasSpace bool) string {
	return "WITH dm(id) AS MATERIALIZED (" +
		"SELECT DISTINCT message_id FROM message_destinataire WHERE " + addressedRoles + " AND personne_id=?" +
		") SELECT " + exchangeMetaColumns + " FROM dm CROSS JOIN message m ON m.id=dm.id " +
		"CROSS JOIN canal c ON c.id=m.canal_id " +
		"WHERE " + exchangeOwnerSide + " AND " + unsealedMessageCondition("m") + exchangeSpaceClause(hasSpace)
}

func exchangeGroupSQL(hasSpace bool) string {
	return "WITH ch(id) AS MATERIALIZED (" +
		"SELECT DISTINCT canal_id FROM message WHERE auteur_personne_id=?" +
		") SELECT " + exchangeMetaColumns + " FROM ch CROSS JOIN canal c ON c.id=ch.id " +
		"CROSS JOIN message m ON m.canal_id=c.id " +
		"WHERE c.type NOT IN ('chat_1a1','conversation_mail','notes','agenda') AND " + //nolint:misspell // stored channel types, shared with Python
		exchangeOwnerSide + " AND " + unsealedMessageCondition("m") + exchangeSpaceClause(hasSpace)
}

func queryExchangeCandidates(ctx context.Context, c *sql.Conn, sqlText string, args ...any) ([]core.ExchangeCandidate, error) {
	rows, err := c.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []core.ExchangeCandidate{}
	for rows.Next() {
		var id, channelID int64
		var channelType, receivedAt, sender sql.NullString
		var fromOwner, authorID sql.NullInt64
		if err := rows.Scan(&id, &channelID, &channelType, &receivedAt, &sender, &fromOwner, &authorID); err != nil {
			return nil, err
		}
		cand := core.ExchangeCandidate{
			ID: id, ChannelID: channelID, ChannelType: channelType.String,
			ReceivedAt: receivedAt.String, FromOwner: fromOwner.Int64 != 0,
			Sender: scanTextPtr(sender),
		}
		if authorID.Valid && authorID.Int64 != 0 {
			v := authorID.Int64
			cand.AuthorPersonID = &v
			cand.HasAuthorPerson = true
		}
		out = append(out, cand)
	}
	return out, rows.Err()
}

func exchangeCandidateSets(ctx context.Context, c *sql.Conn, personID int64, spaceID *int64) (author, direct, group []core.ExchangeCandidate, err error) {
	hasSpace := spaceID != nil
	spaceArg := []any{}
	if hasSpace {
		spaceArg = append(spaceArg, *spaceID)
	}
	authorRows, err := queryExchangeCandidates(ctx, c, exchangeAuthorSQL(hasSpace), append([]any{personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	directOne, err := queryExchangeCandidates(ctx, c, exchangeDirectOneSQL(hasSpace), append([]any{personID, personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	directMail, err := queryExchangeCandidates(ctx, c, exchangeDirectMailSQL(hasSpace), append([]any{personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	groupRows, err := queryExchangeCandidates(ctx, c, exchangeGroupSQL(hasSpace), append([]any{personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	return authorRows, append(directOne, directMail...), groupRows, nil
}

func exchangeCombined(ctx context.Context, c *sql.Conn, personID int64, nature string, spaceID *int64) ([]core.ExchangeCandidate, error) {
	author, direct, group, err := exchangeCandidateSets(ctx, c, personID, spaceID)
	if err != nil {
		return nil, err
	}
	excludeAutomated := containsString(core.AutomatedPersonNatures, nature)
	return core.CombineExchanges(author, direct, group, excludeAutomated, core.ExchangeReplyWindowHours), nil
}

func exchangeSelection(ctx context.Context, c *sql.Conn, personID int64, nature string, spaceID *int64, sinceISO *string, types []string, channelIDs []int64) ([]core.ExchangeCandidate, error) {
	combined, err := exchangeCombined(ctx, c, personID, nature, spaceID)
	if err != nil {
		return nil, err
	}
	return core.FilterExchanges(combined, sinceISO, types, channelIDs), nil
}

// One of the two results is nil.
func (d *DB) ResolveExchangeChannel(ctx context.Context, ref string) (types []string, ids []int64, err error) {
	r := strings.TrimSpace(ref)
	if containsString(core.ExchangeChannelTypes, r) {
		return []string{r}, nil, nil
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if id, perr := strconv.ParseInt(r, 10, 64); perr == nil && isDigits(r) {
			exists, qerr := oneRow(ctx, c, "SELECT id FROM canal WHERE id=? AND "+unsealedChannelCondition("canal"), id)
			if qerr != nil {
				return qerr
			}
			if exists != nil {
				ids = []int64{id}
				return nil
			}
		}
		rows, qerr := rowMap(ctx, c, "SELECT id FROM canal WHERE (titre=? OR ref_externe=?) AND "+
			unsealedChannelCondition("canal"), r, r)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			ids = append(ids, mustInt(row, "id"))
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("%w: %s (types: %s)", ErrChannelNotFound, r, strings.Join(core.ExchangeChannelTypes, ", "))
	}
	return nil, ids, nil
}

// nil when no space, category, account or tool filter stands.
func (d *DB) exchangeFilterChannels(ctx context.Context, opts ExchangeOptions) ([]int64, error) {
	if opts.Space == nil && opts.Category == nil && opts.Account == nil && opts.Tool == nil {
		return nil, nil
	}
	queryText := "SELECT c.id FROM canal c LEFT JOIN espace e ON e.id=c.espace_id LEFT JOIN compte cp ON cp.id=c.compte_id WHERE 1=1"
	params := []any{}
	if opts.Space != nil {
		cond, args := spaceSQLCondition(*opts.Space)
		queryText += " AND " + cond
		params = append(params, args...)
	}
	if opts.Category != nil {
		queryText += " AND lower(e.categorie)=?"
		params = append(params, strings.ToLower(strings.TrimSpace(*opts.Category)))
	}
	if opts.Account != nil {
		value := strings.ToLower(strings.TrimSpace(*opts.Account))
		queryText += " AND (lower(cp.slug)=? OR lower(cp.identifiant)=?)"
		params = append(params, value, value)
	}
	if opts.Tool != nil {
		queryText += " AND lower(c.outil)=?"
		params = append(params, strings.ToLower(strings.TrimSpace(*opts.Tool)))
	}
	ids := []int64{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, queryText, params...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			ids = append(ids, mustInt(row, "id"))
		}
		return nil
	})
	return ids, err
}

func (d *DB) Exchanges(ctx context.Context, opts ExchangeOptions) (ExchangesResult, error) {
	personRow, note, err := d.resolvePerson(ctx, opts.PersonRef)
	if err != nil {
		return ExchangesResult{}, err
	}
	sinceISO, err := d.exchangeSince(opts)
	if err != nil {
		return ExchangesResult{}, err
	}
	types, channelIDs, err := d.exchangeChannelScope(ctx, opts)
	if err != nil {
		return ExchangesResult{}, err
	}
	if opts.N != nil && *opts.N < 1 {
		return ExchangesResult{}, ErrInvalidExchangeCount
	}
	count := core.ExchangeCount(opts.N, sinceISO != nil)
	person, err := d.exchangePersonOf(ctx, personRow)
	if err != nil {
		return ExchangesResult{}, err
	}
	result := ExchangesResult{
		Person:         person,
		Period:         ExchangePeriod{N: count, Channel: opts.ChannelRef},
		Order:          "chronological, oldest first",
		ResolutionNote: note,
		Exchanges:      []core.ExchangeEntry{},
	}
	if sinceISO != nil {
		result.Period.SinceLocal = localPtr(*sinceISO, opts.Location)
	}
	nature := rowString(personRow, "nature")
	err = d.readConn(ctx, func(c *sql.Conn) error {
		combined, err := exchangeCombined(ctx, c, person.ID, nature, opts.SpaceTarget)
		if err != nil {
			return err
		}
		retained := core.FilterExchanges(combined, sinceISO, types, channelIDs)
		result.TotalFound = len(retained)
		if types != nil || channelIDs != nil {
			all := core.FilterExchanges(combined, sinceISO, nil, nil)
			result.PartialReading = partialReadingLine(all, retained, opts.Location)
		}
		return d.fillExchangeEntries(ctx, c, &result, core.LastExchanges(retained, count), opts.Location)
	})
	if err != nil {
		return ExchangesResult{}, fmt.Errorf("read the exchanges: %w", err)
	}
	result.Returned = len(result.Exchanges)
	return result, nil
}

func (d *DB) exchangeSince(opts ExchangeOptions) (*string, error) {
	now := d.governanceNow(opts.Now)
	if opts.Since == nil || *opts.Since == "" {
		return nil, nil
	}
	bound, err := core.ExchangeSinceBound(*opts.Since, now, opts.Location)
	if err != nil {
		return nil, err
	}
	return &bound, nil
}

func (d *DB) exchangeChannelScope(ctx context.Context, opts ExchangeOptions) (types []string, channelIDs []int64, err error) {
	if opts.ChannelRef != nil && *opts.ChannelRef != "" {
		types, channelIDs, err = d.ResolveExchangeChannel(ctx, *opts.ChannelRef)
		if err != nil {
			return nil, nil, err
		}
	}
	filterIDs, err := d.exchangeFilterChannels(ctx, opts)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case filterIDs == nil:
		return types, channelIDs, nil
	case channelIDs != nil:
		return types, keptChannels(channelIDs, filterIDs), nil
	case types == nil:
		return nil, filterIDs, nil
	}
	ofType, err := d.channelIDsOfType(ctx, types[0])
	if err != nil {
		return nil, nil, err
	}
	return nil, keptChannels(ofType, filterIDs), nil
}

func keptChannels(ids, filterIDs []int64) []int64 {
	keep := map[int64]bool{}
	for _, id := range filterIDs {
		keep[id] = true
	}
	kept := []int64{}
	for _, id := range ids {
		if keep[id] {
			kept = append(kept, id)
		}
	}
	return kept
}

func (d *DB) channelIDsOfType(ctx context.Context, channelType string) ([]int64, error) {
	var ids []int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c, "SELECT id FROM canal WHERE type=?", channelType)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			ids = append(ids, mustInt(row, "id"))
		}
		return nil
	})
	return ids, err
}

func (d *DB) exchangePersonOf(ctx context.Context, personRow map[string]any) (ExchangePerson, error) {
	personID := mustInt(personRow, "id")
	hidden, err := d.ReachHidesPerson(ctx, personID)
	if err != nil {
		return ExchangePerson{}, err
	}
	if hidden {
		return ExchangePerson{}, ErrPersonNotFound
	}
	shownNature, err := d.shownNatureOf(ctx, personID, rowString(personRow, "nature"))
	if err != nil {
		return ExchangePerson{}, err
	}
	return ExchangePerson{
		ID: personID, Slug: rowString(personRow, "slug"), Name: rowString(personRow, "nom"), Nature: shownNature,
	}, nil
}

func partialReadingLine(all, retained []core.ExchangeCandidate, loc *time.Location) *PartialReadingLine {
	hint, found := core.PartialReadingHint(partialMessages(all), partialMessages(retained))
	if !found {
		return nil
	}
	return &PartialReadingLine{
		MessageID: hint.ID, ChannelType: hint.ChannelType,
		WhenLocal: localPtr(hint.ReceivedAt, loc),
	}
}

func partialMessages(list []core.ExchangeCandidate) []core.PartialMessage {
	out := make([]core.PartialMessage, 0, len(list))
	for _, m := range list {
		out = append(out, core.PartialMessage{ID: m.ID, ReceivedAt: m.ReceivedAt, ChannelType: m.ChannelType})
	}
	return out
}

func exchangeEntriesBatchSQL(n int) string {
	return "SELECT m.*, c.type AS canal_type, c.titre AS canal_titre, c.ref_externe AS canal_ref " +
		"FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id IN (" + placeHolders(n) + ")"
}

func loadExchangeRowsByID(ctx context.Context, c *sql.Conn, retained []core.ExchangeCandidate) (map[int64]map[string]any, error) {
	ids := make([]int64, 0, len(retained))
	seen := make(map[int64]bool, len(retained))
	for _, candidate := range retained {
		if !seen[candidate.ID] {
			seen[candidate.ID] = true
			ids = append(ids, candidate.ID)
		}
	}
	byID := make(map[int64]map[string]any, len(ids))
	for _, chunk := range core.ChunkSlice(ids, 500) {
		rows, err := rowMap(ctx, c, exchangeEntriesBatchSQL(len(chunk)), int64Args(chunk)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			byID[mustInt(row, "id")] = row
		}
	}
	return byID, nil
}

func (d *DB) fillExchangeEntries(ctx context.Context, c *sql.Conn, result *ExchangesResult, retained []core.ExchangeCandidate, loc *time.Location) error {
	if len(retained) == 0 {
		return nil
	}
	byID, err := loadExchangeRowsByID(ctx, c, retained)
	if err != nil {
		return err
	}
	for _, candidate := range retained {
		row := byID[candidate.ID]
		if row == nil {
			continue
		}
		full := exchangeCandidateOf(row)
		title := core.ExchangeChannelTitle(textPtr(row, "canal_titre"), textPtr(row, "canal_ref"), mustInt(row, "canal_id"))
		when := ""
		if parsed := localPtr(rowString(row, "recu_le"), loc); parsed != nil {
			when = *parsed
		}
		entry := core.PresentExchange(full, title, when, rowString(row, "objet"), rowString(row, "corps_texte"), exchangeTruncationNote)
		if full.ChannelType == "conversation_mail" { //nolint:misspell // stored channel type, shared with Python
			echoOf, err := d.messageEchoOf(ctx, c, row)
			if err != nil {
				return err
			}
			entry.EchoOf = echoOf
		}
		result.Exchanges = append(result.Exchanges, entry)
	}
	return nil
}
