// Recent exchanges with a person across all channels (ported from `assistant/services_echanges.py`):
// the chronological thread of the last exchanges, full text bounded at 6,000 characters with secrets
// masked, never a preview in its place and never a qualification of tone. Strictly read-only. The
// rules themselves live in the pure core (`messages_exchanges.go`).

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
	// ErrChannelNotFound refuses a channel reference no type, id, title or external reference answers.
	ErrChannelNotFound = errors.New("channel not found")
	// ErrInvalidExchangeCount refuses an asked exchange count below one.
	ErrInvalidExchangeCount = errors.New("exchange count must be at least 1")
)

// exchangeTruncationNote is the note appended to a retained text cut at the bound, in the wording of
// the reference.
const exchangeTruncationNote = "[truncated at 6,000 chars; `visum message show ID` for the full text]"

const exchangeMetaColumns = "m.id, m.canal_id, c.type AS canal_type, m.recu_le, m.emetteur, m.de_titulaire, m.auteur_personne_id"

const exchangeOwnerSide = "(m.de_titulaire=1 OR m.emetteur IN ('titulaire','assistant','assistant_presume'))" //nolint:misspell // stored sender values, shared with Python

// ExchangePerson is the person of an exchanges answer.
type ExchangePerson struct {
	ID     int64  `json:"id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Nature string `json:"nature"`
}

// ExchangePeriod is the period of an exchanges answer.
type ExchangePeriod struct {
	SinceLocal *string `json:"since_local,omitempty"`
	N          int     `json:"n"`
	Channel    *string `json:"channel,omitempty"`
}

// PartialReadingLine tells that a filtered reading missed a newer exchange elsewhere.
type PartialReadingLine struct {
	MessageID   int64   `json:"message_id"`
	ChannelType string  `json:"channel_type"`
	WhenLocal   *string `json:"when_local,omitempty"`
}

// ExchangesResult is the answer of `exchanges`.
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

// ExchangeOptions is the read of `exchanges`.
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

// exchangeCandidateOf maps one metadata row to a pure candidate.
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

// exchangeCandidateSets is the three candidate sets of a person, metadata only.
func exchangeCandidateSets(ctx context.Context, c *sql.Conn, personID int64, spaceID *int64) (author, direct, group []core.ExchangeCandidate, err error) {
	base := "SELECT " + exchangeMetaColumns + " FROM message m JOIN canal c ON c.id=m.canal_id " +
		"WHERE " + unsealedMessageCondition("m") + " AND "
	spaceFilter := ""
	spaceArg := []any{}
	if spaceID != nil {
		spaceFilter = " AND c.espace_id=?"
		spaceArg = append(spaceArg, *spaceID)
	}
	query := func(sql string, args ...any) ([]core.ExchangeCandidate, error) {
		rows, qerr := rowMap(ctx, c, sql, args...)
		if qerr != nil {
			return nil, qerr
		}
		return exchangeCandidates(rows), nil
	}
	authorRows, err := query(base+"m.auteur_personne_id=?"+spaceFilter, append([]any{personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	directOne, err := query(
		base+exchangeOwnerSide+" AND c.type='chat_1a1' AND (m.canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=?) "+
			"OR m.canal_id IN (SELECT canal_id FROM message WHERE auteur_personne_id=?))"+spaceFilter,
		append([]any{personID, personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	directMail, err := query(
		base+exchangeOwnerSide+" AND m.id IN (SELECT message_id FROM message_destinataire WHERE "+addressedRoles+" AND personne_id=?)"+spaceFilter,
		append([]any{personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	groupRows, err := query(
		base+exchangeOwnerSide+" AND c.type NOT IN ('chat_1a1','conversation_mail','notes','agenda') AND "+
			"m.canal_id IN (SELECT canal_id FROM message WHERE auteur_personne_id=?)"+spaceFilter, //nolint:misspell // stored channel types, shared with Python
		append([]any{personID}, spaceArg...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	return authorRows, append(directOne, directMail...), groupRows, nil
}

// exchangeSelection is every retained candidate of a person, chronological, metadata only.
func exchangeSelection(ctx context.Context, c *sql.Conn, personID int64, nature string, spaceID *int64, sinceISO *string, types []string, channelIDs []int64) ([]core.ExchangeCandidate, error) {
	author, direct, group, err := exchangeCandidateSets(ctx, c, personID, spaceID)
	if err != nil {
		return nil, err
	}
	excludeAutomated := containsString(core.AutomatedPersonNatures, nature)
	combined := core.CombineExchanges(author, direct, group, excludeAutomated, core.ExchangeReplyWindowHours)
	return core.FilterExchanges(combined, sinceISO, types, channelIDs), nil
}

// ResolveExchangeChannel is (types, ids) of a channel reference: a type name, an existing id, or an
// exact title or external reference (several channels may share it). One of the two results is nil.
func (d *DB) ResolveExchangeChannel(ctx context.Context, ref string) (types []string, ids []int64, err error) {
	r := strings.TrimSpace(ref)
	if containsString(core.ExchangeChannelTypes, r) {
		return []string{r}, nil, nil
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if id, perr := strconv.ParseInt(r, 10, 64); perr == nil && isDigits(r) {
			exists, qerr := oneRow(ctx, c, "SELECT id FROM canal WHERE id=?", id)
			if qerr != nil {
				return qerr
			}
			if exists != nil {
				ids = []int64{id}
				return nil
			}
		}
		rows, qerr := rowMap(ctx, c, "SELECT id FROM canal WHERE titre=? OR ref_externe=?", r, r)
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

// exchangeFilterChannels resolves the space, category, account and tool filters to channel ids; nil
// when none of them stands.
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

// Exchanges is `exchanges` (services_echanges.echanges): the last exchanges with a person, all channels
// together, full text. The collection coverage block belongs to the collection read and is not part of
// this layer.
func (d *DB) Exchanges(ctx context.Context, opts ExchangeOptions) (ExchangesResult, error) {
	personRow, note, err := d.resolvePerson(ctx, opts.PersonRef)
	if err != nil {
		return ExchangesResult{}, err
	}
	now := d.governanceNow(opts.Now)
	var sinceISO *string
	if opts.Since != nil && *opts.Since != "" {
		bound, err := core.ExchangeSinceBound(*opts.Since, now, opts.Location)
		if err != nil {
			return ExchangesResult{}, err
		}
		sinceISO = &bound
	}
	var types []string
	var channelIDs []int64
	if opts.ChannelRef != nil && *opts.ChannelRef != "" {
		types, channelIDs, err = d.ResolveExchangeChannel(ctx, *opts.ChannelRef)
		if err != nil {
			return ExchangesResult{}, err
		}
	}
	filterIDs, err := d.exchangeFilterChannels(ctx, opts)
	if err != nil {
		return ExchangesResult{}, err
	}
	if filterIDs != nil {
		if channelIDs != nil {
			keep := map[int64]bool{}
			for _, id := range filterIDs {
				keep[id] = true
			}
			intersected := []int64{}
			for _, id := range channelIDs {
				if keep[id] {
					intersected = append(intersected, id)
				}
			}
			channelIDs = intersected
		} else if types == nil {
			channelIDs = filterIDs
		} else {
			// A type filter meeting space filters: the ids narrow the type to its channels.
			keep := map[int64]bool{}
			for _, id := range filterIDs {
				keep[id] = true
			}
			narrowed := []int64{}
			err = d.readConn(ctx, func(c *sql.Conn) error {
				rows, qerr := rowMap(ctx, c, "SELECT id FROM canal WHERE type=?", types[0])
				if qerr != nil {
					return qerr
				}
				for _, row := range rows {
					if keep[mustInt(row, "id")] {
						narrowed = append(narrowed, mustInt(row, "id"))
					}
				}
				return nil
			})
			if err != nil {
				return ExchangesResult{}, err
			}
			types = nil
			channelIDs = narrowed
		}
	}
	if opts.N != nil && *opts.N < 1 {
		return ExchangesResult{}, ErrInvalidExchangeCount
	}
	count := core.ExchangeCount(opts.N, sinceISO != nil)
	personID := mustInt(personRow, "id")
	hidden, err := d.ReachHidesPerson(ctx, personID)
	if err != nil {
		return ExchangesResult{}, err
	}
	if hidden {
		return ExchangesResult{}, ErrPersonNotFound
	}
	nature := rowString(personRow, "nature")
	shownNature, err := d.shownNatureOf(ctx, personID, nature)
	if err != nil {
		return ExchangesResult{}, err
	}
	result := ExchangesResult{
		Person: ExchangePerson{
			ID: personID, Slug: rowString(personRow, "slug"), Name: rowString(personRow, "nom"), Nature: shownNature,
		},
		Period:         ExchangePeriod{N: count, Channel: opts.ChannelRef},
		Order:          "chronological, oldest first",
		ResolutionNote: note,
		Exchanges:      []core.ExchangeEntry{},
	}
	if sinceISO != nil {
		result.Period.SinceLocal = localPtr(*sinceISO, opts.Location)
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		retained, err := exchangeSelection(ctx, c, personID, nature, opts.SpaceTarget, sinceISO, types, channelIDs)
		if err != nil {
			return err
		}
		result.TotalFound = len(retained)
		if types != nil || channelIDs != nil {
			all, err := exchangeSelection(ctx, c, personID, nature, opts.SpaceTarget, sinceISO, nil, nil)
			if err != nil {
				return err
			}
			toPartial := func(list []core.ExchangeCandidate) []core.PartialMessage {
				out := make([]core.PartialMessage, 0, len(list))
				for _, m := range list {
					out = append(out, core.PartialMessage{ID: m.ID, ReceivedAt: m.ReceivedAt, ChannelType: m.ChannelType})
				}
				return out
			}
			if hint, found := core.PartialReadingHint(toPartial(all), toPartial(retained)); found {
				result.PartialReading = &PartialReadingLine{
					MessageID: hint.ID, ChannelType: hint.ChannelType,
					WhenLocal: localPtr(hint.ReceivedAt, opts.Location),
				}
			}
		}
		return d.fillExchangeEntries(ctx, c, &result, core.LastExchanges(retained, count), opts.Location)
	})
	if err != nil {
		return ExchangesResult{}, fmt.Errorf("read the exchanges: %w", err)
	}
	result.Returned = len(result.Exchanges)
	return result, nil
}

// fillExchangeEntries renders retained candidates with their full bounded texts, in order.
func (d *DB) fillExchangeEntries(ctx context.Context, c *sql.Conn, result *ExchangesResult, retained []core.ExchangeCandidate, loc *time.Location) error {
	for _, candidate := range retained {
		row, err := oneRow(ctx, c,
			"SELECT m.*, c.type AS canal_type, c.titre AS canal_titre, c.ref_externe AS canal_ref "+
				"FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id=?", candidate.ID)
		if err != nil {
			return err
		}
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
