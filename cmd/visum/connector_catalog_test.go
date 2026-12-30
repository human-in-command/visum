package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestCatalogCoversTheRegistry(t *testing.T) {
	registry := testRegistry(t, false)
	for _, name := range registry.Names() {
		descriptor, ok := core.ConnectorDescriptorOf(name)
		if !ok {
			t.Errorf("connector %q is registered in newConnectorRegistry (cmd/visum/open_connector.go) but missing from core.ConnectorCatalog (internal/core/connector_catalog.go)", name)
			continue
		}
		if got := registry.SupportsChats(name); got != descriptor.Chats {
			t.Errorf("connector %q: the registry capabilities say chats=%v, core.ConnectorCatalog says %v", name, got, descriptor.Chats)
		}
	}
	for _, descriptor := range core.ConnectorCatalog {
		if !slices.Contains(registry.Names(), descriptor.Name) {
			t.Errorf("connector %q is in core.ConnectorCatalog but not registered in newConnectorRegistry (cmd/visum/open_connector.go)", descriptor.Name)
		}
	}
}

func TestCatalogDescriptorsAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range core.ConnectorCatalog {
		if seen[d.Name] {
			t.Errorf("connector %q appears twice in core.ConnectorCatalog", d.Name)
		}
		seen[d.Name] = true
		if d.Label == "" {
			t.Errorf("connector %q: core.ConnectorCatalog has no Label", d.Name)
		}
		switch d.State {
		case core.StateDemo, core.StateM365, core.StateGmail, core.StateLark, core.StateIMAP, core.StateJMAP, core.StateCalDAV, core.StateSMS, core.StateBridge, core.StateMattermost, core.StateBluesky, core.StateSlack:
		default:
			t.Errorf("connector %q: core.ConnectorCatalog State %q is not one the connection state and the rights dispatch on", d.Name, d.State)
		}
		if d.PlainText && d.MaxTextRunes <= 0 {
			t.Errorf("connector %q: core.ConnectorCatalog says it sends plain text but gives no MaxTextRunes", d.Name)
		}
		if d.InVault && len(d.AppKeys) == 0 {
			t.Errorf("connector %q: core.ConnectorCatalog keeps its secrets in the vault but lists no AppKeys", d.Name)
		}
		if d.Chats && d.Name != "demo" && d.Name != "m365" && d.ChatPrefix == "" {
			t.Errorf("connector %q: core.ConnectorCatalog says it has chats but gives no ChatPrefix", d.Name)
		}
	}
}

func TestDerivedListsHoldEveryConnector(t *testing.T) {
	for _, name := range testRegistry(t, false).Names() {
		d, _ := core.ConnectorDescriptorOf(name)
		for list, ok := range map[string]bool{
			"core.BuiltInConnectors":      slices.Contains(core.BuiltInConnectors, name),
			"core.IntegratedConnectors":   slices.Contains(core.IntegratedConnectors, name),
			"core.VaultProviders":         slices.Contains(core.VaultProviders, name) == d.InVault,
			"routedConnectors":            slices.Contains(routedConnectors, name) == d.Routed,
			"plainTextConnectors":         slices.Contains(plainTextConnectors, name) == d.PlainText,
			"routedSendConnectors":        slices.Contains(routedSendConnectors, name) == d.RoutedSend,
			"staticPlainTextCapabilities": staticPlainTextOK(name, d),
			"core.SignalsMentions":        core.SignalsMentions(name) == d.Mentions,
			"core.IsSocialNetwork":        core.IsSocialNetwork(name) == d.SocialNetwork,
			"chatMetaFor":                 chatMetaOK(name, d),
			"connectorLabelFor (labels)":  connectorLabelFor(name) == d.Label,
			"core.AllowedAppKeys":         slices.Equal(core.AllowedAppKeys(name), d.AppKeys) || len(d.AppKeys) == 0,
			"reactionNamesSystem":         reactionNamesSystem(name) == d.ReactionNames,
		} {
			if !ok {
				t.Errorf("connector %q disagrees with core.ConnectorCatalog in %s", name, list)
			}
		}
	}
}

func staticPlainTextOK(name string, d core.ConnectorDescriptor) bool {
	caps, ok := staticPlainTextCapabilities(name)
	if !ok {
		return !d.PlainText
	}
	return d.PlainText && caps.Label == d.Label && caps.MaxTextRunes == d.MaxTextRunes && caps.PlainTextOnly
}

func chatMetaOK(name string, d core.ConnectorDescriptor) bool {
	meta, known := chatMetaFor(name)
	return known && meta.chats == d.Chats && meta.prefix == d.ChatPrefix && meta.canCreateGroup == d.CanCreateGroup && meta.label == d.Label
}

// read as text: a connector of the given states must appear as `case "<name>"` in the file
var handWritten = []struct {
	file, function, list string
	states               []core.ConnectorStateKind
}{
	{"../../internal/store/vault_rights.go", "appRights", "appRights (store.ConnectorRights)",
		[]core.ConnectorStateKind{core.StateIMAP, core.StateJMAP, core.StateCalDAV, core.StateSMS, core.StateBridge, core.StateMattermost, core.StateBluesky, core.StateSlack}},
	{"../../internal/store/vault_connection.go", "bridgeConnectionState", "bridgeConnectionState (store.ConnectionState)",
		[]core.ConnectorStateKind{core.StateBridge}},
	{"connection.go", "renderConnectionState", "renderConnectionState (visum connection)",
		[]core.ConnectorStateKind{core.StateDemo, core.StateM365, core.StateGmail, core.StateLark, core.StateIMAP, core.StateJMAP, core.StateCalDAV, core.StateSMS, core.StateMattermost, core.StateBluesky, core.StateSlack}},
	{"connection.go", "settingsConnectionRights", "settingsConnectionRights (visum connection)",
		[]core.ConnectorStateKind{core.StateIMAP, core.StateJMAP, core.StateCalDAV, core.StateSMS, core.StateMattermost, core.StateBluesky, core.StateSlack}},
}

func TestHandWrittenSwitchesNameTheirConnectors(t *testing.T) {
	for _, list := range handWritten {
		raw, err := os.ReadFile(list.file)
		if err != nil {
			t.Fatal(err)
		}
		source := functionBody(t, string(raw), list.function)
		for _, d := range core.ConnectorCatalog {
			if !slices.Contains(list.states, d.State) {
				continue
			}
			if !regexp.MustCompile(`case[^:\n]*"` + regexp.QuoteMeta(d.Name) + `"`).MatchString(source) {
				t.Errorf("connector %q is missing from %s (%s): add its case", d.Name, list.list, list.file)
			}
		}
	}
}

func TestLocalesCarryTheConnectorKeys(t *testing.T) {
	for _, file := range []string{"../../locales/en.json", "../../locales/fr.json"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		keys := map[string]string{}
		if err := json.Unmarshal(raw, &keys); err != nil {
			t.Fatal(err)
		}
		for _, d := range core.ConnectorCatalog {
			wanted := []string{d.SendClosedKey}
			if d.State == core.StateSMS || d.State == core.StateBridge || d.State == core.StateLark || d.State == core.StateJMAP || d.State == core.StateCalDAV || d.State == core.StateMattermost || d.State == core.StateBluesky || d.State == core.StateSlack {
				wanted = append(wanted, "msg."+d.Name+".settings_missing")
			}
			for _, key := range wanted {
				if key == "" {
					continue
				}
				if _, ok := keys[key]; !ok {
					t.Errorf("connector %q: locale key %q is missing from %s", d.Name, key, file)
				}
			}
		}
	}
}

var readBackPackages = map[string]string{"m365": "m365", "imap": "imap", "jmap": "jmap", "caldav": "caldav", "whatsapp": "whatsapp", "gmessages": "gmessages",
	"sms_gateway": "smsgateway", "gmail": "gmail", "lark": "lark", "mattermost": "mattermost", "bluesky": "bluesky", "slack": "slack", "demo": "demo"}

func TestReadBackMatchesTheHistoryPorts(t *testing.T) {
	port := regexp.MustCompile(`func \([^)]*\) PageHistory(Chat|Window)\(`)
	for _, d := range core.ConnectorCatalog {
		dir, ok := readBackPackages[d.Name]
		if !ok {
			t.Errorf("connector %q has no package in readBackPackages (cmd/visum/connector_catalog_test.go): add it", d.Name)
			continue
		}
		files, err := filepath.Glob(filepath.Join("..", "..", "internal", "connectors", dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("package of connector %q not found: %v", d.Name, err)
		}
		hasPort := false
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if port.Match(raw) {
				hasPort = true
			}
		}
		if hasPort != d.ReadBack {
			t.Errorf("connector %q: core.ConnectorCatalog says ReadBack=%v, but its package has a history port=%v", d.Name, d.ReadBack, hasPort)
		}
	}
}

func TestReactionNamesMatchesTheReactionPorts(t *testing.T) {
	normalizePort := regexp.MustCompile(`func \([^)]*\) NormalizeReaction\(`)
	reactPort := regexp.MustCompile(`func \([^)]*\) React\(`)
	for _, d := range core.ConnectorCatalog {
		dir, ok := readBackPackages[d.Name]
		if !ok {
			t.Errorf("connector %q has no package in readBackPackages (cmd/visum/connector_catalog_test.go): add it", d.Name)
			continue
		}
		files, err := filepath.Glob(filepath.Join("..", "..", "internal", "connectors", dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("package of connector %q not found: %v", d.Name, err)
		}
		hasNormalize, hasReact := false, false
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if normalizePort.Match(raw) {
				hasNormalize = true
			}
			if reactPort.Match(raw) {
				hasReact = true
			}
		}
		if hasNormalize != d.ReactionNames {
			t.Errorf("connector %q: core.ConnectorCatalog says ReactionNames=%v, but its package has NormalizeReaction=%v", d.Name, d.ReactionNames, hasNormalize)
		}
		if d.Name != "demo" && hasReact != d.ReactionNames {
			t.Errorf("connector %q: core.ConnectorCatalog says ReactionNames=%v, but its package has React=%v", d.Name, d.ReactionNames, hasReact)
		}
	}
}

func functionBody(t *testing.T, source, name string) string {
	t.Helper()
	at := strings.Index(source, "func "+name+"(")
	if at < 0 {
		at = strings.Index(source, ") "+name+"(")
	}
	if at < 0 {
		t.Fatalf("function %s not found: update handWritten in connector_catalog_test.go", name)
	}
	rest := source[at:]
	if end := strings.Index(rest, "\n}\n"); end >= 0 {
		return rest[:end]
	}
	return rest
}

func TestConnectorLabelOfAnUnknownNameIsTheNameGiven(t *testing.T) {
	for _, name := range []string{"outlook-onprem", "Exchange", "xmpp_bridge"} {
		if got := connectorLabelFor(name); got != name {
			t.Errorf("connectorLabelFor(%q) = %q, want the name as given", name, got)
		}
	}
	if got := connectorLabelFor("m365"); got != "Graph" {
		t.Errorf("connectorLabelFor(m365) = %q, want Graph", got)
	}
	if got := connectorLabelFor(" GMAIL "); got != "Gmail" {
		t.Errorf("connectorLabelFor(' GMAIL ') = %q, want Gmail", got)
	}
}

func TestActiveSystemNamesNoConnectorWhenNoneIsConfigured(t *testing.T) {
	conf, err := core.ParseINI([]byte("[espace.s]\nheure_debut = morning\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := activeSystemOf(conf); got != "" {
		t.Errorf("activeSystemOf = %q, want no connector", got)
	}
	conf, err = core.ParseINI([]byte("[espace.s]\nheure_debut = morning\n\n[connecteur]\nmodule = gmail\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := activeSystemOf(conf); got != "gmail" {
		t.Errorf("activeSystemOf with module gmail = %q, want gmail", got)
	}
}
