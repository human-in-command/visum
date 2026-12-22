// Reads one IMAP mail folder between two instants, to fill a recorded collection gap (#773): a read-only UID SEARCH
// by day, refined on the internal date of each mail, paged by UID newest first. The helpers are pure; the adapter
// method only drives the client with them.

package imap

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// The window reader implements the port of the history backfill (#823).
var _ core.ConnectorHistoryWindow = (*Adapter)(nil)

// windowPageSize is the mail page size of the collection pass (defaultMailTop): the cursor of a page is the last UID
// it read.
const windowPageSize = 25

// windowDayMargin widens the day-granular search by one day on each side. RFC 3501 compares SINCE and BEFORE with the
// internal date disregarding its time zone, so a mail can fall on the day before, or after, its UTC day. The exact
// instant filter (internalInWindow) then decides.
const windowDayMargin = 1

// imapDayLayout is an IMAP date (RFC 3501 date-text): its day of the month is not padded.
const imapDayLayout = "2-Jan-2006"

// internalDateLayout is an IMAP INTERNALDATE: its day of the month may be space-padded.
const internalDateLayout = "_2-Jan-2006 15:04:05 -0700"

// windowBounds parses the two instants of a window, in UTC. The window is inclusive at both ends.
func windowBounds(fromISO, toISO string) (time.Time, time.Time, error) {
	from, errFrom := core.ParseUTC(fromISO)
	to, errTo := core.ParseUTC(toISO)
	if errFrom != nil || errTo != nil || to.Before(from) {
		return time.Time{}, time.Time{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "invalid history window"}
	}
	return from.UTC(), to.UTC(), nil
}

// windowSearchArgs is the day-granular search of a window: UID SEARCH SINCE <day of from> BEFORE <day after to>,
// widened by windowDayMargin on each side.
func windowSearchArgs(from, to time.Time) []imapArg {
	since := from.UTC().AddDate(0, 0, -windowDayMargin)
	before := to.UTC().AddDate(0, 0, 1+windowDayMargin)
	return []imapArg{
		rawArg("SINCE"), rawArg(since.Format(imapDayLayout)),
		rawArg("BEFORE"), rawArg(before.Format(imapDayLayout)),
	}
}

// parseWindowCursor reads the cursor of a page: the UID the previous page stopped on, 0 for the first page.
func parseWindowCursor(suite string) (int, error) {
	if suite == "" {
		return 0, nil
	}
	uid, err := strconv.Atoi(suite)
	if !isDigits(suite) || err != nil || uid <= 0 {
		return 0, &core.ConnectorError{Code: core.CodeExternal, Reason: "invalid history window cursor"}
	}
	return uid, nil
}

// windowPage picks the next page of the candidate UIDs: the newest first, strictly older than cursor (0: none yet).
// next is the UID the page stops on; done says nothing older is left after it, and then next is "".
func windowPage(uids []int, cursor, size int) (page []int, next string, done bool) {
	var older []int
	for _, uid := range uids {
		if cursor == 0 || uid < cursor {
			older = append(older, uid)
		}
	}
	slices.Sort(older)
	slices.Reverse(older)
	if len(older) <= size {
		return older, "", true
	}
	page = older[:size]
	return page, strconv.Itoa(page[size-1]), false
}

// internalInWindow says whether an INTERNALDATE of the server lies within [from, to]. A date that does not read is
// not taken for an inside one.
func internalInWindow(internal string, from, to time.Time) bool {
	at, err := time.Parse(internalDateLayout, internal)
	if err != nil {
		return false
	}
	at = at.UTC()
	return !at.Before(from) && !at.After(to)
}

// internalDateOf reads the INTERNALDATE of one FETCH response, "" when the response carries none.
func internalDateOf(text string) string {
	const key = `INTERNALDATE "`
	idx := strings.Index(strings.ToUpper(text), key)
	if idx < 0 {
		return ""
	}
	rest := text[idx+len(key):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// windowFetchArgs fetches one mail with BODY.PEEK, so that no \Seen flag is set, and its INTERNALDATE.
func windowFetchArgs(uid int) []imapArg {
	return []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(strconv.Itoa(uid)), rawArg("(INTERNALDATE BODY.PEEK[])")}
}

// uidFetchPeek fetches one mail by UID, with its INTERNALDATE ("" when the server gave none).
func (c *imapClient) uidFetchPeek(ctx context.Context, uid int) ([]byte, string, error) {
	status, lines, err := c.run(ctx, windowFetchArgs(uid)...)
	if err != nil {
		return nil, "", err
	}
	if status.kind != "OK" {
		return nil, "", errUIDStale
	}
	for _, line := range lines {
		upper := strings.ToUpper(line.text)
		if strings.HasPrefix(upper, "* ") && strings.Contains(upper, "FETCH") && len(line.literals) > 0 {
			return line.literals[len(line.literals)-1], internalDateOf(line.text), nil
		}
	}
	return nil, "", errUIDStale
}

// PageHistoryWindow reads one page of the mails of folder received within [fromISO, toISO], newest first, read-only.
// suite is the Next of the previous page ("" for the first one). A folder that cannot be opened is an error, never an
// empty window: the gap would otherwise be taken for filled.
func (a *Adapter) PageHistoryWindow(ctx context.Context, folder, fromISO, toISO, suite string) (core.HistoryMailPage, error) {
	from, to, err := windowBounds(fromISO, toISO)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	cursor, err := parseWindowCursor(suite)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	defer cli.logout(ctx)

	version, err := cli.examine(ctx, folder)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			return core.HistoryMailPage{}, &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: a.tr.T("msg.imap_connecteur.folder_inaccessible", core.StringParam("folder", folder)), //nolint:misspell // catalogue key shared with Python
			}
		}
		return core.HistoryMailPage{}, err
	}
	uids, err := cli.uidSearch(ctx, windowSearchArgs(from, to)...)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	page, next, done := windowPage(uids, cursor, windowPageSize)
	prefix := VersionedFolder(folder, version)
	out := core.HistoryMailPage{Messages: []core.SourceMessage{}, Channels: []core.SourceChannel{}, Next: next, Done: done}
	seen := map[string]bool{}
	for _, uid := range page {
		raw, internal, fetchErr := cli.uidFetchPeek(ctx, uid)
		if fetchErr != nil {
			if errors.Is(fetchErr, errUIDStale) {
				continue
			}
			return core.HistoryMailPage{}, fetchErr
		}
		if !internalInWindow(internal, from, to) {
			continue
		}
		msg, parseErr := ParseMessage(prefix+":"+strconv.Itoa(uid), raw, []string{a.cfg.fromEmail}, a.clock.Now())
		if parseErr != nil {
			continue
		}
		out.Messages = append(out.Messages, msg)
		if !seen[msg.ChannelRef] {
			seen[msg.ChannelRef] = true
			out.Channels = append(out.Channels, buildMailChannel(msg))
		}
	}
	return out, nil
}
