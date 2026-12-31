package store

import (
	"context"
	"database/sql"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const laterReplySQL = "SELECT e.le, e.proposition_id FROM proposition p " +
	"JOIN envoi e ON e.message_id=p.message_id OR e.proposition_id IN " +
	"(SELECT o.id FROM proposition o WHERE o.message_id=p.message_id) " +
	"WHERE p.id=? AND e.proposition_id IS NOT p.id AND e.simule=0 AND e.type IN ('message','mail') " +
	"AND ((e.http IS NULL AND e.ref_message IS NOT NULL) OR e.http<300) " +
	"AND e.le >= (SELECT MAX(r.cree_le) FROM reponse_titulaire r WHERE r.proposition_id=p.id) " + //nolint:misspell // stored table name
	"ORDER BY e.le DESC, e.id DESC LIMIT 1"

func laterReplyOnConn(ctx context.Context, c *sql.Conn, proposalID int64) (*core.LaterReply, error) {
	row, err := oneRow(ctx, c, laterReplySQL, proposalID)
	if err != nil {
		return nil, err
	}
	if row != nil {
		return &core.LaterReply{At: rowString(row, "le"), ProposalID: intPtr(row, "proposition_id")}, nil
	}
	return unnamedReplyOnConn(ctx, c, proposalID)
}

const decidedUnsentSQL = "SELECT p.canal_id, k.type, MAX(r.cree_le) AS decided FROM proposition p " +
	"JOIN canal k ON k.id=p.canal_id JOIN reponse_titulaire r ON r.proposition_id=p.id " + //nolint:misspell // stored table name
	"WHERE p.id=? AND p.etat IN ('ouverte','decidee') GROUP BY p.id"

func unnamedReplyOnConn(ctx context.Context, c *sql.Conn, proposalID int64) (*core.LaterReply, error) {
	row, err := oneRow(ctx, c, decidedUnsentSQL, proposalID)
	if err != nil || row == nil {
		return nil, err
	}
	replies, err := draftRepliesOnConn(ctx, c, proposalID, mustInt(row, "canal_id"))
	if err != nil {
		return nil, err
	}
	byOwner := slices.DeleteFunc(replies, func(r core.ProposalReply) bool {
		return r.By != "titulaire" //nolint:misspell // stored sender
	})
	reply := core.LatestReplyAfter(byOwner, rowString(row, "decided"))
	if reply == nil {
		return nil, nil
	}
	return &core.LaterReply{At: reply.At, Owner: true, Group: core.GroupChannel(rowString(row, "type"))}, nil
}

func (d *DB) LaterReply(ctx context.Context, proposalID int64) (reply *core.LaterReply, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		reply, err = laterReplyOnConn(ctx, c, proposalID)
		return err
	})
	return reply, err
}
