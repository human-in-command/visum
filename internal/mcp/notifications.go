// Decoupled notification/wake-up seam: a Notifier lets future MCP server-push wake-ups plug in cleanly
// without changing tool dispatch. Sends go through the framing's own write mutex so notifications and
// JSON-RPC responses never interleave on stdout.

package mcp

// Notifier sends one server-push notification on the JSON-RPC transport without expecting a response.
type Notifier interface {
	// SendNotification sends one notification (method, params) to the client. It is safe for concurrent use:
	// the implementation serializes writes with the server's responses through the shared framing mutex.
	SendNotification(method string, params any) error
}

// writerNotifier is a Notifier bound to the server's framing: every write goes through framing.writeLine, the
// same locked path the JSON-RPC responses take.
type writerNotifier struct {
	frame *framing
}

// newWriterNotifier returns a Notifier that writes notifications through f.
func newWriterNotifier(f *framing) *writerNotifier {
	return &writerNotifier{frame: f}
}

// SendNotification writes one JSON-RPC notification (no id) through the framed writer, atomically with
// respect to any response the server is writing on the same framing.
func (n *writerNotifier) SendNotification(method string, params any) error {
	note := struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	return n.frame.writeLine(note)
}

// Assert that writerNotifier implements Notifier.
var _ Notifier = (*writerNotifier)(nil)
