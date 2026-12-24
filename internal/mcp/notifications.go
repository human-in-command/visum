// Notifications share the framing's write mutex: they never interleave with responses on stdout.

package mcp

type Notifier interface {
	// Safe for concurrent use: writes are serialized with the responses.
	SendNotification(method string, params any) error
}

type writerNotifier struct {
	frame *framing
}

func newWriterNotifier(f *framing) *writerNotifier {
	return &writerNotifier{frame: f}
}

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

var _ Notifier = (*writerNotifier)(nil)
