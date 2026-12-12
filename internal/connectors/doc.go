// Package connectors holds the adapters of the external systems: Microsoft 365, Gmail, IMAP and the demo.
//
// An adapter is the only code that leaves the machine. It reads and writes a remote account on behalf of the core,
// behind the port that layer declares, and never decides on its own whether an action is allowed.
package connectors
