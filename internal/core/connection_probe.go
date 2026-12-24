package core

import "context"

// The answer may carry a one-time pairing code: it is shown, never stored nor logged.
type ConnectorConnectionProbe interface {
	ConnectionCheck(ctx context.Context, stateOnly bool, rights OrderedObject) (OrderedObject, error)
}
