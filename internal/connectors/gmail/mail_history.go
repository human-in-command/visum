// Mail discovery for a Gmail collection pass without loss: the History API gives every mail added since the last
// stored position, a backlog cursor carries what one pass could not fetch, and a history too old to resume falls
// back to a listing and says so, naming the account. What the listing skips is recorded as a gap (#766), over a
// window that holds the skipped mails.

package gmail

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxHistoryPages = 200
	maxListPages    = 40
	maxBacklog      = 2000
	historyPageSize = 500

	cursorHistory = "historique"
	cursorBacklog = "mails_en_attente"
	// cursorPositionAt is the instant of the pass that stored the history position: what a gap skipped came after it.
	cursorPositionAt = "mails_position_at"

	// mailGapChannel is the only mail folder of the pass and of its gaps: every mail but drafts, spam and trash.
	mailGapChannel = "mails"
)

// rescuedLabels are the labels whose removal can bring back a mail the pass had to ignore (spam, trash, draft).
var rescuedLabels = []string{"SPAM", "TRASH", "DRAFT"}

// mailDiscovery is what a pass found to read, newest first, and the history position to store afterwards ("" keeps
// none). cut says the listing reached its cap: mails older than the listed ones were skipped.
type mailDiscovery struct {
	ids  []string
	next string
	cut  bool
}

type historyRecord struct {
	ID            string `json:"id"`
	MessagesAdded []struct {
		Message historyMessage `json:"message"`
	} `json:"messagesAdded"`
	LabelsRemoved []struct {
		Message  historyMessage `json:"message"`
		LabelIDs []string       `json:"labelIds"`
	} `json:"labelsRemoved"`
}

type historyMessage struct {
	ID string `json:"id"`
}

// mailIDs are the mails this record adds or gives back.
func (r historyRecord) mailIDs() []string {
	var ids []string
	for _, added := range r.MessagesAdded {
		ids = append(ids, added.Message.ID)
	}
	for _, removed := range r.LabelsRemoved {
		if hasAnyLabel(removed.LabelIDs, rescuedLabels...) {
			ids = append(ids, removed.Message.ID)
		}
	}
	return ids
}

// passTimes dates a gap: positionAt is when the stored history position was taken ("" when unknown), passAt the
// instant of this pass.
type passTimes struct {
	positionAt string
	passAt     string
}

// discoverMails finds the mails to read: from the stored history position when there is one and it is still valid,
// else by listing down to a known mail.
func (c *Connector) discoverMails(
	ctx context.Context,
	owner core.SourceAccount,
	since string,
	pageSize int,
	known map[string]bool,
	initial bool,
	times passTimes,
	out *core.Collection,
) (mailDiscovery, error) {
	if since != "" {
		found, err := c.historySince(ctx, since)
		if err == nil || !hasStatus(err, http.StatusNotFound) {
			return found, err
		}
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.history_expired",
			core.StringParam("account", owner.Mail),
		))
		out.Gaps = append(out.Gaps, core.CollectionGap{
			Channel: mailGapChannel, From: times.positionAt, To: times.passAt, Reason: core.GapHistoryExpired,
		})
	}
	ids, truncated, err := c.listNewMailIDs(ctx, pageSize, known, initial)
	if err != nil {
		return mailDiscovery{}, err
	}
	if truncated {
		out.Warnings = append(out.Warnings, c.environment.Translator.T(
			"msg.gmail_connecteur.too_many_new",
			core.StringParam("account", owner.Mail),
			core.IntParam("n", int64(len(ids))),
		))
	}
	return mailDiscovery{ids: ids, next: c.profileHistoryID(), cut: truncated}, nil
}

// oldestListedKept is the oldest listed mail the pass read or kept for later. queue starts with the listed ones,
// newest first; the pass read the first cut of them and keeps maxBacklog more. "" when nothing was listed.
func oldestListedKept(queue []string, listed, cut int) string {
	kept := min(listed, cut+maxBacklog)
	if kept == 0 {
		return ""
	}
	return queue[kept-1]
}

// cutListingGap is the window a listing cut by its cap did not reach. It ends at oldest, the oldest listed mail still
// held: every skipped mail is older. An end that cannot be read is the pass instant, wider but never short. The start
// is left to the store when unknown or not before the end, rather than naming mails that were read.
func (c *Connector) cutListingGap(ctx context.Context, oldest string, times passTimes) (core.CollectionGap, error) {
	gap := core.CollectionGap{Channel: mailGapChannel, To: times.passAt, Reason: core.GapPageLimit}
	if oldest != "" {
		raw, err := c.readRawMail(ctx, oldest, "minimal")
		if endsPass(ctx, err) {
			return core.CollectionGap{}, err
		}
		if err == nil && raw.InternalDate != "" {
			gap.To = internalDateUTC(raw.InternalDate)
		}
	}
	if times.positionAt < gap.To {
		gap.From = times.positionAt
	}
	return gap, nil
}

// historySince lists the mails added (or given back from spam, trash or drafts) after the history position since.
func (c *Connector) historySince(ctx context.Context, since string) (mailDiscovery, error) {
	var ids []string
	next, page := since, ""
	for range maxHistoryPages {
		params := url.Values{
			"startHistoryId": {since},
			"maxResults":     {strconv.Itoa(historyPageSize)},
			"historyTypes":   {"messageAdded", "labelRemoved"},
		}
		if page != "" {
			params.Set("pageToken", page)
		}
		var list struct {
			History       []historyRecord `json:"history"`
			NextPageToken string          `json:"nextPageToken"`
			HistoryID     string          `json:"historyId"`
		}
		if err := c.api.get(ctx, "/history?"+params.Encode(), &list); err != nil {
			return mailDiscovery{}, err
		}
		for _, record := range list.History {
			ids = append(ids, record.mailIDs()...)
			next = cmp.Or(record.ID, next)
		}
		page = list.NextPageToken
		if page == "" {
			next = cmp.Or(list.HistoryID, next)
			break
		}
	}
	slices.Reverse(ids)
	return mailDiscovery{ids: ids, next: next}, nil
}

// queueMails orders what to read: the new mails first, then the backlog of earlier passes, each once, none known.
func queueMails(found, backlog []string, known map[string]bool) []string {
	queue := make([]string, 0, len(found)+len(backlog))
	queued := map[string]bool{}
	for _, list := range [][]string{found, backlog} {
		for _, id := range list {
			if id != "" && !known[id] && !queued[id] {
				queued[id] = true
				queue = append(queue, id)
			}
		}
	}
	return queue
}

// capBacklog keeps the first maxBacklog ids and tells how many had to be dropped.
func capBacklog(backlog []string) (kept []string, dropped int) {
	if len(backlog) <= maxBacklog {
		return backlog, 0
	}
	return backlog[:maxBacklog], len(backlog) - maxBacklog
}
