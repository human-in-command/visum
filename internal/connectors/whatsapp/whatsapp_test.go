package whatsapp

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

//go:embed testdata
var recorded embed.FS

const (
	testOwnerTel   = "+33639980001"
	testOwnerJID   = "33639980001@s.whatsapp.net"
	testNadiaJID   = "33639980002@s.whatsapp.net"
	testClaireJID  = "33639980003@s.whatsapp.net"
	testGroupJID   = "12036300123@g.us"
	testBaseURL    = "http://127.0.0.1:3000"
	testSecretPass = "synthetic-whatsapp-secret"
	testSecretUser = "synthetic-user-name"
	testDeviceID   = "synthetic-device-slot-1"
)

func baseSettings() map[string]string {
	return map[string]string{
		"WHATSAPP_URL":      testBaseURL,
		"WHATSAPP_USER":     testSecretUser,
		"WHATSAPP_PASSWORD": testSecretPass,
		"WHATSAPP_DEVICE":   testDeviceID,
		"WHATSAPP_PHONE":    testOwnerTel,
		"ENVOI":             "direct",
	}
}

func openWithTransport(t testing.TB, settingsMap map[string]string, transport http.RoundTripper, cfg core.Config) (*Connector, error) {
	t.Helper()
	encoded, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if cfg == nil {
		cfg = contracttest.NoConfig{}
	}
	c, err := Open(connectors.Environment{
		Config:    cfg,
		Secrets:   contracttest.Secrets{Name: string(encoded)},
		Clock:     contracttest.Clock{},
		Transport: transport,
	})
	if err != nil {
		return nil, err
	}
	return c.(*Connector), nil
}

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (f stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonHTTPResponse(status int, payload any) *http.Response {
	raw, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(raw))),
	}
}

func textHTTPResponse(status int, body string, header http.Header) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type mapConfig map[string]string

func (m mapConfig) Value(section, key string) (string, bool) {
	v, ok := m[section+"."+key]
	return v, ok
}
func (mapConfig) Bool(_, _ string) (bool, bool)    { return false, false }
func (mapConfig) Int(_, _ string) (int, bool)      { return 0, false }
func (mapConfig) Section(string) map[string]string { return map[string]string{} }

func TestWhatsAppContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       baseSettings(),
		SecretSettings: []string{"WHATSAPP_PASSWORD", "WHATSAPP_USER", "WHATSAPP_DEVICE"},
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Rights(ctx)
				},
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || !slices.Equal(rights.Scopes, []string{"whatsapp:read", "whatsapp:send"}) {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Owner(ctx)
				},
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if !slices.Equal(owner.Phones, []string{testOwnerTel}) ||
						!slices.Equal(owner.MessagingIDs, []string{"wa:" + testOwnerJID}) {
						t.Fatalf("unexpected owner: %+v", owner)
					}
				},
			},
			{
				Name: "collect",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/collect.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					if !col.FirstPass || !slices.Equal(col.InitialSections, []string{"chats"}) {
						t.Fatalf("expected first pass chats, got first=%t sections=%v", col.FirstPass, col.InitialSections)
					}
					if len(col.Channels) != 2 || len(col.Messages) != 4 {
						t.Fatalf("unexpected collection counts: channels=%d messages=%d", len(col.Channels), len(col.Messages))
					}
					if col.Messages[0].Ref != "wa:WAMSG101" || col.Messages[3].Ref != "wa:WAMSG002" {
						t.Fatalf("unexpected message order: %v", []string{col.Messages[0].Ref, col.Messages[3].Ref})
					}
					if !col.Messages[3].FromOwner || col.Messages[3].Author.Phone != testOwnerTel {
						t.Fatalf("expected owner message attribution: %+v", col.Messages[3])
					}
				},
			},
			{
				Name: "collect full last page",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/collect_full_page.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{
						"chats": json.RawMessage(`{"wa:33639980002@s.whatsapp.net":{"ts":"2026-01-15T07:00:00Z"}}`),
					}})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					want := core.CollectionGap{Channel: "wa:" + testNadiaJID, From: "2026-01-15T07:00:00Z",
						To: "2026-01-15T09:30:00Z", Reason: core.GapPageLimit}
					if len(col.Messages) != 6 || !slices.Equal(col.Gaps, []core.CollectionGap{want}) {
						t.Fatalf("messages=%d gaps=%+v", len(col.Messages), col.Gaps)
					}
				},
			},
			{
				Name: "read chat",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{
						Ref:   "wa:" + testNadiaJID,
						After: "2026-01-15T09:00:00Z",
						Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "wa:WAMSG002" {
						t.Fatalf("unexpected ReadChat messages: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members group",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/group_members.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "wa:"+testGroupJID)
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 3 {
						t.Fatalf("expected 3 members (owner + 2), got %+v", members)
					}
					if members[0].Phone != testOwnerTel || members[1].Phone != "" || members[2].Phone != "+33639980003" {
						t.Fatalf("unexpected group members: %+v", members)
					}
				},
			},
			{
				Name: "list attachments",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/list_attachments.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ListAttachments(ctx, "wa:WAMSGV1")
				},
				Check: func(t *testing.T, value any) {
					files := value.([]core.SourceFile)
					if len(files) != 1 || files[0].ID != testNadiaJID+"::WAMSGV1" || files[0].Name != "voice-note.ogg" {
						t.Fatalf("unexpected attachments: %+v", files)
					}
				},
			},
			{
				Name: "read attachment json",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_attachment_json.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{
						MessageRef: "wa:WAMSGV1",
						FileID:     testNadiaJID + "::WAMSGV1",
					})
				},
				Check: func(t *testing.T, value any) {
					att := value.(core.AttachmentContent)
					if att.Name != "voice-note.ogg" || string(att.Content) != "fake-voice-bytes" {
						t.Fatalf("unexpected attachment: name=%q body=%q", att.Name, string(att.Content))
					}
				},
			},
			{
				Name: "read attachment binary",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_attachment_binary.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{
						MessageRef: "wa:WAMSGV1",
						FileID:     testNadiaJID + "::WAMSGV1",
					})
				},
				Check: func(t *testing.T, value any) {
					att := value.(core.AttachmentContent)
					if att.Name != "voice-note.ogg" || string(att.Content) != "0123456789abcde" {
						t.Fatalf("unexpected binary attachment: name=%q body=%q", att.Name, string(att.Content))
					}
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "wa:" + testNadiaJID,
				Tape:      contracttest.LoadExchanges(t, recorded, "testdata/send_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "wa:" + testNadiaJID,
						Body:    "Hello there",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.MessageRef != "wa:WAMSG-OK-1" || got.Status != http.StatusOK {
						t.Fatalf("unexpected SendChat receipt: %+v", got)
					}
				},
			},
			{
				Name:      "open chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "chat-nouveau:7",
				Tape:      contracttest.LoadExchanges(t, recorded, "testdata/open_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorChatOpener).OpenChat(ctx, auth, core.NewChatWrite{
						TargetRef: "chat-nouveau:7",
						Recipients: []core.ChatTarget{{
							Name:  "Nadia Essai",
							User:  testNadiaJID,
							Phone: "+33639980002",
							By:    "telephone",
							Ref:   "wa:" + testNadiaJID,
						}},
						Body: "First hello",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.NewChatReceipt)
					if got.ChatRef != "wa:"+testNadiaJID || got.MessageRef != "wa:WAMSG-OPEN-1" || len(got.Members) != 2 {
						t.Fatalf("unexpected OpenChat receipt: %+v", got)
					}
				},
			},
		},
	})
}

func TestWhatsAppRegistryAndSettings(t *testing.T) {
	registry := connectors.NewRegistry()
	if err := Register(registry, nil); err != nil {
		t.Fatalf("register whatsapp: %v", err)
	}
	encoded, _ := json.Marshal(baseSettings())
	c, err := registry.Open(Name, connectors.Environment{
		Secrets:   contracttest.Secrets{Name: string(encoded)},
		Clock:     contracttest.Clock{},
		Transport: contracttest.NewTape(),
	})
	if err != nil {
		t.Fatalf("registry open: %v", err)
	}
	if gaps := connectors.DeclarationGaps(Name, c); len(gaps) != 0 {
		t.Fatalf("declaration gaps: %v", gaps)
	}
	caps := c.Capabilities()
	if caps.RefPrefix != "wa" || caps.MaxTextRunes != 4096 || !caps.PlainTextOnly || !caps.RoutesByChannel || !caps.Chats {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}

	// Secret redaction under every formatting verb and JSON encoding.
	wa := c.(*Connector)
	for _, rendered := range []string{
		fmt.Sprint(wa),
		fmt.Sprintf("%v", wa),
		fmt.Sprintf("%+v", wa),
		fmt.Sprintf("%#v", wa),
		fmt.Sprintf("%+v", *wa),
		fmt.Sprintf("%#v", *wa),
		fmt.Sprintf("%+v", wa.settings),
	} {
		for _, secret := range []string{testSecretPass, testSecretUser, testDeviceID, testBaseURL, testOwnerTel} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("secret %q leaked in rendering %q", secret, rendered)
			}
		}
	}
	if rawJSON, err := json.Marshal(wa); err != nil || strings.Contains(string(rawJSON), testSecretPass) {
		t.Fatalf("json.Marshal leaked or failed: %v %s", err, rawJSON)
	}

	// Missing WHATSAPP_URL refuses without exposing secrets.
	missing := baseSettings()
	missing["WHATSAPP_URL"] = ""
	if _, err := openWithTransport(t, missing, contracttest.NewTape(), nil); err == nil {
		t.Fatal("expected error when WHATSAPP_URL is empty")
	} else {
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || strings.Contains(err.Error(), testSecretPass) {
			t.Fatalf("unexpected missing URL error: %v", err)
		}
	}

	// Public HTTP URL and credentials in URL are refused.
	for _, badURL := range []string{"http://public.example.com", "https://user:pass@gowa.example.test"} {
		bad := baseSettings()
		bad["WHATSAPP_URL"] = badURL
		if _, err := openWithTransport(t, bad, contracttest.NewTape(), nil); err == nil {
			t.Fatalf("expected error for URL %q", badURL)
		} else {
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeConfigInvalid {
				t.Fatalf("expected CodeConfigInvalid for %q, got %v", badURL, err)
			}
		}
	}

	// Default draft mode + national phone using [general] default_country_code.
	draft := baseSettings()
	delete(draft, "ENVOI")
	draft["WHATSAPP_PHONE"] = "06 39 98 00 01"
	draftConn, err := openWithTransport(t, draft, contracttest.NewTape(), mapConfig{"general.default_country_code": "33"})
	if err != nil {
		t.Fatalf("open draft connector: %v", err)
	}
	mode, _ := connectors.Ability[core.ConnectorSendMode](draftConn, "envoi_mode", nil)
	if draftOnly, err := mode.DraftOnly(context.Background()); err != nil || !draftOnly {
		t.Fatalf("expected DraftOnly=true, got %v, %v", draftOnly, err)
	}
	rights, _ := draftConn.Rights(context.Background())
	if !slices.Equal(rights.Scopes, []string{"whatsapp:read"}) {
		t.Fatalf("unexpected draft rights scopes: %v", rights.Scopes)
	}
	owner, _ := draftConn.Owner(context.Background())
	if !slices.Equal(owner.Phones, []string{testOwnerTel}) {
		t.Fatalf("expected normalized phone via default_country_code, got %+v", owner)
	}
}

func TestWhatsAppPureParsing(t *testing.T) {
	if got := normalizeJID("wa:33639980001:12@s.whatsapp.net"); got != testOwnerJID {
		t.Fatalf("normalizeJID device suffix: got %q", got)
	}
	if got := normalizeJID("9988776655@lid"); got != "9988776655@lid" {
		t.Fatalf("normalizeJID lid: got %q", got)
	}
	if !isIgnoredJID("status@broadcast") || !isIgnoredJID("1203@newsletter") || isIgnoredJID(testNadiaJID) {
		t.Fatal("unexpected isIgnoredJID result")
	}

	// Opaque @lid identities with identical display names never merge and derive no phone.
	m1, ok1 := parseMessage(map[string]any{
		"id": "A1", "chat_jid": testGroupJID, "sender_jid": "9988776655@lid",
		"sender_display_name": "Same Name", "content": "one", "timestamp": "2026-01-15T08:00:00Z",
	}, "")
	m2, ok2 := parseMessage(map[string]any{
		"id": "A2", "chat_jid": testGroupJID, "sender_jid": "1122334455@lid",
		"sender_display_name": "Same Name", "content": "two", "timestamp": json.Number("1768464060"),
	}, "")
	m3, ok3 := parseMessage(map[string]any{
		"id": "A3", "chat_jid": testGroupJID, "sender_jid": "9988776655@lid",
		"sender_display_name": "Same Name", "content": "three", "timestamp": json.Number("1768464120000"),
		"sender_phone": "33639980077",
	}, "")
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("expected @lid messages to parse")
	}
	if m1.Author.MessagingID == m2.Author.MessagingID || m1.Author.Phone != "" || m2.Author.Phone != "" {
		t.Fatalf("@lid isolation failed: m1=%+v m2=%+v", m1.Author, m2.Author)
	}
	if m3.Author.Phone != "+33639980077" || m3.ReceivedAt != "2026-01-15T08:02:00Z" {
		t.Fatalf("explicit phone or epoch ms failed: %+v", m3)
	}

	// Reply prefix trims only "wa:", preserving IDs starting with "w"/"a".
	r1, ok := parseMessage(map[string]any{
		"id": "R1", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
		"content": "reply", "timestamp": "2026-01-15T09:00:00Z",
		"context_metadata": `{"replied_to_id": "abcXYZ123"}`,
	}, "")
	r2, _ := parseMessage(map[string]any{
		"id": "R2", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
		"content": "reply", "timestamp": "2026-01-15T09:01:00Z",
		"replied_to_id": "waXYZ999",
	}, "")
	if !ok || r1.ReplyToRef != "wa:abcXYZ123" || r2.ReplyToRef != "wa:waXYZ999" {
		t.Fatalf("unexpected ReplyToRef: r1=%q r2=%q", r1.ReplyToRef, r2.ReplyToRef)
	}

	// Call logs and status/newsletter messages are ignored.
	if _, ok := parseMessage(map[string]any{
		"id": "C1", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
		"timestamp": "2026-01-15T09:00:00Z", "media_type": "call",
	}, ""); ok {
		t.Fatal("expected call log to be ignored")
	}

	// Body truncation counts runes, not bytes.
	longBody := strings.Repeat("é", core.SourceBodyMaxRunes+50)
	longMsg, ok := parseMessage(map[string]any{
		"id": "L1", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
		"content": longBody, "timestamp": "2026-01-15T09:00:00Z",
	}, "")
	if !ok || len([]rune(longMsg.Body)) != core.SourceBodyMaxRunes {
		t.Fatalf("expected truncated rune count %d, got %d", core.SourceBodyMaxRunes, len([]rune(longMsg.Body)))
	}

	// safeServerPath rejects escapes.
	if got, err := safeServerPath("statics/media/x/note.ogg"); err != nil || got != "statics/media/x/note.ogg" {
		t.Fatalf("safeServerPath valid failed: %q, %v", got, err)
	}
	for _, bad := range []string{"../secret.ogg", "a/../../secret.ogg", "/etc/passwd", "", `C:\x.ogg`, "a\x00b"} {
		if _, err := safeServerPath(bad); err == nil {
			t.Fatalf("expected safeServerPath(%q) to fail", bad)
		}
	}
}
