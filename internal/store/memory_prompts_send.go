// Deterministic memory prompts at the end of a real send (ported from `pour_envoi` of
// `assistant/services_memory_prompts.py`): the people the send went to and the author of the message it answers, the
// topic of that message (or of the pre-flight when there is none), and whether a dated follow-up is set. It differs
// from `pour_reveil`: the recipients count, unqualified people can be left out, and raw addresses are prompted too.
// Strictly read-only; the owner's notes chat prompts nothing.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// MemoryPromptsSend is a send whose prompts are computed. MessageID is the message it answers (nil for a first
// message); Preflight says a pre-flight stands behind it, with its creation instant and declared topic. RecipientIDs
// are the people it went to, RawRecipients the addresses without a person record. ExcludeUnqualified leaves out the
// unqualified people, when the send already owes their qualification.
type MemoryPromptsSend struct {
	ChannelType        string
	MessageID          *int64
	Preflight          bool
	PreflightCreatedAt string
	PreflightTopicID   *int64
	RecipientIDs       []int64
	RawRecipients      []string
	ExcludeUnqualified bool
	Now                string
}

// MemoryPromptsForSend computes the trailing `memory_prompts` block of a real send (`pour_envoi`). It answers
// (empty, false, nil) when nothing is prompted. The caller leaves a dry run out.
func (d *DB) MemoryPromptsForSend(ctx context.Context, in MemoryPromptsSend, tr *core.Translator) (core.OrderedObject,
	bool, error) {
	if in.ChannelType == core.ChannelNotes {
		return core.OrderedObject{}, false, nil
	}
	var out core.OrderedObject
	var hasBlock bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		out, hasBlock, err = d.sendPromptsOnConn(ctx, c, in, ruleTranslator(tr))
		return err
	})
	return out, hasBlock, err
}

// sendPromptsOnConn reads the message the send answers again, then gathers the four kinds of lines.
func (d *DB) sendPromptsOnConn(ctx context.Context, c *sql.Conn, in MemoryPromptsSend, tr *core.Translator) (core.OrderedObject,
	bool, error) {
	var fresh map[string]any
	if in.MessageID != nil {
		var err error
		if fresh, err = oneRow(ctx, c, readableMessageByIDSQL(), *in.MessageID); err != nil {
			return core.OrderedObject{}, false, err
		}
	}
	ids := append([]int64{}, in.RecipientIDs...)
	since := in.Now
	rows := []map[string]any{}
	if fresh != nil {
		if author := intPtr(fresh, "auteur_personne_id"); author != nil {
			ids = append(ids, *author)
		}
		fresh["canal_type"] = in.ChannelType
		rows = append(rows, fresh)
	}
	switch {
	case fresh != nil && rowString(fresh, "recu_le") != "":
		since = rowString(fresh, "recu_le")
	case in.Preflight && in.PreflightCreatedAt != "":
		since = in.PreflightCreatedAt
	}
	unqualified, durable, err := sendPromptPeopleLines(ctx, c, ids, since, in.ExcludeUnqualified, tr)
	if err != nil {
		return core.OrderedObject{}, false, err
	}
	if !in.ExcludeUnqualified {
		unqualified = append(unqualified, rawAddressLines(in.RawRecipients, tr)...)
	}
	unlinked, err := d.memoryPromptUnlinkedTopicLines(ctx, c, rows, tr)
	if err != nil {
		return core.OrderedObject{}, false, err
	}
	if len(rows) == 0 && in.Preflight && in.PreflightTopicID == nil {
		unlinked = append(unlinked, core.UnlinkedTopicPreflightLine(tr))
	}
	followUps := []string{}
	if fresh != nil {
		if followUps, err = memoryPromptFollowUpLines(ctx, c, rows, tr); err != nil {
			return core.OrderedObject{}, false, err
		}
	}
	out, hasBlock := core.AssembleMemoryPrompts(unqualified, durable, unlinked, followUps)
	return out, hasBlock, nil
}

// sendPromptPeopleLines are the unqualified and durable-fact lines of the people of a send, each once in first-seen
// order (`_lignes_personnes`). excludeUnqualified leaves the unqualified lines out.
func sendPromptPeopleLines(ctx context.Context, c *sql.Conn, ids []int64, since string, excludeUnqualified bool,
	tr *core.Translator) ([]string, []string, error) {
	unqualified, durable := []string{}, []string{}
	seen := map[int64]bool{}
	for _, pid := range ids {
		if seen[pid] {
			continue
		}
		seen[pid] = true
		pe, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", pid)
		if err != nil {
			return nil, nil, err
		}
		if pe == nil || mustInt(pe, "est_titulaire") != 0 || rowString(pe, "archive_le") != "" ||
			rowString(pe, "nature") == "machine" || rowString(pe, "nature") == "liste" {
			continue
		}
		name, slug := rowString(pe, "nom"), rowString(pe, "slug")
		if !excludeUnqualified {
			qualified, err := isMemoryPromptPersonQualified(ctx, c, pe)
			if err != nil {
				return nil, nil, err
			}
			if !qualified {
				unqualified = append(unqualified, core.UnqualifiedPersonLine(tr, pid, name, slug))
			}
		}
		noRecent, err := hasNoRecentFactOrNote(ctx, c, pid, since)
		if err != nil {
			return nil, nil, err
		}
		if noRecent {
			durable = append(durable, core.DurableFactLine(tr, pid, name, slug))
		}
	}
	return unqualified, durable, nil
}

// rawAddressLines are the addresses of a send without a person record, each once, still to qualify.
func rawAddressLines(raw []string, tr *core.Translator) []string {
	lines := []string{}
	seen := map[string]bool{}
	for _, address := range raw {
		if seen[address] {
			continue
		}
		seen[address] = true
		if trimmed := strings.TrimSpace(address); trimmed != "" {
			lines = append(lines, core.UnqualifiedRawLine(tr, trimmed))
		}
	}
	return lines
}
