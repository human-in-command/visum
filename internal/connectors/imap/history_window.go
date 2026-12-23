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

// windowDayMargin widens the day-granular search by one day on each side. RFC 3501 compares SINCE and BEFORE with the
// internal date disregarding its time zone, so a mail can fall on the day before, or after, its UTC day. The exact
// instant filter (messageInWindow) then decides.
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

// messageInWindow says whether a mail lies within [from, to], by its INTERNALDATE, else by its received date. A mail
// that neither date reads is kept: it is not proven outside, and a gap is never reported filled on a guess.
func messageInWindow(internal, received string, from, to time.Time) bool {
	at, err := time.Parse(internalDateLayout, internal)
	if err != nil {
		at, err = core.ParseUTC(received)
		if err != nil {
			return true
		}
	}
	at = at.UTC()
	return !at.Before(from) && !at.After(to)
}

// unreadableInWindow is the gap of a mail of folder that cannot be read, dated by its INTERNALDATE when it has one.
// false for a mail outside [from, to]: the search is by day, and its neighbours are not this window's.
func unreadableInWindow(folder, internal string, from, to time.Time) (core.CollectionGap, bool) {
	gap := core.CollectionGap{Channel: folder, Reason: core.GapUnreadableMessage}
	at, err := time.Parse(internalDateLayout, internal)
	if err != nil {
		return gap, true
	}
	if !messageInWindow(internal, "", from, to) {
		return core.CollectionGap{}, false
	}
	gap.From = core.ToUTCISO(at)
	gap.To = gap.From
	return gap, true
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

// windowFetchArgs fetches one mail with BODY.PEEK, so that no \Seen flag is set, with its FLAGS and INTERNALDATE.
func windowFetchArgs(uid int) []imapArg {
	return []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(strconv.Itoa(uid)), rawArg("(FLAGS INTERNALDATE BODY.PEEK[])")}
}

// uidFetchPeek fetches one mail by UID, with its INTERNALDATE and its flags, cut when it is too large.
func (c *imapClient) uidFetchPeek(ctx context.Context, uid int) (fetchedMail, error) {
	return fetchBounded(c.exchange(ctx), strconv.Itoa(uid), windowFetchArgs(uid))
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
	page, next, done := windowPage(uids, cursor, defaultMailTop(0)) // the page size of the pass
	prefix := VersionedFolder(folder, version)
	out := core.HistoryMailPage{Messages: []core.SourceMessage{}, Channels: []core.SourceChannel{}, Next: next, Done: done}
	seen := map[string]bool{}
	setAside := func(ref, internal string) {
		if gap, within := unreadableInWindow(folder, internal, from, to); within {
			out.Unreadable = append(out.Unreadable, ref)
			out.SetAside = append(out.SetAside, gap)
		}
	}
	for _, uid := range page {
		ref := prefix + ":" + strconv.Itoa(uid)
		mail, fetchErr := cli.uidFetchPeek(ctx, uid)
		if errors.Is(fetchErr, errUIDStale) {
			continue
		}
		if errors.Is(fetchErr, errMailUnreadable) || errors.Is(fetchErr, errFetchRefused) {
			setAside(ref, mail.internal)
			continue
		}
		if fetchErr != nil {
			return core.HistoryMailPage{}, fetchErr
		}
		msg, parseErr := a.parseFetched(ref, mail)
		if parseErr != nil {
			setAside(ref, mail.internal)
			continue
		}
		if !messageInWindow(mail.internal, msg.ReceivedAt, from, to) {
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
