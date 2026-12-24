// Package connectors is the registry of the adapters and what they share (ADR 0002): the HTTP client and the stored settings.
// An adapter proves itself against contracttest, offline, and never depends on the store: it executes what was decided.
package connectors
