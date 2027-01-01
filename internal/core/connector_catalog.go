// Adding a connector starts here: a test in cmd/visum fails when the registry knows one this table misses.

package core

import (
	"slices"
	"strings"
)

type ConnectorStateKind string

const (
	StateDemo       ConnectorStateKind = "demo"
	StateM365       ConnectorStateKind = "m365"
	StateGmail      ConnectorStateKind = "gmail"
	StateLark       ConnectorStateKind = "lark"
	StateIMAP       ConnectorStateKind = "imap"
	StateJMAP       ConnectorStateKind = "jmap"
	StateCalDAV     ConnectorStateKind = "caldav"
	StateSMS        ConnectorStateKind = "sms"
	StateBridge     ConnectorStateKind = "bridge"
	StateMattermost ConnectorStateKind = "mattermost"
	StateBluesky    ConnectorStateKind = "bluesky"
	StateSlack      ConnectorStateKind = "slack"
)

// The names are stored values: never rename them.
type ConnectorTools struct {
	Mail, Agenda, Other string
}

// "" when the descriptor declares none for that kind.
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

type ConnectorDescriptor struct {
	Name           string
	Label          string
	Tools          ConnectorTools
	State          ConnectorStateKind
	Chats          bool
	SocialNetwork  bool
	Mails          bool // false when it reads only its chats
	Agendas        bool
	ReadBack       bool
	ChatPrefix     string // prefix of its chat references, "" when it has none
	CanCreateGroup bool
	Mentions       bool
	InVault        bool
	AppKeys        []string
	DirectSend     bool // the others draft first (`send_mode`)
	Routed         bool
	RoutedSend     bool
	PlainText      bool // never MIME mail (`TEXTE_BRUT`)
	MaxTextRunes   int
	ReactionNames  bool
	Marks          []MarkKind // the marks it can set on a mail (ConnectorMarks), empty when it cannot mark
	SendClosedKey  string     // the sentence it gives when its sending is left closed, "" when it says nothing
	LevelParts     []Part
}

var ConnectorCatalog = []ConnectorDescriptor{
	{Name: "m365", Mails: true, Agendas: true, Tools: ConnectorTools{Mail: "outlook", Agenda: "outlook_cal", Other: "teams"}, ReadBack: true, DirectSend: true, Routed: true, ReactionNames: true, Label: "Graph", State: StateM365, Chats: true, CanCreateGroup: true, Mentions: true, InVault: true, Marks: []MarkKind{MarkFlag},
		AppKeys: []string{"TENANT_ID", "CLIENT_ID"}, LevelParts: Parts},
	{Name: "gmail", Mails: true, Agendas: true, Tools: ConnectorTools{Mail: "gmail", Agenda: "gcal", Other: "gmail"}, ReadBack: true, Routed: true, Label: "Gmail", State: StateGmail, InVault: true, Marks: []MarkKind{MarkStar},
		AppKeys:       []string{"CLIENT_ID", "CLIENT_SECRET", "ENVOI"},
		SendClosedKey: "msg.gmail_connecteur.draft_mode"},
	{Name: "imap", Mails: true, Tools: ConnectorTools{Mail: "imap", Agenda: "imap", Other: "imap"}, ReadBack: true, Label: "IMAP/SMTP", State: StateIMAP, InVault: true, Marks: []MarkKind{MarkFlag},
		AppKeys: []string{
			"IMAP_HOST", "IMAP_PORT", "IMAP_USER", "IMAP_PASSWORD", "IMAP_SSL",
			"IMAP_FOLDER", "IMAP_DRAFTS_FOLDER", "IMAP_SENT_FOLDER",
			"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASSWORD", "SMTP_SSL",
			"FROM_EMAIL", "IMAP_AUTHSERV_ID", "IMAP_CA_CERT", "SMTP_CA_CERT", "ENVOI",
		},
		SendClosedKey: "msg.imap_connecteur.draft_mode"},
	{Name: "jmap", Mails: true, ReadBack: true, Tools: sameTool("jmap"), Label: "JMAP (Fastmail)", State: StateJMAP, InVault: true, Marks: []MarkKind{MarkFlag},
		AppKeys:       []string{"JMAP_TOKEN", "JMAP_SESSION_URL", "FROM_EMAIL", "ENVOI"},
		SendClosedKey: "msg.jmap.draft_mode"},
	{Name: "caldav", Agendas: true, Tools: sameTool("caldav"), Label: "CalDAV", State: StateCalDAV, InVault: true,
		AppKeys:       []string{"CALDAV_URL", "CALDAV_USER", "CALDAV_PASSWORD", "CALDAV_EMAIL", "CALDAV_CALENDARS", "ENVOI"},
		SendClosedKey: "msg.caldav.send_disabled"},
	{Name: "sms_gateway", Tools: sameTool("sms_gateway"), Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 1600, Label: "SMS gateway", State: StateSMS, Chats: true, ChatPrefix: "sms", InVault: true,
		AppKeys:       []string{"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD", "SMS_GATEWAY_PHONE", "ENVOI"},
		SendClosedKey: "msg.sms_gateway.send_disabled"},
	{Name: "whatsapp", Tools: sameTool("whatsapp"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4096, ReactionNames: true, Label: "WhatsApp (GOWA)", State: StateBridge, Chats: true, ChatPrefix: "wa", InVault: true,
		AppKeys:       []string{"WHATSAPP_URL", "WHATSAPP_USER", "WHATSAPP_PASSWORD", "WHATSAPP_DEVICE", "WHATSAPP_PHONE", "ENVOI"},
		SendClosedKey: "msg.whatsapp.send_disabled"},
	{Name: "gmessages", Tools: sameTool("gmessages"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4096, Label: "Google Messages", State: StateBridge, Chats: true, ChatPrefix: "gm", InVault: true,
		AppKeys:       []string{"GMESSAGES_URL", "GMESSAGES_TOKEN", "GMESSAGES_PHONE", "ENVOI"},
		SendClosedKey: "msg.gmessages.send_disabled"},
	{Name: "lark", Tools: sameTool("lark"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4096, Label: "Lark (Feishu)", State: StateLark, Chats: true, ChatPrefix: "lk", Mentions: true, InVault: true,
		AppKeys:       []string{"CLIENT_ID", "CLIENT_SECRET", "LARK_DOMAIN", "LARK_REDIRECT_URI", "ENVOI"},
		SendClosedKey: "msg.lark.send_disabled"},
	{Name: "mattermost", Tools: sameTool("mattermost"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4000, Label: "Mattermost", State: StateMattermost, Chats: true, ChatPrefix: "mm", Mentions: true, InVault: true,
		AppKeys:       []string{"MATTERMOST_URL", "MATTERMOST_TOKEN", "ENVOI"},
		SendClosedKey: "msg.mattermost.send_disabled"},
	{Name: "bluesky", Tools: sameTool("bluesky"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 1000, Label: "Bluesky", State: StateBluesky, Chats: true, ChatPrefix: "bsky", SocialNetwork: true, InVault: true,
		AppKeys:       []string{"BLUESKY_HANDLE", "BLUESKY_APP_PASSWORD", "BLUESKY_PDS_URL", "ENVOI"},
		SendClosedKey: "msg.bluesky.send_disabled"},
	{Name: "slack", Tools: sameTool("slack"), ReadBack: true, Routed: true, PlainText: true, RoutedSend: true, MaxTextRunes: 4000, Label: "Slack", State: StateSlack, Chats: true, ChatPrefix: "sl", Mentions: true, InVault: true,
		AppKeys:       []string{"SLACK_TOKEN", "SLACK_API_URL", "ENVOI"},
		SendClosedKey: "msg.slack.send_disabled"},
	{Name: "demo", Tools: sameTool("demo"), Marks: []MarkKind{MarkFlag}, ReactionNames: true, Label: "demo", State: StateDemo, Chats: true, CanCreateGroup: true},
}

func sameTool(name string) ConnectorTools {
	return ConnectorTools{Mail: name, Agenda: name, Other: name}
}

func ConnectorDescriptorOf(name string) (ConnectorDescriptor, bool) {
	for _, d := range ConnectorCatalog {
		if d.Name == name {
			return d, true
		}
	}
	return ConnectorDescriptor{}, false
}

func ReadsOnlyChats(provider string) bool {
	d, known := ConnectorDescriptorOf(connectorKey(provider))
	return known && d.Chats && !d.Mails && !d.Agendas && d.State != StateDemo
}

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

func connectorKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func ChatDescriptorOf(name string) (ConnectorDescriptor, bool) {
	return ConnectorDescriptorOf(connectorKey(name))
}

var RoutedConnectors = connectorNames(func(d ConnectorDescriptor) bool { return d.Routed }, true)

// Gmail composes MIME mail, so it never joins them however routed it is.
var PlainTextConnectors = connectorNames(func(d ConnectorDescriptor) bool { return d.PlainText }, true)

var RoutedSendConnectors = connectorNames(func(d ConnectorDescriptor) bool { return d.RoutedSend }, true)

func IsSocialNetwork(system string) bool {
	descriptor, _ := ConnectorDescriptorOf(connectorKey(system))
	return descriptor.SocialNetwork
}
