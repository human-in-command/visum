// The catalog of the connectors shipped with Visum: one descriptor per connector name, from which the lists that used
// to be written by hand derive (vault providers, link systems, chat capabilities, send-closed sentences, the dispatch
// of the connection state and of the rights). Adding a connector starts here; a pure test in cmd/visum fails when a
// connector the registry knows is missing from this table or from a list that stays hand-written.

package core

import (
	"slices"
	"strings"
)

// ConnectorStateKind says how the offline connection state and the rights of a connector are read.
type ConnectorStateKind string

const (
	StateDemo   ConnectorStateKind = "demo"   // nothing to read: always valid
	StateM365   ConnectorStateKind = "m365"   // app settings and token of the Graph connector
	StateGmail  ConnectorStateKind = "gmail"  // app settings and token of the Gmail connector
	StateIMAP   ConnectorStateKind = "imap"   // settings alone, IMAP and SMTP
	StateSMS    ConnectorStateKind = "sms"    // settings alone, SMS gateway
	StateBridge ConnectorStateKind = "bridge" // settings alone, a chat bridge (WhatsApp, Google Messages)
)

// ConnectorTools is the canonical tool a connector answers (`outil_de`), by kind of channel: a mailbox, a calendar,
// and every other channel (chats, notes). The names are stored values and stay as they are.
type ConnectorTools struct {
	Mail, Agenda, Other string
}

// For is the tool of one channel type; "" when the descriptor declares none for that kind.
func (t ConnectorTools) For(channelType string) string {
	switch channelType {
	case ChannelMail:
		return t.Mail
	case ChannelAgenda:
		return t.Agenda
	default:
		return t.Other
	}
}

// ConnectorDescriptor holds what the hand-written lists used to repeat about one shipped connector.
type ConnectorDescriptor struct {
	Name           string             // the name as stored and registered
	Label          string             // the external system as messages name it
	Tools          ConnectorTools     // the canonical tool of each kind of channel (`ToolFor`, `ToolsByProvider`)
	State          ConnectorStateKind // how its connection state and rights are read
	Chats          bool               // it has chats to read
	Mails          bool               // its mail and calendar pass reads something: false for a connector that reads only its chats
	ReadBack       bool               // it reads its recorded gaps back: a chat listing or a mail window port (ConnectorHistoryChats or ConnectorHistoryWindow)
	ChatPrefix     string             // prefix of its chat references, "" when it has none
	CanCreateGroup bool               // a group can be created on it
	Mentions       bool               // its messages say whether they name the owner
	InVault        bool               // its secrets live in the vault
	AppKeys        []string           // the `app` settings `connection --settings` accepts
	DirectSend     bool               // its accounts send directly by default; the others draft first (`envoi_mode`)
	Routed         bool               // Go reads and writes it through the account of the channel
	RoutedSend     bool               // its sends route through the channel's account (`ENVOI_PAR_CANAL`)
	PlainText      bool               // it sends plain text only (`TEXTE_BRUT`): never MIME mail
	MaxTextRunes   int                // the longest text it sends, for a plain-text connector
	ReactionNames  bool               // it validates a reaction name
	Marks          []MarkKind         // the marks it can set on a mail (ConnectorMarks), empty when it cannot mark
	SendClosedKey  string             // the sentence it gives when its sending is left closed, "" when it says nothing
	LevelParts     []Part             // the parts its accounts take a level for (`[compte.<slug>] mail = draft`)
}

// ConnectorCatalog is the table, in the order the vault lists its providers (the demo, which has no secret, last).
var ConnectorCatalog = []ConnectorDescriptor{
	{Name: "m365", Mails: true, Tools: ConnectorTools{Mail: "outlook", Agenda: "outlook_cal", Other: "teams"}, ReadBack: true, DirectSend: true, Routed: true, ReactionNames: true, Label: "Graph", State: StateM365, Chats: true, CanCreateGroup: true, Mentions: true, InVault: true, Marks: []MarkKind{MarkFlag},
		AppKeys: []string{"TENANT_ID", "CLIENT_ID"}, LevelParts: Parts},
	{Name: "gmail", Mails: true, Tools: ConnectorTools{Mail: "gmail", Agenda: "gcal", Other: "gmail"}, ReadBack: true, Routed: true, Label: "Gmail", State: StateGmail, InVault: true, Marks: []MarkKind{MarkStar},
		AppKeys:       []string{"CLIENT_ID", "CLIENT_SECRET", "ENVOI"},
		SendClosedKey: "msg.gmail_connecteur.draft_mode"},
	{Name: "imap", Mails: true, Tools: ConnectorTools{Mail: "imap", Agenda: "imap", Other: "imap"}, ReadBack: true, Label: "IMAP/SMTP", State: StateIMAP, InVault: true, Marks: []MarkKind{MarkFlag},
		AppKeys: []string{
			"IMAP_HOST", "IMAP_PORT", "IMAP_USER", "IMAP_PASSWORD", "IMAP_SSL",
			"IMAP_FOLDER", "IMAP_DRAFTS_FOLDER", "IMAP_SENT_FOLDER",
			"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASSWORD", "SMTP_SSL",
			"FROM_EMAIL", "IMAP_AUTHSERV_ID", "ENVOI",
		},
		SendClosedKey: "msg.imap_connecteur.draft_mode"},
	{Name: "sms_gateway", Tools: sameTool("sms_gateway"), Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 1600, Label: "SMS gateway", State: StateSMS, Chats: true, ChatPrefix: "sms", InVault: true,
		AppKeys:       []string{"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD", "SMS_GATEWAY_PHONE", "ENVOI"},
		SendClosedKey: "msg.sms_gateway.send_disabled"},
	{Name: "whatsapp", Tools: sameTool("whatsapp"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4096, Label: "WhatsApp (GOWA)", State: StateBridge, Chats: true, ChatPrefix: "wa", InVault: true,
		AppKeys:       []string{"WHATSAPP_URL", "WHATSAPP_USER", "WHATSAPP_PASSWORD", "WHATSAPP_DEVICE", "WHATSAPP_PHONE", "ENVOI"},
		SendClosedKey: "msg.whatsapp.send_disabled"},
	{Name: "gmessages", Tools: sameTool("gmessages"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4096, Label: "Google Messages", State: StateBridge, Chats: true, ChatPrefix: "gm", InVault: true,
		AppKeys:       []string{"GMESSAGES_URL", "GMESSAGES_TOKEN", "GMESSAGES_PHONE", "ENVOI"},
		SendClosedKey: "msg.gmessages.send_disabled"},
	{Name: "demo", Tools: sameTool("demo"), Marks: []MarkKind{MarkFlag}, ReactionNames: true, Label: "demo", State: StateDemo, Chats: true, CanCreateGroup: true},
}

// sameTool is the tool of a connector that answers one tool whatever the channel.
func sameTool(name string) ConnectorTools {
	return ConnectorTools{Mail: name, Agenda: name, Other: name}
}

// ConnectorDescriptorOf returns the descriptor of a connector name, as the callers wrote it (no case folding).
func ConnectorDescriptorOf(name string) (ConnectorDescriptor, bool) {
	for _, d := range ConnectorCatalog {
		if d.Name == name {
			return d, true
		}
	}
	return ConnectorDescriptor{}, false
}

// connectorNames lists the names of the descriptors that pass keep, in table order or alphabetically.
func connectorNames(keep func(ConnectorDescriptor) bool, sorted bool) []string {
	var names []string
	for _, d := range ConnectorCatalog {
		if keep(d) {
			names = append(names, d.Name)
		}
	}
	if sorted {
		slices.Sort(names)
	}
	return names
}

// connectorKey folds a name the way the chat capabilities always did.
func connectorKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// ChatDescriptorOf is ConnectorDescriptorOf for a name written by a user or a configuration: trimmed and lowercased.
func ChatDescriptorOf(name string) (ConnectorDescriptor, bool) {
	return ConnectorDescriptorOf(connectorKey(name))
}

// RoutedConnectors are the connectors Go reads and writes through the account of the channel, sorted.
var RoutedConnectors = connectorNames(func(d ConnectorDescriptor) bool { return d.Routed }, true)

// PlainTextConnectors are the connectors that send plain text only, sorted; Gmail composes MIME mail, so it never
// joins them however routed it is.
var PlainTextConnectors = connectorNames(func(d ConnectorDescriptor) bool { return d.PlainText }, true)

// RoutedSendConnectors are the connectors whose sends route through the channel's account, sorted.
var RoutedSendConnectors = connectorNames(func(d ConnectorDescriptor) bool { return d.RoutedSend }, true)
