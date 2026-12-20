// Package connectors holds what the adapters of the external systems share (ADR 0002): the registry that opens a
// connector by its name, the HTTP transport and the client that classifies every answer, and the reading of the stored
// settings. The adapters themselves (Microsoft 365, Gmail, IMAP, the demo, the messaging gateways) are packages of
// their own below this one, as the external router and the control bridge are.
//
// An adapter implements the ports of the core (core.ConnectorRead, core.ConnectorWrite and the abilities it has) and
// proves it against the contract suite of the contracttest package, offline. It depends on the core and on net/http,
// never on the store: it executes what was decided, and decides nothing.
package connectors
