// The typed mail fields read back from their rows (visum#821). Pure: rows are values, no database.

package store

import (
	"reflect"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestMailFactsOfRow(t *testing.T) {
	got := mailFactsOfRow(map[string]any{
		"kind": "ordinary", "auto_submitted": "auto_generated", "precedence": "list", "list_id": "news.example.com",
		"unsubscribe": "link", "importance": "low", "read_receipt_requested": int64(1), "dmarc": "pass",
		"notification_reason": "absent", "flagged": int64(0), "in_reply_to": "<first@example.com>",
	})
	want := &core.SourceMailFacts{Kind: "ordinary", AutoSubmitted: "auto_generated", Precedence: "list",
		ListID: "news.example.com", Unsubscribe: "link", Importance: "low", ReadReceiptRequested: true, DMARC: "pass",
		NotificationReason: "absent", InReplyTo: "<first@example.com>"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v want %+v", got, want)
	}
}
