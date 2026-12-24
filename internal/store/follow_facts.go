// The one reader of the follow facts, for collection, triage and wake-ups alike (visum#807).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"sort"

	"github.com/human-in-command/visum/internal/core"
)

type followFacts struct {
	activeDays int
	known      map[int64]bool // nil until first read
	memo       *followMemo    // nil where the base may change between two reads of this reader
}

// Saves one query per message. Only a pass that writes nothing may hold one.
type followMemo struct {
	spaces      map[int64]*int64
	ownerWrites map[int64][]string // oldest first
	authors     map[int64]followAuthor
}

type followAuthor struct {
	nature string
	groups []int64
}

func newFollowMemo() *followMemo {
	return &followMemo{spaces: map[int64]*int64{}, ownerWrites: map[int64][]string{}, authors: map[int64]followAuthor{}}
}

type followMessage struct {
	ReceivedAt     string
	Recipients     []core.MessageRecipient
	OwnerAddresses []string
	ReplyToID      *int64
	HasAttachments *bool
	MentionsOwner  *bool
	Mail           *core.SourceMailFacts
}

func newFollowFacts(ctx context.Context, c *sql.Conn) (*followFacts, error) {
	days, _, _, err := ingestSettingsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	return &followFacts{activeDays: days}, nil
}

func (r *followFacts) place(ctx context.Context, c *sql.Conn, f core.FollowMessageFeatures,
	at string) (core.FollowStoredFacts, error) {
	out := core.FollowStoredFacts{ReceivedAt: at, GroupActiveDays: r.activeDays}
	if f.ChannelID == nil {
		return out, nil
	}
	space, err := r.space(ctx, c, *f.ChannelID)
	if err != nil {
		return out, err
	}
	out.SpaceID = space
	if containsString(core.GroupChannelTypes, f.ChannelType) {
		if out.LastOwnerWriteISO, err = r.lastOwnerWrite(ctx, c, *f.ChannelID, at); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (r *followFacts) space(ctx context.Context, c *sql.Conn, channel int64) (*int64, error) {
	if r.memo != nil {
		if space, held := r.memo.spaces[channel]; held {
			return space, nil
		}
	}
	row, err := oneRow(ctx, c, "SELECT espace_id FROM canal WHERE id=?", channel)
	if err != nil {
		return nil, err
	}
	var space *int64
	if row != nil {
		space = intPtr(row, "espace_id")
	}
	if r.memo != nil {
		r.memo.spaces[channel] = space
	}
	return space, nil
}

// "" for never.
func (r *followFacts) lastOwnerWrite(ctx context.Context, c *sql.Conn, channel int64, at string) (string, error) {
	if r.memo == nil {
		row, err := oneRow(ctx, c,
			"SELECT MAX(recu_le) AS le FROM message r WHERE canal_id=? AND recu_le<=? AND "+triageReplyNamed,
			channel, at)
		if err != nil || row == nil {
			return "", err
		}
		return rowString(row, "le"), nil
	}
	writes, held := r.memo.ownerWrites[channel]
	if !held {
		rows, err := rowMap(ctx, c,
			"SELECT recu_le FROM message r WHERE canal_id=? AND "+triageReplyNamed+" ORDER BY recu_le", channel)
		if err != nil {
			return "", err
		}
		writes = make([]string, len(rows))
		for i, row := range rows {
			writes[i] = rowString(row, "recu_le")
		}
		r.memo.ownerWrites[channel] = writes
	}
	if after := sort.Search(len(writes), func(i int) bool { return writes[i] > at }); after > 0 {
		return writes[after-1], nil
	}
	return "", nil
}

func (r *followFacts) message(ctx context.Context, c *sql.Conn, f core.FollowMessageFeatures,
	m followMessage) (core.FollowStoredFacts, error) {
	out, err := r.place(ctx, c, f, m.ReceivedAt)
	if err != nil {
		return out, err
	}
	out.Recipients, out.OwnerAddresses = m.Recipients, m.OwnerAddresses
	out.HasAttachments, out.MentionsOwner, out.Mail = m.HasAttachments, m.MentionsOwner, m.Mail
	if m.ReplyToID != nil {
		row, err := oneRow(ctx, c, "SELECT "+triageReplyNamed+" AS owner FROM message r WHERE r.id=?", *m.ReplyToID)
		if err != nil {
			return out, err
		}
		if row != nil {
			toOwner := rowIntValue(row, "owner") != 0
			out.RepliesToOwner = &toOwner
		}
	}
	return out, r.author(ctx, c, f.AuthorPersonID, &out)
}

func (r *followFacts) author(ctx context.Context, c *sql.Conn, pid *int64, out *core.FollowStoredFacts) error {
	if r.known == nil {
		rows, err := rowMap(ctx, c, triageKnownSQL)
		if err != nil {
			return err
		}
		r.known = make(map[int64]bool, len(rows))
		for _, row := range rows {
			if id, ok := mapInt(row, "id"); ok {
				r.known[id] = true
			}
		}
	}
	known := pid != nil && r.known[*pid]
	out.Known = &known
	if pid == nil {
		return nil
	}
	person, err := r.person(ctx, c, *pid)
	if err != nil {
		return err
	}
	out.AuthorNature = person.nature
	out.GroupIDs = slices.Clone(person.groups)
	return nil
}

func (r *followFacts) person(ctx context.Context, c *sql.Conn, pid int64) (followAuthor, error) {
	if r.memo != nil {
		if held, ok := r.memo.authors[pid]; ok {
			return held, nil
		}
	}
	var person followAuthor
	nature, err := personNatureOnConn(ctx, c, pid)
	if err != nil {
		return person, err
	}
	person.nature = nature
	rows, err := rowMap(ctx, c,
		"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL ORDER BY groupe_id", pid)
	if err != nil {
		return person, err
	}
	for _, row := range rows {
		if id, ok := mapInt(row, "groupe_id"); ok {
			person.groups = append(person.groups, id)
		}
	}
	if r.memo != nil {
		r.memo.authors[pid] = person
	}
	return person, nil
}

func triageFollowFacts(ctx context.Context, c *sql.Conn, rows []map[string]any, common triageCommonContext,
	recipients map[int64][]core.MessageRecipient) (map[int64]core.FollowStoredFacts, error) {
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return nil, err
	}
	reader.memo = newFollowMemo() // the triage only reads
	mails, err := storedMailFacts(ctx, c, mailRowIDs(rows))
	if err != nil {
		return nil, err
	}
	out := make(map[int64]core.FollowStoredFacts, len(rows))
	for _, row := range rows {
		m := triageRowOf(row)
		attached := rowIntValue(row, "a_pieces") != 0
		message := followMessage{
			ReceivedAt: rowString(row, "recu_le"), Recipients: recipients[m.ID], OwnerAddresses: common.ownerMail,
			ReplyToID: intPtr(row, "repond_a_id"), HasAttachments: &attached, Mail: mails[m.ID],
		}
		if named := intPtr(row, "mentionne_titulaire"); named != nil {
			mentioned := *named != 0
			message.MentionsOwner = &mentioned
		}
		facts, err := reader.message(ctx, c, core.FollowMessageFeatures{
			AuthorPersonID: m.AuthorPersonID, ChannelID: m.ChannelID, ChannelType: textValue(m.ChannelType),
		}, message)
		if err != nil {
			return nil, err
		}
		out[m.ID] = facts
	}
	return out, nil
}

func mailRowIDs(rows []map[string]any) []int64 {
	out := []int64{}
	for _, row := range rows {
		if rowString(row, "canal_type") == core.ChannelMail {
			out = append(out, mustInt(row, "id"))
		}
	}
	return out
}

// A row with no kind holds no field: it only notes a mail that could not be read again at the source.
func storedMailFacts(ctx context.Context, c *sql.Conn, messages []int64) (map[int64]*core.SourceMailFacts, error) {
	out := map[int64]*core.SourceMailFacts{}
	if len(messages) == 0 {
		return out, nil
	}
	args := make([]any, len(messages))
	for i, id := range messages {
		args[i] = id
	}
	rows, err := rowMap(ctx, c, "SELECT mm.*, l.list_id FROM message_mail mm LEFT JOIN mail_list l ON l.id=mm.mail_list_id "+
		"WHERE mm.kind IS NOT NULL AND mm.message_id IN ("+placeHolders(len(messages))+")", args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[mustInt(row, "message_id")] = mailFactsOfRow(row)
	}
	return out, nil
}

// The addresses are recipient rows and are not read here.
func mailFactsOfRow(row map[string]any) *core.SourceMailFacts {
	return &core.SourceMailFacts{
		Kind: rowString(row, "kind"), AutoSubmitted: rowString(row, "auto_submitted"),
		Precedence: rowString(row, "precedence"), ListID: rowString(row, "list_id"),
		Unsubscribe: rowString(row, "unsubscribe"), Importance: rowString(row, "importance"),
		ReadReceiptRequested: rowIntValue(row, "read_receipt_requested") != 0, DMARC: rowString(row, "dmarc"),
		NotificationReason: rowString(row, "notification_reason"), Flagged: rowIntValue(row, "flagged") != 0,
		InReplyTo: rowString(row, "in_reply_to"),
	}
}

// nil (the source does not tell) is written as NULL.
func boolPtrOrNil(v *bool) any {
	if v == nil {
		return nil
	}
	return boolToInt(*v)
}
