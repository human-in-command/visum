// One mail never stops an account. Its size is asked before its content: a mail over maxIMAPLiteralBytes is read cut,
// its headers and the start of its body, and one that cannot be read at all is set aside as a gap. Only a failure of
// the exchange stops a pass. The functions take the exchange as a port, so they run without a server.

package imap

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// maxIMAPCutBytes is how much of a mail too large to fetch whole is read.
const maxIMAPCutBytes = 1 << 20

var (
	errFetchRefused   = errors.New("fetch refused")
	errMailUnreadable = errors.New("mail unreadable")
)

// fetchedMail is one mail as read. cut says raw holds its beginning only, size the whole of it when the server said.
type fetchedMail struct {
	raw      []byte
	flags    []string
	internal string // INTERNALDATE, "" when the server gave none; set even when the content could not be read
	size     int
	cut      bool
}

// emptyContent is a content item a FETCH line gives without a literal: NIL or an empty string.
var emptyContent = regexp.MustCompile(`(?i)(RFC822|BODY\[[A-Z]*\](<\d+>)?) (NIL|"")`)

// imapExchange sends one command and reads its answer.
type imapExchange func(args ...imapArg) (imapStatus, []imapLine, error)

func sizeFetchArgs(uid string) []imapArg {
	return []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(uid), rawArg("(FLAGS INTERNALDATE RFC822.SIZE)")}
}

// cutFetchArgs reads the start of a mail, or its headers alone for a server without partial fetch. PEEK: no \Seen.
func cutFetchArgs(uid, section string) []imapArg {
	return []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(uid), rawArg("(FLAGS " + section + ")")}
}

// fetchLine is the FETCH line of an answer, the one that carries content when there is one. A refused command is
// errFetchRefused, an answer without a FETCH line a mail the server no longer holds (errUIDStale).
func fetchLine(exchange imapExchange, args []imapArg) (imapLine, error) {
	status, lines, err := exchange(args...)
	if err != nil {
		return imapLine{}, err
	}
	if status.kind != "OK" {
		return imapLine{}, errFetchRefused
	}
	var found *imapLine
	for i, line := range lines {
		upper := strings.ToUpper(line.text)
		if !strings.HasPrefix(upper, "* ") || !strings.Contains(upper, "FETCH") {
			continue
		}
		if len(line.literals) > 0 || line.oversize {
			return line, nil
		}
		if found == nil || emptyContent.MatchString(line.text) {
			found = &lines[i]
		}
	}
	if found == nil {
		return imapLine{}, errUIDStale
	}
	return *found, nil
}

// sizeOf reads RFC822.SIZE in a FETCH line, 0 when it carries none.
func sizeOf(line string) int {
	_, rest, ok := strings.Cut(strings.ToUpper(line), "RFC822.SIZE ")
	if !ok {
		return 0
	}
	end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		rest = rest[:end]
	}
	size, err := strconv.Atoi(rest)
	if err != nil {
		return 0
	}
	return size
}

// content puts the literal of a FETCH line in the mail. false says it was over the limit. A line that gives the content
// as empty is a mail that cannot be read, one that does not speak of it a mail the server no longer holds.
func (m *fetchedMail) content(line imapLine) (bool, error) {
	if line.oversize {
		return false, nil
	}
	if len(line.literals) == 0 {
		if emptyContent.MatchString(line.text) {
			return false, errMailUnreadable
		}
		return false, errUIDStale
	}
	m.raw = line.literals[len(line.literals)-1]
	if flags := flagsOf(line.text); flags != nil {
		m.flags = flags
	}
	return true, nil
}

// fetchBounded reads one mail: its size, then the whole of it with the command whole, or its beginning when it is over
// the limit. A server that refuses the partial fetch, or ignores it, gives the headers alone.
func fetchBounded(exchange imapExchange, uid string, whole []imapArg) (fetchedMail, error) {
	line, err := fetchLine(exchange, sizeFetchArgs(uid))
	if errors.Is(err, errFetchRefused) {
		return fetchedMail{internal: refusedDate(exchange, uid)}, err
	}
	if err != nil {
		return fetchedMail{}, err
	}
	mail := fetchedMail{flags: flagsOf(line.text), internal: internalDateOf(line.text), size: sizeOf(line.text)}
	if mail.size <= maxIMAPLiteralBytes {
		if line, err = fetchLine(exchange, whole); err != nil {
			return mail, err
		}
		if done, err := mail.content(line); done || err != nil {
			return mail, err
		}
	}
	mail.cut = true
	line, err = fetchLine(exchange, cutFetchArgs(uid, "BODY.PEEK[]<0."+strconv.Itoa(maxIMAPCutBytes)+">"))
	if err != nil && !errors.Is(err, errFetchRefused) {
		return mail, err
	}
	if err == nil {
		if done, err := mail.content(line); done || err != nil {
			return mail, err
		}
	}
	if line, err = fetchLine(exchange, cutFetchArgs(uid, "BODY.PEEK[HEADER]")); err != nil {
		return mail, err
	}
	done, err := mail.content(line)
	if err == nil && !done {
		err = errMailUnreadable
	}
	return mail, err
}

// refusedDate asks the date alone of a mail the server refused, "" when it gives none: its gap covers it then. A
// failure here is not the news: the next command of the pass meets it.
func refusedDate(exchange imapExchange, uid string) string {
	line, err := fetchLine(exchange, []imapArg{rawArg("UID"), rawArg("FETCH"), rawArg(uid), rawArg("(INTERNALDATE)")})
	if err != nil {
		return ""
	}
	return internalDateOf(line.text)
}

// cutNotice is the last line of the body of a cut mail.
func (a *Adapter) cutNotice(size int) string {
	return a.tr.T("msg.imap_connecteur.mail_cut", core.IntParam("size", int64(size))) //nolint:misspell // catalogue key shared with Python
}

// parseFetched normalizes a mail as read. A cut one keeps the parts it holds, says it is cut, and names its
// attachments without a size: what was read of them is not the file.
func (a *Adapter) parseFetched(ref string, mail fetchedMail) (core.SourceMessage, error) {
	if len(bytes.TrimSpace(mail.raw)) == 0 {
		return core.SourceMessage{}, errMailUnreadable
	}
	msg, err := parseMessage(ref, mail.raw, mail.flags, []string{a.cfg.fromEmail}, a.cfg.authServID, a.clock.Now(), mail.cut)
	if err != nil || !mail.cut {
		return msg, err
	}
	notice := a.cutNotice(mail.size)
	body := truncateRunes(msg.Body, core.SourceBodyMaxRunes-len([]rune(notice))-2)
	msg.Body = strings.TrimSpace(body + "\n\n" + notice)
	for i := range msg.Attachments {
		msg.Attachments[i].Size = 0
	}
	return msg, nil
}

// trimCutTransfer drops the group a cut left half written at the end of an encoded part, so that the rest decodes.
func trimCutTransfer(raw []byte, encoding string) []byte {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		joined := []byte(strings.Join(strings.Fields(string(raw)), ""))
		return joined[:len(joined)-len(joined)%4]
	case "quoted-printable":
		for back := 1; back <= 2 && back <= len(raw); back++ {
			if raw[len(raw)-back] == '=' {
				return raw[:len(raw)-back]
			}
		}
	}
	return raw
}

// folderRead is what the mails of one folder gave a pass. seen holds the UIDs done with, set aside ones included.
type folderRead struct {
	messages []core.SourceMessage
	seen     []int
	gaps     []core.CollectionGap
	warnings []string
}

// setAside names a mail that cannot be had, records it as a gap at its own instant and marks it done with: read again
// at every pass, it would in time fill the whole page of a pass.
func (r *folderRead) setAside(folder, ref, internal, why string, uid int) {
	gap := core.CollectionGap{Channel: folder, Reason: core.GapUnreadableMessage}
	if at, err := time.Parse(internalDateLayout, internal); err == nil {
		gap.From = core.ToUTCISO(at)
		gap.To = gap.From
	}
	r.gaps = append(r.gaps, gap)
	r.seen = append(r.seen, uid)
	r.warnings = append(r.warnings, fmt.Sprintf("imap %s: %s, set aside", ref, why))
}

// readFolderMails reads the UIDs of one folder with fetch. A mail that is gone is skipped, one the server refuses or
// that cannot be read is set aside, and any other failure stops the pass, its cursor unmoved.
func (a *Adapter) readFolderMails(folder, prefix string, toRead []int,
	fetch func(uid int) (fetchedMail, error)) (folderRead, error) {
	var read folderRead
	for _, uid := range slices.Clone(toRead) {
		ref := prefix + ":" + strconv.Itoa(uid)
		mail, err := fetch(uid)
		switch {
		case errors.Is(err, errUIDStale):
			read.warnings = append(read.warnings, fmt.Sprintf("imap %s: %s", ref, a.tr.T("msg.imap_connecteur.uid_stale"))) //nolint:misspell // catalogue key shared with Python
			continue
		case errors.Is(err, errFetchRefused):
			read.setAside(folder, ref, mail.internal, "refused by the server", uid)
			continue
		case errors.Is(err, errMailUnreadable):
			read.setAside(folder, ref, mail.internal, "unreadable message", uid)
			continue
		case err != nil:
			return folderRead{}, err
		}
		msg, parseErr := a.parseFetched(ref, mail)
		if parseErr != nil {
			read.setAside(folder, ref, mail.internal, "unreadable message", uid)
			continue
		}
		read.messages = append(read.messages, msg)
		read.seen = append(read.seen, uid)
	}
	return read, nil
}
