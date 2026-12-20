// The new mails of a pass (ported from `_collecter_mails` of `assistant/connecteurs/m365/connecteur.py`): from the most
// recent down to a known mail, or to the instant everything is known up to. A pass that is cut before that says so, and
// the next ones read what is left under the oldest mail it saw: no mail is ever skipped in silence.

package m365

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// The bounds of a pass.
const (
	defaultMailLimit = 25
	maxMailLimit     = 1000 // the largest page Graph gives
	maxMailPages     = 10   // for each of the two readings: the top of the list, then what was left
	maxSeenMails     = 500  // at least what one pass can read
	maxSkippedPages  = 400  // without the filter: the pages read again to find where to resume
	backlogDays      = 30   // without a known instant: how far under the oldest mail read
)

// The cursors of the mails, shared with Python.
const (
	cursorSeen   = "mails_vus"
	cursorResume = "mails_reprise"
	cursorJunk   = "mails_indesirables" //nolint:misspell // stored name, shared with Python
)

// mailResume says where the reading stands: everything received up to Covered is known, and what is between it and
// Before, when that one is set, is still to read.
type mailResume struct {
	Covered string `json:"jusqu_a,omitempty"`
	Before  string `json:"avant,omitempty"`
}

// mailRun is what a reading of the list gave. It is not complete when it stopped before what is known, at the bound or
// on the failure of a page.
type mailRun struct {
	mails       []graphMail
	complete    bool
	interrupted error
}

// mailPass reads the mails of one pass.
type mailPass struct {
	*pass
	found   *core.Collection
	initial bool
	seenIDs []string
	seen    map[string]bool
	resume  mailResume
}

// collectMails is the section of the mails.
func collectMails(ctx context.Context, p *pass, found *core.Collection) (bool, error) {
	seen, stored := cursor[[]string](p.request.Cursors, cursorSeen)
	resume, _ := cursor[mailResume](p.request.Cursors, cursorResume)
	m := &mailPass{pass: p, found: found, initial: !stored, seenIDs: seen, seen: set(seen), resume: resume}
	// Before the mails: one that leaves junk between the two readings is seen by one or by the other.
	junk, err := m.followJunk(ctx)
	if err != nil {
		return false, err
	}
	run, err := m.readNew(ctx)
	if err != nil {
		return false, err
	}
	run.mails = appendNew(run.mails, junk.recovered)
	if junk.folders != nil {
		junk.memory.add(run.mails, junk.folders)
	}
	given, err := m.give(ctx, run.mails)
	if err != nil {
		return false, err
	}
	if err := setCursor(found.Cursors, cursorJunk, junk.memory.bounded(maxFollowedJunk)); err != nil {
		return false, err
	}
	// A mail left out is not seen: a draft that is sent, or junk that is taken out, must be able to come back.
	if err := setCursor(found.Cursors, cursorSeen, m.nextSeen(run.mails, given)); err != nil {
		return false, err
	}
	return m.initial, m.saveResume(run, len(given))
}

// readNew reads the top of the list, then what the previous passes left. resume.Before moves with it.
func (m *mailPass) readNew(ctx context.Context) (mailRun, error) {
	limit := min(max(cmp.Or(m.request.MailLimit, defaultMailLimit), 1), maxMailLimit)
	base := fmt.Sprintf("/me/messages?$top=%d&$orderby=receivedDateTime%%20desc&$select=%s", limit, mailFields)
	run, err := m.readPages(ctx, func() ([]graphMail, string, error) {
		return getPage[graphMail](ctx, m.graph, base, nil)
	}, m.seen, m.initial)
	if err != nil {
		return mailRun{}, err
	}
	_, newest := receivedBounds(run.mails)
	left := m.resume.Before
	switch {
	case !run.complete: // this gap holds the one of a previous pass, which is older
		oldest, _ := receivedBounds(run.mails)
		m.resume.Before = cmp.Or(oldest, left)
	case left != "" && !m.initial:
		backlog, err := m.readPages(ctx, func() ([]graphMail, string, error) { return m.pageBefore(ctx, base, left) }, nil, false)
		if endsPass(ctx, err) {
			return mailRun{}, err
		}
		if err != nil {
			backlog = mailRun{interrupted: err}
		}
		if !backlog.complete {
			oldest, _ := receivedBounds(backlog.mails)
			m.resume.Before = cmp.Or(oldest, left)
		}
		run = mailRun{mails: appendNew(run.mails, backlog.mails), complete: backlog.complete, interrupted: backlog.interrupted}
	}
	if run.complete {
		m.resume = mailResume{Covered: latest(m.resume.Covered, newest)}
	}
	return run, nil
}

// readPages follows the list from its first page, whose failure goes up, down to a mail of known or to the instant
// everything is known up to. The failure of a later page ends the reading on what was read.
func (m *mailPass) readPages(ctx context.Context, firstPage func() ([]graphMail, string, error), known map[string]bool,
	onePage bool) (mailRun, error) {
	page, next, err := firstPage()
	if err != nil {
		return mailRun{}, err
	}
	run := mailRun{mails: page}
	for read := 1; run.interrupted == nil; read++ {
		if onePage || next == "" || m.reaches(page, known) {
			run.complete = true
			return run, nil
		}
		if read == maxMailPages {
			return run, nil
		}
		page, next, run.interrupted = getPage[graphMail](ctx, m.graph, next, nil)
		if endsPass(ctx, run.interrupted) {
			return mailRun{}, run.interrupted
		}
		run.mails = append(run.mails, page...)
	}
	return run, nil
}

// reaches says whether a page joins what is known.
func (m *mailPass) reaches(page []graphMail, known map[string]bool) bool {
	for _, mail := range page {
		if known[mail.ID] {
			return true
		}
	}
	oldest, _ := receivedBounds(page)
	return m.resume.Covered != "" && oldest != "" && !instant(oldest).After(instant(m.resume.Covered))
}

// pageBefore is the first page of the mails received at before or earlier. Where Graph refuses the filter, the list is
// read again from its top, down to the page that reaches this instant.
func (m *mailPass) pageBefore(ctx context.Context, base, before string) ([]graphMail, string, error) {
	page, next, err := getPage[graphMail](ctx, m.graph, base+"&$filter=receivedDateTime%20le%20"+escapeID(before), nil)
	if !hasStatus(err, http.StatusBadRequest) {
		return page, next, err
	}
	page, next, err = getPage[graphMail](ctx, m.graph, base, nil)
	for skipped := 0; err == nil && skipped < maxSkippedPages; skipped++ {
		if len(page) == 0 || next == "" || !instant(page[len(page)-1].ReceivedAt).After(instant(before)) {
			break
		}
		page, next, err = getPage[graphMail](ctx, m.graph, next, nil)
	}
	return page, next, err
}

// give puts the mails to keep in what the pass found, and says which.
func (m *mailPass) give(ctx context.Context, mails []graphMail) (map[string]bool, error) {
	known := m.seen
	if m.initial {
		known = nil
	}
	kept, err := m.keep(ctx, mails, known)
	if err != nil {
		return nil, err
	}
	given := map[string]bool{}
	for _, mail := range kept {
		details, err := m.details(ctx, mail.graphMail)
		if err != nil {
			return nil, err
		}
		m.found.Messages = append(m.found.Messages, mail.message(m.owner, mail.sent, details))
		m.found.Channels = append(m.found.Channels, mail.channel())
		given[mail.ID] = true
	}
	return given, nil
}

// channel is the conversation of the mail, with the people of this mail.
func (m graphMail) channel() core.SourceChannel {
	people := slices.Concat(m.To, m.Cc)
	if m.From != nil {
		people = slices.Insert(people, 0, *m.From)
	}
	members, seen := []core.SourcePerson{}, map[string]bool{}
	for _, person := range people {
		key := strings.ToLower(cmp.Or(person.Address.Address, person.Address.Name))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		members = append(members, core.SourcePerson{Name: person.Address.Name, Mail: person.Address.Address})
	}
	return core.SourceChannel{Ref: m.channelRef(), Type: core.ChannelMail, Title: m.Subject, Members: members}
}

// details reads the event of an invitation and the attachments. A mail is given without what could not be read.
func (m *mailPass) details(ctx context.Context, mail graphMail) (mailDetails, error) {
	var details mailDetails
	if mail.meetingType() != "" {
		// Asked apart: an `$expand` of it in the list fails on ordinary mails.
		var event graphEventID
		err := m.graph.get(ctx, "/me/messages/"+escapeID(mail.ID)+"/microsoft.graph.eventMessage/event?$select=id,iCalUId",
			nil, &event)
		if endsPass(ctx, err) {
			return mailDetails{}, err
		}
		if err == nil {
			details.event = &event
		}
	}
	if !mail.needsAttachments() {
		return details, nil
	}
	attachments, err := m.rawAttachments(ctx, mail.ID)
	if endsPass(ctx, err) {
		return mailDetails{}, err
	}
	if err != nil {
		m.warn("msg.m365_connecteur.mail_attachments_unreadable", //nolint:misspell // catalogue key shared with Python
			core.StringParam("mail", wire.TruncateRunes(mail.ID, 12)), core.StringParam("error", err.Error()))
		return details, nil
	}
	details.attachments, details.listed = attachments, true
	return details, nil
}

func (m *mailPass) warn(key string, params ...core.Param) {
	m.found.Warnings = append(m.found.Warnings, m.environment.Translator.T(key, params...))
}

// nextSeen are the known mails, those of this pass first.
func (m *mailPass) nextSeen(mails []graphMail, given map[string]bool) []string {
	next, added := []string{}, map[string]bool{}
	add := func(id string) {
		if !added[id] && len(next) < maxSeenMails {
			added[id] = true
			next = append(next, id)
		}
	}
	for _, mail := range mails {
		if given[mail.ID] || m.seen[mail.ID] {
			add(mail.ID)
		}
	}
	for _, id := range m.seenIDs {
		add(id)
	}
	return next
}

// saveResume stores where the reading stands, and warns when something is left.
func (m *mailPass) saveResume(run mailRun, given int) error {
	if run.complete {
		if m.resume.Covered == "" {
			return setCursor(m.found.Cursors, cursorResume, nil)
		}
		return setCursor(m.found.Cursors, cursorResume, m.resume)
	}
	if m.resume.Covered == "" {
		m.resume.Covered = daysBefore(backlogDays, m.resume.Before, m.request.Now)
	}
	m.warn("msg.m365_connecteur.mails_backlog", core.IntParam("n", int64(given)), //nolint:misspell // catalogue key shared with Python
		core.StringParam("before", m.resume.Before), core.StringParam("since", m.resume.Covered))
	if run.interrupted != nil {
		m.warn("msg.m365_connecteur.mails_page_unreadable", core.StringParam("error", run.interrupted.Error())) //nolint:misspell // catalogue key shared with Python
	}
	return setCursor(m.found.Cursors, cursorResume, m.resume)
}

// daysBefore is so many days before the first of these instants that can be read.
func daysBefore(days int, instants ...string) string {
	for _, text := range instants {
		if at, err := core.ParseUTC(text); err == nil {
			return core.ToUTCISO(at.Add(-time.Duration(days) * 24 * time.Hour))
		}
	}
	return ""
}

// appendNew adds the mails that are not there yet.
func appendNew(mails, more []graphMail) []graphMail {
	present := map[string]bool{}
	for _, mail := range mails {
		present[mail.ID] = true
	}
	for _, mail := range more {
		if !present[mail.ID] {
			present[mail.ID] = true
			mails = append(mails, mail)
		}
	}
	return mails
}

func set(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

// latest is the latest of these instants, as it was written. An absent one does not count.
func latest(instants ...string) string {
	best := ""
	for _, at := range instants {
		if at != "" && (best == "" || instant(at).After(instant(best))) {
			best = at
		}
	}
	return best
}

// receivedBounds are the instants of the oldest and of the newest of these mails, drafts left out, as Graph wrote them.
func receivedBounds(mails []graphMail) (oldest, newest string) {
	for _, mail := range mails {
		if mail.ReceivedAt == "" || mail.Draft {
			continue
		}
		newest = latest(newest, mail.ReceivedAt)
		if oldest == "" || instant(mail.ReceivedAt).Before(instant(oldest)) {
			oldest = mail.ReceivedAt
		}
	}
	return oldest, newest
}
