// Package ipc carries one CLI call over a local socket, so the agent's user never reads Visum's database or secrets (#338, #679).
// One connection carries one request. It opens no network port and uses the standard library only.
package ipc
