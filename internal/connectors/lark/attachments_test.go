package lark

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestAttachmentsVerificationAndSizeCap(t *testing.T) {
	token := storedToken(time.Hour)
	transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/open-apis/im/v1/messages/om_wrong_chat":
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"message_id":  "om_wrong_chat",
							"chat_id":     "oc_other",
							"msg_type":    "file",
							"create_time": "1768468200000",
							"body":        map[string]any{"content": `{"file_key":"fk_1","file_name":"secret.pdf"}`},
						},
					},
				},
			}), nil
		case "/open-apis/im/v1/messages/om_big":
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"message_id":  "om_big",
							"chat_id":     "oc_1",
							"msg_type":    "file",
							"create_time": "1768468200000",
							"body":        map[string]any{"content": `{"file_key":"fk_big","file_name":"large.bin"}`},
						},
					},
				},
			}), nil
		case "/open-apis/im/v1/messages/om_big/resources/fk_big":
			return rawResponse(http.StatusOK, strings.Repeat("x", 64), http.Header{
				"Content-Type": {"application/octet-stream"},
			}), nil
		case "/open-apis/im/v1/messages/om_img":
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"message_id":  "om_img",
							"chat_id":     "oc_1",
							"msg_type":    "image",
							"create_time": "1768468200000",
							"body":        map[string]any{"content": `{"image_key":"img_42"}`},
						},
					},
				},
			}), nil
		case "/open-apis/im/v1/messages/om_img/resources/img_42":
			if req.URL.Query().Get("type") != "image" {
				return jsonResponse(http.StatusBadRequest, map[string]any{"code": 234001}), nil
			}
			return rawResponse(http.StatusOK, "png-bytes", http.Header{"Content-Type": {"image/png"}}), nil
		default:
			return jsonResponse(http.StatusOK, map[string]any{"code": 230011, "msg": "not found"}), nil
		}
	})

	c, _ := openTestConnector(t, baseSettings(), &token, transport)

	_, err := c.ListAttachments(context.Background(), "lk:oc_1/om_wrong_chat")
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != codeNotFound {
		t.Fatalf("expected not_found on chat_id mismatch, got %v", err)
	}

	_, err = c.ReadAttachment(context.Background(), core.AttachmentQuery{
		MessageRef: "lk:oc_1/om_big",
		FileID:     "file:fk_big",
		MaxBytes:   16,
	})
	if !errors.As(err, &ce) || !strings.Contains(ce.Reason, "exceeds maximum size") {
		t.Fatalf("expected attachment_too_large error, got %v", err)
	}

	att, err := c.ReadAttachment(context.Background(), core.AttachmentQuery{
		MessageRef: "lk:oc_1/om_img",
		FileID:     "image:img_42",
	})
	if err != nil || att.Type != "image/png" || string(att.Content) != "png-bytes" {
		t.Fatalf("expected image download, got %+v %v", att, err)
	}

	if _, err := c.ListAttachments(context.Background(), "invalid-ref"); err == nil {
		t.Fatal("expected error on invalid messageRef")
	}
	if _, err := c.ReadAttachment(context.Background(), core.AttachmentQuery{
		MessageRef: "lk:oc_1/om_img",
		FileID:     "file:unknown",
	}); !errors.As(err, &ce) || ce.Code != codeNotFound {
		t.Fatalf("expected not_found on missing file id, got %v", err)
	}
}
