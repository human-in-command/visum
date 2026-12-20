package gmessages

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
	testNadiaTel   = "+33639980002"
	testClaireTel  = "+33639980003"
	testBaseURL    = "http://127.0.0.1:8765"
	testSecretTok  = "synthetic-gmessages-token-1234"
	testNadiaConv  = "conv-nadia"
	testGroupConv  = "conv-group"
	testFirstStamp = "2026-01-15T09:00:00Z"
)

func baseSettings() map[string]string {
	return map[string]string{
		"GMESSAGES_URL":   testBaseURL,
		"GMESSAGES_TOKEN": testSecretTok,
		"GMESSAGES_PHONE": testOwnerTel,
		"ENVOI":           "direct",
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

func (f stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func textResponse(status int, body string, header http.Header) *http.Response {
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

func jsonResponse(status int, payload any) *http.Response {
	raw, _ := json.Marshal(payload)
	return textResponse(status, string(raw), http.Header{"Content-Type": {"application/json"}})
}

func listBody(data []map[string]any, hasMore bool, next string) map[string]any {
	return map[string]any{"ok": true, "results": map[string]any{
		"data":       data,
		"pagination": map[string]any{"has_more": hasMore, "next_cursor": next},
	}}
}

type mapConfig map[string]string

func (m mapConfig) Value(section, key string) (string, bool) {
	v, ok := m[section+"."+key]
	return v, ok
}
func (mapConfig) Bool(_, _ string) (bool, bool)    { return false, false }
func (mapConfig) Int(_, _ string) (int, bool)      { return 0, false }
func (mapConfig) Section(string) map[string]string { return map[string]string{} }

func TestGMessagesContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       baseSettings(),
		SecretSettings: []string{"GMESSAGES_TOKEN"},
		Writes:         gmessagesWriteCases(t),
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) },
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || !slices.Equal(rights.Scopes, []string{"gmessages:read", "gmessages:send"}) {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Owner(ctx) },
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if !slices.Equal(owner.Phones, []string{testOwnerTel}) ||
						!slices.Equal(owner.MessagingIDs, []string{"gm:" + testOwnerTel}) {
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
					if !col.FirstPass || !slices.Equal(col.InitialSections, []string{"chats"}) || len(col.ReadStates) != 0 {
						t.Fatalf("expected a first pass without read state: %+v", col)
					}
					if len(col.Channels) != 2 || len(col.Messages) != 3 || len(col.Warnings) != 0 {
						t.Fatalf("unexpected counts: channels=%d messages=%d warnings=%v",
							len(col.Channels), len(col.Messages), col.Warnings)
					}
					refs := []string{col.Messages[0].Ref, col.Messages[1].Ref, col.Messages[2].Ref}
					if !slices.Equal(refs, []string{"gm:msg-g1", "gm:msg-n1", "gm:msg-n2"}) {
						t.Fatalf("unexpected message order: %v", refs)
					}
					owned := col.Messages[2]
					if !owned.FromOwner || owned.Author.Phone != testOwnerTel || owned.ChannelRef != "gm:"+testNadiaConv {
						t.Fatalf("expected the owner message of the phone: %+v", owned)
					}
					if col.Messages[1].FromOwner || col.Messages[1].Author.Phone != testNadiaTel || col.Messages[1].Author.Name != "Nadia Essai" {
						t.Fatalf("unexpected incoming author: %+v", col.Messages[1].Author)
					}
					group := col.Channels[0]
					if col.Channels[1].Type == core.ChannelTypeGroupChat {
						group = col.Channels[1]
					}
					if group.Ref != "gm:"+testGroupConv || group.Type != core.ChannelTypeGroupChat || group.Title != "Famille" || len(group.Members) != 3 {
						t.Fatalf("unexpected group channel: %+v", group)
					}
					var cursors map[string]chatCursor
					if err := json.Unmarshal(col.Cursors["chats"], &cursors); err != nil || len(cursors) != 2 {
						t.Fatalf("unexpected cursors: %v %v", cursors, err)
					}
					known := cursors["gm:"+testNadiaConv]
					if known.TS != "2026-01-15T09:05:00Z" || known.Unread == nil || !*known.Unread || known.LastID != "msg-n2" {
						t.Fatalf("unexpected chat cursor: %+v", known)
					}
					if quiet := cursors["gm:"+testGroupConv]; quiet.Unread == nil || *quiet.Unread {
						t.Fatalf("a chat the bridge says read keeps a known read state: %+v", quiet)
					}
				},
			},
			{
				Name: "read chat",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{Ref: "gm:" + testNadiaConv, After: testFirstStamp, Limit: 20})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "gm:msg-n2" || !msgs[0].FromOwner {
						t.Fatalf("unexpected ReadChat messages: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/group_members.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "gm:"+testGroupConv)
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					phones := make([]string, 0, len(members))
					for _, member := range members {
						phones = append(phones, member.Phone)
					}
					if !slices.Equal(phones, []string{testOwnerTel, testNadiaTel, testClaireTel}) {
						t.Fatalf("expected owner first and the hidden contact left out, got %+v", members)
					}
				},
			},
			{
				Name: "list attachments",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/list_attachments.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ListAttachments(ctx, "gm:msg-g1")
				},
				Check: func(t *testing.T, value any) {
					files := value.([]core.SourceFile)
					if len(files) != 1 || files[0].ID != testGroupConv+"::msg-g1::part-1" || files[0].Name != "photo.jpg" ||
						files[0].Type != "image/jpeg" || files[0].Size != 15 {
						t.Fatalf("unexpected attachments: %+v", files)
					}
				},
			},
			{
				Name: "read attachment",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_attachment.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{
						MessageRef: "gm:msg-g1", FileID: testGroupConv + "::msg-g1::part-1",
					})
				},
				Check: func(t *testing.T, value any) {
					att := value.(core.AttachmentContent)
					if att.Name != "photo.jpg" || att.Type != "image/jpeg" || string(att.Content) != "0123456789abcde" {
						t.Fatalf("unexpected attachment: %q %q %q", att.Name, att.Type, att.Content)
					}
				},
			},
		},
	})
}

func TestGMessagesRegistryAndSettings(t *testing.T) {
	registry := connectors.NewRegistry()
	if err := Register(registry, nil); err != nil {
		t.Fatalf("register gmessages: %v", err)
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
	if caps.RefPrefix != "gm" || caps.MaxTextRunes != 4096 || !caps.PlainTextOnly || !caps.RoutesByChannel || !caps.Chats {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}

	gm := c.(*Connector)
	for _, rendered := range []string{
		fmt.Sprint(gm), fmt.Sprintf("%v", gm), fmt.Sprintf("%+v", gm), fmt.Sprintf("%#v", gm),
		fmt.Sprintf("%+v", *gm), fmt.Sprintf("%#v", *gm), fmt.Sprintf("%+v", gm.settings), fmt.Sprintf("%#v", gm.settings),
	} {
		for _, secret := range []string{testSecretTok, testBaseURL, testOwnerTel} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("secret %q leaked in rendering %q", secret, rendered)
			}
		}
	}
	if rawJSON, err := json.Marshal(gm); err != nil || strings.Contains(string(rawJSON), testSecretTok) {
		t.Fatalf("json.Marshal leaked or failed: %v %s", err, rawJSON)
	}

	// A missing URL or token refuses without exposing the other secret.
	for _, key := range []string{"GMESSAGES_URL", "GMESSAGES_TOKEN"} {
		missing := baseSettings()
		missing[key] = ""
		_, err := openWithTransport(t, missing, contracttest.NewTape(), nil)
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || strings.Contains(err.Error(), testSecretTok) {
			t.Fatalf("expected auth_required without %s, got %v", key, err)
		}
	}
	for _, badURL := range []string{"http://public.example.com", "https://user:pass@bridge.example.test"} {
		bad := baseSettings()
		bad["GMESSAGES_URL"] = badURL
		_, err := openWithTransport(t, bad, contracttest.NewTape(), nil)
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeConfigInvalid {
			t.Fatalf("expected config_invalid for %q, got %v", badURL, err)
		}
	}

	// Draft mode by default, and a national owner number read with the default country code.
	draft := baseSettings()
	delete(draft, "ENVOI")
	draft["GMESSAGES_PHONE"] = "06 39 98 00 01"
	draftConn, err := openWithTransport(t, draft, contracttest.NewTape(), mapConfig{"general.default_country_code": "33"})
	if err != nil {
		t.Fatalf("open draft connector: %v", err)
	}
	mode, _ := connectors.Ability[core.ConnectorSendMode](draftConn, "envoi_mode", nil)
	if draftOnly, err := mode.DraftOnly(context.Background()); err != nil || !draftOnly {
		t.Fatalf("expected DraftOnly=true, got %v, %v", draftOnly, err)
	}
	rights, _ := draftConn.Rights(context.Background())
	if !slices.Equal(rights.Scopes, []string{"gmessages:read"}) {
		t.Fatalf("unexpected draft rights scopes: %v", rights.Scopes)
	}
	owner, _ := draftConn.Owner(context.Background())
	if !slices.Equal(owner.Phones, []string{testOwnerTel}) {
		t.Fatalf("expected the owner number read with the default country code, got %+v", owner)
	}
}
