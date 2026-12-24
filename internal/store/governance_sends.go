// Reading the sends that wait on the owner in reports (ported from
// `assistant/noyau/depot.py` and `assistant/services_envoi_reprise.py`): the automatic
// sends not yet reported, and the uncertain reservations whose outcome is unknown.
// Strictly read-only: listing the unreported sends never marks them reported.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"
)

// UnreportedSend is one automatic send not yet reported to the owner.
type UnreportedSend struct {
	ID          int64   `json:"id"`
	At          string  `json:"at"`
	AtLocal     *string `json:"at_local"`
	MandateID   *int64  `json:"mandate_id"`
	ChannelID   *int64  `json:"channel_id"`
	MessageID   *int64  `json:"message_id"`
	Mark        *string `json:"mark"`
	Size        *int64  `json:"size"`
	MessageRef  *string `json:"message_ref"`
	Simulated   bool    `json:"simulated"`
	Http        *int64  `json:"http"`
	Channel     *string `json:"channel"`
	Mandate     *string `json:"mandate"`
	Supervision *string `json:"supervision"`
	Recipients  *string `json:"recipients"`
	Text        *string `json:"text"`
}

// UnreportedAutoResult is the read-only listing of `report deliveries`.
type UnreportedAutoResult struct {
	Unreported []UnreportedSend `json:"unreported"`
	Total      int              `json:"total"`
}

// unreportedAutoDeliveriesSQL reads the unreported automatic sends, sealed exchanges excluded (#695):
// their channel title and proposal text stay hidden.
func unreportedAutoDeliveriesSQL() string {
	return `
		SELECT e.id, e.le, e.mandat_id, e.canal_id, e.message_id, e.marque, e.taille, e.ref_message,
		       e.simule, e.http, c.titre AS canal, m.titre AS mandat, m.supervision AS supervision,
		       e.client_key_id, m.client_key_id AS mandat_client_key_id,
		       pr.destinataires, pr.texte
		FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id LEFT JOIN mandat m ON m.id=e.mandat_id
		LEFT JOIN proposition pr ON pr.id=e.proposition_id
		WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND ` +
		unsealedSendCondition("e") + ` AND NOT EXISTS
		  (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu') ORDER BY e.id`
}

// UnreportedAutoDeliveries is the read-only half of `report deliveries`: the list of the
// Python depot, cut to the sends of the call's checkpoint path, with nothing marked as reported.
func (d *DB) UnreportedAutoDeliveries(ctx context.Context, loc *time.Location) (UnreportedAutoResult, error) {
	result := UnreportedAutoResult{Unreported: []UnreportedSend{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, unreportedAutoDeliveriesSQL())
		if err != nil {
			return err
		}
		holders, err := cursorHoldersOnConn(ctx, c)
		if err != nil {
			return err
		}
		for _, row := range d.pathDeliveries(rows, holders) {
			result.Unreported = append(result.Unreported, UnreportedSend{
				ID: mustInt(row, "id"), At: rowString(row, "le"), AtLocal: localPtr(rowString(row, "le"), loc),
				MandateID: intPtr(row, "mandat_id"), ChannelID: intPtr(row, "canal_id"), MessageID: intPtr(row, "message_id"),
				Mark: textPtr(row, "marque"), Size: intPtr(row, "taille"), MessageRef: textPtr(row, "ref_message"),
				Simulated: mustInt(row, "simule") != 0, Http: intPtr(row, "http"), Channel: textPtr(row, "canal"),
				Mandate: textPtr(row, "mandat"), Supervision: textPtr(row, "supervision"),
				Recipients: textPtr(row, "destinataires"), Text: textPtr(row, "texte"),
			})
		}
		return nil
	})
	if err != nil {
		return UnreportedAutoResult{}, err
	}
	result.Total = len(result.Unreported)
	return result, nil
}

// MarkDeliveriesReported marks automatic sends as reported to the owner, each with the daily check-in link and
// without duplicate (`report deliveries` without `--reading`): one transaction for all of them.
func (d *DB) MarkDeliveriesReported(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, id := range ids {
			if _, err := linkOnConn(ctx, c, "envoi", id, "bridge", "compte_rendu", "quotidien", ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// UncertainSend is one send reservation with an unknown outcome (`delivery uncertain`).
type UncertainSend struct {
	ID          int64   `json:"id"`
	Type        string  `json:"type"`
	Operation   *string `json:"operation"`
	EventID     *int64  `json:"event_id"`
	ProposalID  *int64  `json:"proposal_id"`
	MessageID   *int64  `json:"message_id"`
	ChannelID   *int64  `json:"channel_id"`
	AtLocal     *string `json:"at_local"`
	Mode        string  `json:"mode"`
	Mark        *string `json:"mark"`
	Size        *int64  `json:"size"`
	Channel     *string `json:"channel"`
	ExternalRef string  `json:"external_ref"`
}

// UncertainResult is the answer of `delivery uncertain`.
type UncertainResult struct {
	Uncertain []UncertainSend `json:"uncertain"`
	Guidance  string          `json:"guidance"`
}

// uncertainDeliveriesSQL reads the uncertain reservations, sealed exchanges excluded (#695): their channel
// title and external reference stay hidden.
func uncertainDeliveriesSQL() string {
	return `
		SELECT e.id, e.type, e.operation, e.evenement_id, e.proposition_id, e.message_id, e.canal_id, e.le,
		       e.mode, e.marque, e.taille, c.titre AS canal, c.ref_externe
		FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
		WHERE e.simule=0 AND e.ref_message IS NULL AND e.http IS NULL AND ` +
		unsealedSendCondition("e") + ` ORDER BY e.id`
}

// UncertainDeliveries is `delivery uncertain` (envoi_incertains): reservations the agent
// must re-read in the conversation before anything else may be sent for their proposal.
func (d *DB) UncertainDeliveries(ctx context.Context, loc *time.Location) (UncertainResult, error) {
	result := UncertainResult{Uncertain: []UncertainSend{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, uncertainDeliveriesSQL())
		if err != nil {
			return err
		}
		for _, row := range rows {
			ref := []rune(rowString(row, "ref_externe"))
			if len(ref) > 40 {
				ref = ref[:40]
			}
			result.Uncertain = append(result.Uncertain, UncertainSend{
				ID: mustInt(row, "id"), Type: rowString(row, "type"), Operation: textPtr(row, "operation"),
				EventID: intPtr(row, "evenement_id"), ProposalID: intPtr(row, "proposition_id"),
				MessageID: intPtr(row, "message_id"), ChannelID: intPtr(row, "canal_id"),
				AtLocal: localPtr(rowString(row, "le"), loc), Mode: rowString(row, "mode"), Mark: textPtr(row, "marque"),
				Size: intPtr(row, "taille"), Channel: textPtr(row, "canal"), ExternalRef: string(ref),
			})
		}
		return nil
	})
	if err != nil {
		return UncertainResult{}, err
	}
	result.Guidance = "re-read the chat (read-only), the owner's calendar (for a calendar write) or their sent items and drafts (for a mail: the draft is NOT deleted after an uncertain send); if it went out: `visum delivery resolve ID --outcome sent`; otherwise `--outcome not_sent`"
	return result, nil
}
