// Pure: reading and storing belong to the caller.

package core

import (
	"fmt"
	"strings"
)

func RereadFromSource(messages []SourceMessage) []RereadMessage {
	out := make([]RereadMessage, 0, len(messages))
	for _, m := range messages {
		out = append(out, RereadMessage{Ref: m.Ref, ReceivedAt: m.ReceivedAt, FromOwner: m.FromOwner, Subject: m.Subject,
			Body: m.Body, AuthorName: m.Author.Name, AuthorMail: m.Author.Mail})
	}
	return out
}

type RereadSplit struct {
	New   []RereadMessage
	Owner []RereadMessage
}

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

// At most 200 runes of the failure, as Python cuts it.
func RereadFailureDetail(reason string) string {
	return TruncateRunesPrefix(reason, 200)
}

type SourceChoice struct {
	Provider string
	Account  *Compte // nil: the default connector, no account
}

// visum#159: an account that nothing designates is an error, never a read at someone else's.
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
