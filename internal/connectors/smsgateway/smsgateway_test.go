package smsgateway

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
	testOwnerTel   = "+33639980102"
	testNadiaTel   = "+33639980203"
	testClaireTel  = "+12025550103"
	testBaseURL    = "https://sms-gateway.example.test"
	testUser       = "demo_user"
	testSecretPass = "demo-secret-pass-value"
)

func baseSettings() map[string]string {
	return map[string]string{
		"SMS_GATEWAY_URL":      testBaseURL,
		"SMS_GATEWAY_USER":     testUser,
		"SMS_GATEWAY_PASSWORD": testSecretPass,
		"SMS_GATEWAY_PHONE":    "+33 6 39 98 01 02",
		"ENVOI":                "direct",
	}
}

func openWithTransport(
	t testing.TB, settingsMap map[string]string, transport http.RoundTripper, cfg core.Config,
) (*Connector, error) {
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

type mapConfig map[string]string

func (m mapConfig) Value(section, key string) (string, bool) {
	v, ok := m[section+"."+key]
	return v, ok
}
func (mapConfig) Bool(_, _ string) (bool, bool)    { return false, false }
func (mapConfig) Int(_, _ string) (int, bool)      { return 0, false }
func (mapConfig) Section(string) map[string]string { return map[string]string{} }

func TestSMSGatewayContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       baseSettings(),
		SecretSettings: []string{"SMS_GATEWAY_PASSWORD"},
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) },
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || !slices.Equal(rights.Scopes, []string{"sms:read", "sms:send"}) {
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
						!slices.Equal(owner.MessagingIDs, []string{"sms:" + testOwnerTel}) {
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
					if len(col.Messages) != 3 || len(col.Channels) != 3 {
						t.Fatalf("unexpected counts: channels=%d messages=%d", len(col.Channels), len(col.Messages))
					}
					refs := []string{col.Messages[0].Ref, col.Messages[1].Ref, col.Messages[2].Ref}
					if !slices.Equal(refs, []string{"sms:sms-1", "sms:sms-2", "sms:sms-3"}) {
						t.Fatalf("unexpected message order: %v", refs)
					}
					for _, msg := range col.Messages {
						if msg.Read != nil {
							t.Fatalf("sms_gateway reports no read state, got %v for %s", *msg.Read, msg.Ref)
						}
					}
					for _, ch := range col.Channels {
						if ch.Unread != nil {
							t.Fatalf("sms_gateway reports no unread flag, got %v for %s", *ch.Unread, ch.Ref)
						}
					}
					if col.Channels[2].Ref != "sms:INFO-EXAMPLE" || len(col.Channels[2].Members) != 0 {
						t.Fatalf("non-phone sender keeps no member: %+v", col.Channels[2])
					}
					var since string
					if err := json.Unmarshal(col.Cursors["depuis"], &since); err != nil || since != "2026-12-10T10:00:00Z" {
						t.Fatalf("unexpected depuis cursor: %s %v", col.Cursors["depuis"], err)
					}
				},
			},
			{
				Name: "collect full last page",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/collect_full_page.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{
						"chats": json.RawMessage(`{}`), "depuis": json.RawMessage(`"2026-12-10T07:00:00Z"`),
					}})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					want := core.CollectionGap{Channel: "inbox", From: "2026-12-10T07:00:00Z",
						To: "2026-12-10T10:00:00Z", Reason: core.GapPageLimit}
					// the page is filled with empty objects too: one unreadable message, named once and recorded once
					var unreadable []core.CollectionGap
					for _, gap := range col.Gaps {
						if gap.Reason == core.GapUnreadableMessage {
							unreadable = append(unreadable, gap)
						}
					}
					if len(col.Messages) != 10 || len(unreadable) != 1 || !slices.Contains(col.Gaps, want) ||
						len(col.Gaps) != 2 {
						t.Fatalf("messages=%d gaps=%+v", len(col.Messages), col.Gaps)
					}
				},
			},
			{
				Name: "read chat",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{
						Ref: "sms:" + testNadiaTel, After: "2026-12-10T08:00:00Z", Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "sms:sms-1" {
						t.Fatalf("unexpected ReadChat messages: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "sms:"+testNadiaTel)
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 1 || members[0].Phone != testNadiaTel || members[0].MessagingID != "sms:"+testNadiaTel {
						t.Fatalf("unexpected ChatMembers: %+v", members)
					}
				},
			},
			{
				Name: "list attachments",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/list_attachments.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ListAttachments(ctx, "sms:sms-2")
				},
				Check: func(t *testing.T, value any) {
					files := value.([]core.SourceFile)
					if len(files) != 1 || files[0].ID != "sms-2::7" || files[0].Name != "photo.jpg" {
						t.Fatalf("unexpected ListAttachments: %+v", files)
					}
				},
			},
			{
				Name: "read attachment binary",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_attachment_binary.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "sms:sms-2", FileID: "sms-2::7"})
				},
				Check: func(t *testing.T, value any) {
					got := value.(core.AttachmentContent)
					if got.Name != "photo.jpg" || got.Type != "image/jpeg" || string(got.Content) != "photo-bytes" {
						t.Fatalf("unexpected binary attachment: %+v", got)
					}
				},
			},
			{
				Name: "read attachment json",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_attachment_json.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "sms:sms-2", FileID: "sms-2::7"})
				},
				Check: func(t *testing.T, value any) {
					got := value.(core.AttachmentContent)
					if got.Name != "photo2.jpg" || got.Type != "image/jpeg" || string(got.Content) != "other-bytes" {
						t.Fatalf("unexpected JSON attachment: %+v", got)
					}
				},
			},
		},
		Writes: smsGatewayWriteCases(t),
	})
}

func TestRegisterSettingsRedactionAndMode(t *testing.T) {
	ctx := context.Background()
	registry := connectors.NewRegistry()
	if err := Register(registry, nil); err != nil {
		t.Fatalf("register sms_gateway: %v", err)
	}
	if err := Register(registry, nil); err == nil {
		t.Fatal("duplicate registration must fail")
	}

	// Missing required settings and public HTTP URL are refused with no secret in error.
	for _, mutate := range []func(map[string]string){
		func(m map[string]string) { delete(m, "SMS_GATEWAY_URL") },
		func(m map[string]string) { delete(m, "SMS_GATEWAY_USER") },
		func(m map[string]string) { delete(m, "SMS_GATEWAY_PASSWORD") },
		func(m map[string]string) { m["SMS_GATEWAY_URL"] = "http://phone.example.test:8080" },
	} {
		cfg := baseSettings()
		mutate(cfg)
		if _, err := openWithTransport(t, cfg, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			t.Fatal("open must not dial")
			return nil, nil
		}), nil); err == nil || strings.Contains(err.Error(), testSecretPass) {
			t.Fatalf("expected clean settings error, got %v", err)
		}
	}

	// DraftOnly, Rights without direct send, and strict formatting redaction.
	draft := baseSettings()
	draft["ENVOI"] = "brouillon"
	conn, err := openWithTransport(t, draft, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("unexpected network")
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if draftOnly, _ := conn.DraftOnly(ctx); !draftOnly {
		t.Fatal("ENVOI=brouillon must report DraftOnly=true")
	}
	if rights, _ := conn.Rights(ctx); !slices.Equal(rights.Scopes, []string{"sms:read"}) {
		t.Fatalf("unexpected scopes: %+v", rights.Scopes)
	}
	rendered := fmt.Sprintf("%s %v %+v %#v", conn, conn.settings, conn.settings, conn)
	for _, leaked := range []string{testSecretPass, testUser, testBaseURL, testOwnerTel} {
		if strings.Contains(rendered, leaked) {
			t.Fatalf("formatted connector leaked %q in %q", leaked, rendered)
		}
	}
	if members, err := conn.ChatMembers(ctx, "sms:INFO-EXAMPLE"); err != nil || len(members) != 0 {
		t.Fatalf("non-phone channel has no members: %+v %v", members, err)
	}
	if _, err := conn.ReadMail(ctx, "sms:sms-1"); err == nil {
		t.Fatal("ReadMail must be refused")
	}

	// National phone numbers normalize only when general.default_country_code is configured.
	natConn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, []any{}), nil
	}), mapConfig{"general.default_country_code": "33"})
	if err != nil {
		t.Fatal(err)
	}
	natMembers, err := natConn.ChatMembers(ctx, "sms:06 39 98 02 03")
	if err != nil || len(natMembers) != 1 || natMembers[0].Phone != testNadiaTel {
		t.Fatalf("expected national number normalized with default_country_code: %+v %v", natMembers, err)
	}
}

func TestAttachmentGuardsAndErrors(t *testing.T) {
	ctx := context.Background()
	calls := 0
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(200, []any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "sms:", "sms:../x", "a/b", "a?b"} {
		if _, err := conn.ListAttachments(ctx, bad); err == nil {
			t.Fatalf("ListAttachments(%q) must refuse", bad)
		}
		if _, err := conn.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: bad, FileID: "1"}); err == nil {
			t.Fatalf("ReadAttachment(MessageRef=%q) must refuse", bad)
		}
	}
	for _, badID := range []string{"", "7", "sms-2::", "::7", "sms-2::../x"} {
		if _, err := conn.ReadAttachment(ctx, core.AttachmentQuery{FileID: badID}); err == nil {
			t.Fatalf("ReadAttachment(FileID=%q) must refuse", badID)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid attachment references must make 0 HTTP calls, got %d", calls)
	}

	// Missing attachment returns 404 with a translated message, never a raw msg.* key.
	_, err = conn.ListAttachments(ctx, "sms:missing-id")
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Status != http.StatusNotFound || strings.Contains(err.Error(), "msg.") {
		t.Fatalf("expected translated 404 error without raw key, got %v", err)
	}

	// Declared size over limit and invalid JSON attachment payload.
	serveMeta := func(size int64, makeResp func() *http.Response) *Connector {
		c, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.EscapedPath() == "/inbox" {
				return jsonResponse(200, []map[string]any{{
					"id": "sms-2", "sender": testClaireTel, "createdAt": "2026-12-10T09:00:00Z",
					"attachments": []map[string]any{{"partId": 7, "name": "big.bin", "size": size}},
				}}), nil
			}
			return makeResp(), nil
		}), nil)
		return c
	}
	q := core.AttachmentQuery{MessageRef: "sms:sms-2", FileID: "sms-2::7", MaxBytes: 16}
	if _, err := serveMeta(32, func() *http.Response { return textResponse(200, "x", nil) }).ReadAttachment(ctx, q); err == nil {
		t.Fatal("oversized declared attachment must be refused")
	}
	for name, makeResp := range map[string]func() *http.Response{
		"bad base64": func() *http.Response { return jsonResponse(200, map[string]any{"data": "not!base64"}) },
		"null data":  func() *http.Response { return jsonResponse(200, map[string]any{"data": nil}) },
		"no data":    func() *http.Response { return jsonResponse(200, map[string]any{"ok": true}) },
	} {
		if _, err := serveMeta(4, makeResp).ReadAttachment(ctx, q); err == nil {
			t.Fatalf("%s: expected unreadable error", name)
		}
	}
}
