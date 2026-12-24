// Agenda blocks read (ported from `cmd_blocs` and `_rendre_bloc` of
// `assistant/services_agenda.py`): the owner's blocks and their links to the official invitations,
// which ones are to be proposed for removal, and candidate invitations for the unlinked. Strictly
// read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// AgendaBlockInvitationRef is the invitation one block link names.
type AgendaBlockInvitationRef struct {
	ID          int64   `json:"id"`
	Subject     *string `json:"subject"`
	StartLocal  *string `json:"start_local"`
	OwnerAnswer *string `json:"owner_answer"`
	Cancelled   bool    `json:"cancelled"`
}

// AgendaBlockLinkLine is one block-to-invitation link as `agenda blocks` shows it.
type AgendaBlockLinkLine struct {
	Link              int64                    `json:"link"`
	Status            string                   `json:"status"`
	RemovalProposedAt *string                  `json:"removal_proposed_at"`
	RemovedAt         *string                  `json:"removed_at"`
	Reason            *string                  `json:"reason"`
	Invitation        AgendaBlockInvitationRef `json:"invitation"`
	ToProposeRemoval  bool                     `json:"to_propose_for_removal"`
	Remark            string                   `json:"remark"`
}

// AgendaCandidateLine is one overlapping official invitation candidate for an unlinked block.
type AgendaCandidateLine struct {
	ID          int64   `json:"id"`
	Subject     *string `json:"subject"`
	StartLocal  *string `json:"start_local"`
	Organizer   *string `json:"organizer"`
	OwnerAnswer *string `json:"owner_answer"`
}

// AgendaBlockLine is one block as `agenda blocks` shows it.
type AgendaBlockLine struct {
	ID                        int64                 `json:"id"`
	Subject                   *string               `json:"subject"`
	StartLocal                *string               `json:"start_local"`
	EndLocal                  *string               `json:"end_local"`
	Cancelled                 bool                  `json:"cancelled"`
	Links                     []AgendaBlockLinkLine `json:"links"`
	ToProposeRemoval          bool                  `json:"to_propose_for_removal"`
	WithoutOfficialInvitation bool                  `json:"no_official_invitation,omitempty"`
	CandidateInvitations      []AgendaCandidateLine `json:"candidate_invitations,omitempty"`
}

// AgendaBlocksResult is the answer of `agenda blocks`.
type AgendaBlocksResult struct {
	Total                     int               `json:"total"`
	ToProposeRemoval          int               `json:"to_propose_for_removal"`
	WithoutOfficialInvitation int               `json:"without_official_invitation"`
	Blocks                    []AgendaBlockLine `json:"blocks"`
	Rule                      string            `json:"rule"`
}

const agendaBlocksRule = "a block linked to the official invitation that replaces it is proposed for removal (risk of duplicate); a block without a link waits for its invitation"

// AgendaBlocks is `agenda blocks` (`cmd_blocs`): today's blocks by default, every block with all.
func (d *DB) AgendaBlocks(ctx context.Context, nowISO string, all bool, loc *time.Location) (AgendaBlocksResult, error) {
	result := AgendaBlocksResult{Blocks: []AgendaBlockLine{}, Rule: agendaBlocksRule}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		startISO := "1970-01-01T00:00:00Z"
		if !all {
			dayStart, _, err := core.DaysWindow(nowISO, 1, 0, loc)
			if err != nil {
				return err
			}
			startISO = dayStart
		}
		_, endISO, err := core.DaysWindow(nowISO, 3650, 0, loc)
		if err != nil {
			return err
		}
		events, err := agendaEventsQuery(ctx, c, startISO, endISO, nowISO, false, loc)
		if err != nil {
			return err
		}
		linked, err := agendaLinkedPairsOnConn(ctx, c)
		if err != nil {
			return err
		}
		for _, ev := range events {
			if !ev.Block {
				continue
			}
			line, err := renderAgendaBlock(ctx, c, ev, events, linked, loc)
			if err != nil {
				return err
			}
			if line.ToProposeRemoval {
				result.ToProposeRemoval++
			}
			if line.WithoutOfficialInvitation {
				result.WithoutOfficialInvitation++
			}
			result.Blocks = append(result.Blocks, line)
		}
		result.Total = len(result.Blocks)
		return nil
	})
	if err != nil {
		return AgendaBlocksResult{}, err
	}
	return result, nil
}

func renderAgendaBlock(ctx context.Context, c *sql.Conn, block core.AgendaEvent, all []core.AgendaEvent, linked [][2]int64, loc *time.Location) (AgendaBlockLine, error) {
	line := AgendaBlockLine{
		ID: block.ID, Subject: block.Subject, StartLocal: localPtr(block.StartISO, loc),
		EndLocal: localPtr(block.EndISO, loc), Cancelled: block.Cancelled, Links: []AgendaBlockLinkLine{},
	}
	linkRows, err := rowMap(ctx, c, "SELECT * FROM agenda_lien WHERE bloc_evenement_id=? ORDER BY id", block.ID)
	if err != nil {
		return line, err
	}
	propose := false
	for _, linkRow := range linkRows {
		invitationID, _ := mapInt(linkRow, "invitation_evenement_id")
		invitationRow, err := oneRow(ctx, c, "SELECT * FROM evenement WHERE id=?", invitationID)
		if err != nil {
			return line, err
		}
		var invitation core.AgendaEvent
		if invitationRow != nil {
			invitation = eventOfRow(invitationRow)
			if invitation.Subject, err = shownEventSubject(ctx, c, invitationID, invitation.Subject); err != nil {
				return line, err
			}
		}
		toPropose, remark := core.AgendaBlockToProposeForRemoval(
			textPtr(linkRow, "retire_le") != nil, textPtr(linkRow, "retrait_propose_le") != nil,
			invitation.Cancelled, invitation.OwnerAnswer, block.Cancelled)
		propose = propose || toPropose
		reason := textPtr(linkRow, "raison")
		seal, err := agendaSealOnConn(ctx, c)
		if err != nil {
			return line, err
		}
		if closed, err := seal.closesOnConn(ctx, c, invitationID); err != nil {
			return line, err
		} else if closed {
			reason = nil
		}
		line.Links = append(line.Links, AgendaBlockLinkLine{
			Link: mustInt(linkRow, "id"), Status: rowString(linkRow, "statut"),
			RemovalProposedAt: localPtr(rowString(linkRow, "retrait_propose_le"), loc),
			RemovedAt:         localPtr(rowString(linkRow, "retire_le"), loc),
			Reason:            reason,
			Invitation: AgendaBlockInvitationRef{
				ID: invitationID, Subject: invitation.Subject,
				StartLocal: localPtr(invitation.StartISO, loc), OwnerAnswer: invitation.OwnerAnswer,
				Cancelled: invitation.Cancelled,
			},
			ToProposeRemoval: toPropose, Remark: remark,
		})
	}
	line.ToProposeRemoval = propose
	if len(linkRows) == 0 {
		line.WithoutOfficialInvitation = true
		line.CandidateInvitations = []AgendaCandidateLine{}
		overlaps, err := core.OverlapsWith(block, all, linked, loc)
		if err != nil {
			return line, err
		}
		for _, overlap := range overlaps {
			candidate := overlap.Event
			if candidate.Block || candidate.IsOrganizer {
				continue
			}
			line.CandidateInvitations = append(line.CandidateInvitations, AgendaCandidateLine{
				ID: candidate.ID, Subject: candidate.Subject, StartLocal: localPtr(candidate.StartISO, loc),
				Organizer: candidate.OrganizerName, OwnerAnswer: candidate.OwnerAnswer,
			})
		}
	}
	return line, nil
}
