// The port behind `visum connection` for the connectors that check a live system: an IMAP server, an HTTP gateway or
// bridge. It is apart from ConnectorSignIn, which opens an interactive OAuth flow.

package core

import "context"

// ConnectorConnectionProbe answers the connection object of a connector whose settings are valid. rights is the
// `droits` object read from the stored settings, placed in the answer as the reference does. With stateOnly nothing
// is started (no pairing). The answer may carry a one-time pairing code: it is shown, never stored nor logged.
type ConnectorConnectionProbe interface {
	ConnectionCheck(ctx context.Context, stateOnly bool, rights OrderedObject) (OrderedObject, error)
}
