// Reading the stored values of the follow facts (visum#807): the one reader of every place that
// resolves a follow rule, at collection, in triage and on the wake-up side.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// followFacts reads the facts over one connection.
type followFacts struct {
	activeDays int
	known      map[int64]bool // nil until first read
}

// followMessage is what a message itself holds for the facts.
type followMessage struct {
	ReceivedAt     string
	Recipients     []core.MessageRecipient
	OwnerAddresses []string
	ReplyToID      *int64
	HasAttachments *bool
	MentionsOwner  *bool
}

func newFollowFacts(ctx context.Context, c *sql.Conn) (*followFacts, error) {
	days, _, _, err := ingestSettingsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	return &followFacts{activeDays: days}, nil
}

// place reads the facts of the conversation of f, as of at.
func (r *followFacts) place(ctx context.Context, c *sql.Conn, f core.FollowMessageFeatures,
	at string) (core.FollowStoredFacts, error) {
	out := core.FollowStoredFacts{ReceivedAt: at, GroupActiveDays: r.activeDays}
	if f.ChannelID == nil {
		return out, nil
	}
	row, err := oneRow(ctx, c, "SELECT espace_id FROM canal WHERE id=?", *f.ChannelID)
	if err != nil {
		return out, err
	}
	if row != nil {
		out.SpaceID = intPtr(row, "espace_id")
	}
	if containsString(core.GroupChannelTypes, f.ChannelType) {
		row, err := oneRow(ctx, c,
			"SELECT MAX(recu_le) AS le FROM message r WHERE canal_id=? AND recu_le<=? AND "+triageReplyNamed,
			*f.ChannelID, at)
		if err != nil {
			return out, err
		}
		if row != nil {
			out.LastOwnerWriteISO = rowString(row, "le")
		}
	}
	return out, nil
}

// message reads the facts of one message: those of its conversation, its author and itself.
func (r *followFacts) message(ctx context.Context, c *sql.Conn, f core.FollowMessageFeatures,
	m followMessage) (core.FollowStoredFacts, error) {
	out, err := r.place(ctx, c, f, m.ReceivedAt)
	if err != nil {
		return out, err
	}
	out.Recipients, out.OwnerAddresses = m.Recipients, m.OwnerAddresses
	out.HasAttachments, out.MentionsOwner = m.HasAttachments, m.MentionsOwner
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

// author reads the facts of the person who wrote; an author with no record is not known.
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
	nature, err := personNatureOnConn(ctx, c, *pid)
	if err != nil {
		return err
	}
	out.AuthorNature = nature
	rows, err := rowMap(ctx, c,
		"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL ORDER BY groupe_id", *pid)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if id, ok := mapInt(row, "groupe_id"); ok {
			out.GroupIDs = append(out.GroupIDs, id)
		}
	}
	return nil
}

// triageFollowFacts reads the follow facts of every row, by message id.
func triageFollowFacts(ctx context.Context, c *sql.Conn, rows []map[string]any, common triageCommonContext,
	recipients map[int64][]core.MessageRecipient) (map[int64]core.FollowStoredFacts, error) {
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]core.FollowStoredFacts, len(rows))
	for _, row := range rows {
		m := triageRowOf(row)
		attached := rowIntValue(row, "a_pieces") != 0
		message := followMessage{
			ReceivedAt: rowString(row, "recu_le"), Recipients: recipients[m.ID], OwnerAddresses: common.ownerMail,
			ReplyToID: intPtr(row, "repond_a_id"), HasAttachments: &attached,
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

// boolPtrOrNil writes a fact the source may not tell: NULL then.
func boolPtrOrNil(v *bool) any {
	if v == nil {
		return nil
	}
	return boolToInt(*v)
}
