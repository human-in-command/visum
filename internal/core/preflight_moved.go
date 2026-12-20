// A conversation that moved since its pre-flight was opened (ported from the second half of
// `assistant/noyau/preflight.py` and from `controle_bouge` of `assistant/services_preflight.py`): which messages count,
// what the send does of them, and the refusals that exit 6. Pure: the messages read again in, the decision out; reading
// them again and remembering the ones that were shown belong to the caller.

package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// RereadMarginMinutes is how long before the opening of a pre-flight the conversation is read again: a message received
// before but collected after counts too.
const RereadMarginMinutes = 10

// RereadSince is the instant from which a conversation is read again (`depuis_pour_relecture`).
func RereadSince(openedAt string) (string, error) {
	opened, err := ParseUTC(openedAt)
	if err != nil {
		return "", fmt.Errorf("read a conversation again: %w", err)
	}
	return ToUTCISO(opened.Add(-RereadMarginMinutes * time.Minute)), nil
}

// RereadMessage is one message as the source gives it again. FromOwner says the owner's account wrote it, by hand or
// not. Channel, Reasons and Command are set for a message of another conversation.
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

// arrivedAfter reports whether an instant comes after another. One that does not read counts as after: the message is
// shown rather than missed.
func arrivedAfter(instant, sinceISO string) bool {
	at, atErr := ParseUTC(instant)
	since, sinceErr := ParseUTC(sinceISO)
	return atErr != nil || sinceErr != nil || at.After(since)
}

// sortReread orders messages from the oldest to the newest, then by reference.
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

// MessagesToShow is the messages of others that arrived since a pre-flight was opened and that nobody showed yet
// (`messages_a_montrer`). Known gives the instant each collected message entered the database: one that is not there, or
// that entered after the opening, was not seen either. Shown are the references already shown.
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

// agentMarkPattern finds the mark of the agent at the start of a text (`emetteur.porte_la_marque`).
var agentMarkPattern = ignoreCase(`^[` + guardSpaceSet + `]*🤖[` + guardSpaceSet + `]*Assistant`)

// OwnerMessagesSince is the messages the owner wrote by hand since an instant (`messages_du_titulaire`): not the ones the
// application sent, nor the ones that carry the mark of the agent.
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

// What a send does of a conversation read again (`decision_bouge`).
const (
	MovedOK           = "ok"
	MovedShow         = "montrer"
	MovedReconfirm    = "reconfirmer"
	MovedNewPreflight = "nouveau_preflight"
	MovedProposal     = "proposition"
)

// What became of the second reading.
const (
	RereadDone      = "done"       // the conversation was read again
	RereadNotNeeded = "not_needed" // nothing to read again: the channel holds nobody else
	RereadFailed    = "failed"     // the source did not answer
)

// MovedCheck is a conversation read again before a send. The zero value refuses: nobody read it. NewMessages are the
// messages of others to show, OwnerMessages the ones the owner wrote since the opening, OwnerReplies the ones the owner
// wrote after the message an automatic send answers. Automatic says the send leaves without the owner's word on it,
// AutoMode that the pre-flight was opened in the automatic mode. ToReconfirm says messages were shown and the pre-flight
// was not confirmed again since; Unchecked that nothing could be read again for this channel, so that mark is void.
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

// DecideMoved is what a send does of the second reading (`decision_bouge`). A simulation asks for nothing.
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

// ShownMessage is a message as it is shown: the whole text, secrets masked, the rare cut told.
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

// ShowMessages renders messages to show (`presenter_nouveaux`).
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

// shownText is a sentence followed by the messages it speaks of, text included.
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

// MovedOutcome is the decision on a conversation read again, the messages shown, and the refusals.
type MovedOutcome struct {
	Decision string
	Shown    []ShownMessage
	Refusals []Refusal
}

// EvaluateMoved decides what a send does of the second reading (`controle_bouge`). A message of the owner asks for a new
// pre-flight, one of somebody else for a new confirmation. An automatic send is refused, simulation included, when the
// owner wrote after the message it answers, or when the conversation could not be read again.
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

// SendJournalAudit compares the journal of the writes with the sends in the database (`comparer_journal_envois`): a gap
// is a write made outside the application, or a missing trace.
type SendJournalAudit struct {
	Since        string
	JournalLines int
	StoredSends  int
	Gap          int
	Consistent   bool
}

// AuditSendJournal counts the journal lines written since an instant. A mail draft is no send, and a line whose instant
// does not read is left out.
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
