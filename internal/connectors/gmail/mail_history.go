// Mail discovery for a Gmail collection pass without loss: the History API gives every mail added since the last
// stored position, a backlog cursor carries what one pass could not fetch, and a history too old to resume falls
// back to a listing and says so, naming the account.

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
)

// rescuedLabels are the labels whose removal can bring back a mail the pass had to ignore (spam, trash, draft).
var rescuedLabels = []string{"SPAM", "TRASH", "DRAFT"}

// mailDiscovery is what a pass found to read, newest first, and the history position to store afterwards ("" keeps
// none).
type mailDiscovery struct {
	ids  []string
	next string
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

// discoverMails finds the mails to read: from the stored history position when there is one and it is still valid,
// else by listing down to a known mail.
func (c *Connector) discoverMails(
	ctx context.Context,
	owner core.SourceAccount,
	since string,
	pageSize int,
	known map[string]bool,
	initial bool,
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
	return mailDiscovery{ids: ids, next: c.profileHistoryID()}, nil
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
