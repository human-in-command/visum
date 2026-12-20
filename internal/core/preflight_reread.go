// What a conversation read again at its source gives (the second half of `relire_discussion` of
// `assistant/services_preflight.py`), and which source and account an item of a channel is read through (`source`).
// Pure: reading and storing belong to the caller.

package core

import (
	"fmt"
	"strings"
)

// RereadFromSource turns the messages a connector gives into the ones a pre-flight compares.
func RereadFromSource(messages []SourceMessage) []RereadMessage {
	out := make([]RereadMessage, 0, len(messages))
	for _, m := range messages {
		out = append(out, RereadMessage{Ref: m.Ref, ReceivedAt: m.ReceivedAt, FromOwner: m.FromOwner, Subject: m.Subject,
			Body: m.Body, AuthorName: m.Author.Name, AuthorMail: m.Author.Mail})
	}
	return out
}

// RereadSplit is what was read again and sorted: the messages of others never shown, the ones the owner wrote.
type RereadSplit struct {
	New   []RereadMessage
	Owner []RereadMessage
}

// SplitReread sorts the messages read again. Since is the instant the source was read from, OpenedAt the opening of the
// pre-flight, Seen the references already shown, Known the instant each collected message entered the database and
// AgentRefs the references the application wrote.
func SplitReread(messages []RereadMessage, since, openedAt string, seen []string, known map[string]string,
	agentRefs []string) RereadSplit {
	recent := make([]RereadMessage, 0, len(messages))
	for _, m := range messages {
		if arrivedAfter(m.ReceivedAt, since) {
			recent = append(recent, m)
		}
	}
	return RereadSplit{New: MessagesToShow(recent, known, openedAt, seen),
		Owner: OwnerMessagesSince(messages, openedAt, agentRefs)}
}

// RereadFailureDetail is what a failed second reading says of the failure (`str(e)[:200]` of an external error).
func RereadFailureDetail(reason string) string {
	return TruncateRunesPrefix(reason, 200)
}

// SourceChoice is the connector and the account an item of a channel is read through.
type SourceChoice struct {
	Provider string
	Account  *Compte // nil: the default connector, no account
}

// ChooseSource says which connector and which account an item is read through (`source`, visum#159). System is the
// channel's system, StoredSlug and StoredProvider the stored account of the channel when it has one, Default the active
// connector. An account that nothing designates is an error rather than a read at someone else's.
func ChooseSource(accounts []Compte, system, storedSlug, storedProvider, defaultConnector string, tr *Translator) (SourceChoice, error) {
	if system == "" {
		system = storedProvider
	}
	if system == "" {
		system = defaultConnector
		for i := range accounts {
			if accounts[i].Active && accounts[i].Provider == system {
				return SourceChoice{Provider: system, Account: &accounts[i]}, nil
			}
		}
		return SourceChoice{Provider: system}, nil
	}
	if chosen := AccountFor(accounts, system, storedSlug); chosen != nil {
		return SourceChoice{Provider: system, Account: chosen}, nil
	}
	ambiguous := false
	slugs := make([]string, 0, len(accounts))
	for _, c := range accounts {
		ambiguous = ambiguous || c.Provider == system
		slugs = append(slugs, c.Slug)
	}
	if ambiguous || system != defaultConnector {
		list := strings.Join(slugs, ", ")
		if list == "" {
			list = "-"
		}
		return SourceChoice{}, &AppError{Code: "compte_inconnu", Reason: tr.T("msg.connecteurs.account_unknown",
			StringParam("systeme", system), StringParam("comptes", list))}
	}
	return SourceChoice{Provider: system}, nil
}

// RereadFromActivity turns the messages of other conversations that match a pre-flight into the ones it shows
// (`presenter_bouge`): their channel, why they match and the command that shows them whole. Prog is the program name.
func RereadFromActivity(messages []ActivityCandidate, prog string) []RereadMessage {
	out := make([]RereadMessage, 0, len(messages))
	for _, m := range messages {
		var channelID int64
		if m.ChannelID != nil {
			channelID = *m.ChannelID
		}
		out = append(out, RereadMessage{Ref: m.TrackingRef, ReceivedAt: m.ReceivedAt, Subject: m.Subject, Body: m.Body,
			AuthorName: m.AuthorLabel, Channel: ExchangeChannelTitle(m.ChannelTitle, m.ChannelRef, channelID),
			Reasons: m.Reasons, Command: fmt.Sprintf("%s message show %d", prog, m.ID)})
	}
	return out
}
