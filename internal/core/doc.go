// Package core is the pure functional core of Visum: the domain rules and the guardrails.
//
// Nothing here reads or writes a file, opens a network connection, runs SQL or reads the clock. A rule receives every
// fact it needs (a timestamp, a stored state), so a decision can be replayed and tested offline, and a refusal always
// comes from code, never from a prompt.
package core
