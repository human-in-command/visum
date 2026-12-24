// Pure: the caller reads the messages again and remembers the ones shown; nothing here does I/O.

package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// A message received before the opening but collected after it still counts.
const RereadMarginMinutes = 10

func RereadSince(openedAt string) (string, error) {
	opened, err := ParseUTC(openedAt)
	if err != nil {
		return "", fmt.Errorf("read a conversation again: %w", err)
	}
	return ToUTCISO(opened.Add(-RereadMarginMinutes * time.Minute)), nil
}

// FromOwner says the owner's account wrote it, by hand or not. Channel, Reasons and Command are set only for a message of another conversation.
type RereadMessage struct {
	Ref        string
	ReceivedAt string
	FromOwner  bool
	Subject    string
	Body       string
	AuthorName string
	AuthorMail string
	Channel    string
	Reasons    []string
	Command    string
}

// An instant that does not read counts as after: the message is shown rather than missed.
func arrivedAfter(instant, sinceISO string) bool {
	at, atErr := ParseUTC(instant)
	since, sinceErr := ParseUTC(sinceISO)
	return atErr != nil || sinceErr != nil || at.After(since)
}

func sortReread(messages []RereadMessage) []RereadMessage {
	slices.SortStableFunc(messages, func(a, b RereadMessage) int {
		at, _ := ParseUTC(a.ReceivedAt)
		bt, _ := ParseUTC(b.ReceivedAt)
		if order := at.Compare(bt); order != 0 {
			return order
		}
		return strings.Compare(a.Ref, b.Ref)
	})
	return messages
}

// A message absent from known, or entered after the opening, was not seen either.
func MessagesToShow(messages []RereadMessage, known map[string]string, openedAt string, shown []string) []RereadMessage {
	out := []RereadMessage{}
	for _, m := range messages {
		if m.FromOwner || m.Ref == "" || slices.Contains(shown, m.Ref) {
			continue
		}
		created, collected := known[m.Ref]
		if !collected || arrivedAfter(m.ReceivedAt, openedAt) || arrivedAfter(created, openedAt) {
			out = append(out, m)
		}
	}
	return sortReread(out)
}

var agentMarkPattern = ignoreCase(`^[` + guardSpaceSet + `]*🤖[` + guardSpaceSet + `]*Assistant`)

// Not the ones the application sent, nor the ones that carry the agent's mark.
func OwnerMessagesSince(messages []RereadMessage, sinceISO string, sentRefs []string) []RereadMessage {
	out := []RereadMessage{}
	for _, m := range messages {
		if m.FromOwner && m.Ref != "" && !slices.Contains(sentRefs, m.Ref) && !agentMarkPattern.MatchString(m.Body) &&
			arrivedAfter(m.ReceivedAt, sinceISO) {
			out = append(out, m)
		}
	}
	return sortReread(out)
}

const (
	MovedOK           = "ok"
	MovedShow         = "montrer"
	MovedReconfirm    = "reconfirmer"
	MovedNewPreflight = "nouveau_preflight"
	MovedProposal     = "proposition"
)

const (
	RereadDone      = "done"
	RereadNotNeeded = "not_needed"
	RereadFailed    = "failed"
)

// The zero value refuses: nobody read it. Automatic says the send leaves without the owner's word on it.
// Unchecked: nothing could be read again for this channel, so that mark is void.
type MovedCheck struct {
	Reread        string
	RereadDetail  string
	Automatic     bool
	AutoMode      bool
	Simulated     bool
	ToReconfirm   bool
	Unchecked     bool
	NewMessages   []RereadMessage
	OwnerMessages []RereadMessage
	OwnerReplies  []RereadMessage
}

func DecideMoved(check MovedCheck) string {
	switch {
	case check.Simulated:
		return MovedOK
	case len(check.OwnerMessages) > 0:
		return MovedNewPreflight
	case len(check.NewMessages) > 0:
		return MovedShow
	case check.ToReconfirm && !check.Unchecked:
		return MovedReconfirm
	default:
		return MovedOK
	}
}

// The text is shown whole with secrets masked; a cut is told.
type ShownMessage struct {
	Ref       string
	At        string // local time
	Author    string
	Text      string
	Truncated bool
	Channel   string
	Reasons   []string
	Command   string
}

func ShowMessages(messages []RereadMessage, loc *time.Location, tr *Translator) []ShownMessage {
	out := []ShownMessage{}
	for _, m := range messages {
		body := m.Body
		if m.Subject != "" && !strings.HasPrefix(body, m.Subject) {
			body = tr.T("msg.preflight.subject_line", StringParam("objet", m.Subject)) + "\n" + body
		}
		text, truncated := BoundExchangeText(body, ExchangeTextBound, tr.M("msg.echanges.truncated_note"))
		at := m.ReceivedAt
		if instant, err := ParseUTC(m.ReceivedAt); err == nil {
			at = LocalISO(instant, loc)
		}
		author := m.AuthorName
		if author == "" {
			author = m.AuthorMail
		}
		if author == "" {
			author = "?"
		}
		out = append(out, ShownMessage{Ref: m.Ref, At: at, Author: author, Text: text, Truncated: truncated,
			Channel: m.Channel, Reasons: m.Reasons, Command: m.Command})
	}
	return out
}

func shownText(key string, shown []ShownMessage, tr *Translator) string {
	lines := []string{tr.T(key, IntParam("n", int64(len(shown))))}
	for _, m := range shown {
		where := ""
		if m.Channel != "" {
			where = m.Channel
			if len(m.Reasons) > 0 {
				where += " (" + strings.Join(m.Reasons, ", ") + ")"
			}
			if m.Command != "" {
				where += " — " + m.Command
			}
			where = " [" + where + "]"
		}
		cut := ""
		if m.Truncated {
			cut = tr.T("preflight.bouge_tronque")
		}
		lines = append(lines, "--- "+m.Author+" — "+m.At+where+cut, m.Text)
	}
	return strings.Join(lines, "\n")
}

type MovedOutcome struct {
	Decision string
	Shown    []ShownMessage
	Refusals []Refusal
}

// An automatic send is refused, simulation included, when the owner wrote after the message it answers,
// or when the conversation could not be read again.
func EvaluateMoved(check MovedCheck, loc *time.Location, tr *Translator) MovedOutcome {
	outcome := MovedOutcome{Decision: DecideMoved(check), Refusals: []Refusal{}}
	others, owner := ShowMessages(check.NewMessages, loc, tr), ShowMessages(check.OwnerMessages, loc, tr)
	refuse := func(code, rule, reason string, shown []ShownMessage) {
		refusal := Refusal{Code: code, RuleFirst: true, Rule: tr.T("msg.services_preflight." + rule), Reason: reason}
		if shown != nil {
			refusal.Messages = make([]string, len(shown))
			for i, m := range shown {
				refusal.Messages[i] = m.Ref
			}
		}
		outcome.Refusals = append(outcome.Refusals, refusal)
	}
	reread := check.Reread == RereadDone || check.Reread == RereadNotNeeded || (check.Reread == RereadFailed && !check.Automatic)
	switch {
	case len(check.OwnerReplies) > 0:
		owner = ShowMessages(check.OwnerReplies, loc, tr)
		outcome.Decision = MovedProposal
		refuse(CodeOwnerWroteConversation, "rule_owner_wrote", shownText("preflight.titulaire_a_repondu_auto", owner, tr), owner)
	case !reread:
		detail := check.RereadDetail
		if detail == "" {
			detail = tr.T("msg.services_preflight.rule_not_reread")
		}
		outcome.Decision = MovedProposal
		refuse(CodeConversationNotReread, "rule_not_reread",
			tr.T("msg.services_preflight.reread_auto_refused", StringParam("detail", detail)), nil)
	case outcome.Decision == MovedNewPreflight:
		key := "preflight.titulaire_a_ecrit"
		if check.AutoMode {
			key = "preflight.titulaire_a_ecrit_auto"
		}
		refuse(CodeOwnerWroteConversation, "rule_owner_wrote", shownText(key, owner, tr), owner)
	case outcome.Decision == MovedShow:
		refuse(CodeConversationMoved, "rule_moved", shownText("preflight.bouge_nouveaux", others, tr), others)
	case outcome.Decision == MovedReconfirm:
		refuse(CodeConversationMoved, "rule_moved", tr.T("preflight.bouge_reconfirmer"), nil)
	}
	outcome.Shown = append(others, owner...)
	return outcome
}

// A gap is a write made outside the application, or a missing trace.
type SendJournalAudit struct {
	Since        string
	JournalLines int
	StoredSends  int
	Gap          int
	Consistent   bool
}

func AuditSendJournal(lines []string, storedSends int, sinceISO string) (SendJournalAudit, error) {
	since, err := ParseUTC(sinceISO)
	if err != nil {
		return SendJournalAudit{}, fmt.Errorf("audit the journal of the writes: %w", err)
	}
	count := 0
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) > 1 && fields[1] == "mail-brouillon" {
			continue
		}
		at, err := ParseUTC(strings.ReplaceAll(strings.TrimFunc(fields[0], searchSpace), " ", "T"))
		if err == nil && !at.Before(since) {
			count++
		}
	}
	return SendJournalAudit{Since: sinceISO, JournalLines: count, StoredSends: storedSends, Gap: count - storedSends,
		Consistent: count == storedSends}, nil
}
