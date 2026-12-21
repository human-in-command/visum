// Package ipc carries one CLI call over a local Unix-domain socket, so that the agent's user never needs to
// read Visum's database or secrets (#338, #679): a server that hands each request to a Runner, a thin client
// that replays its output and exit code verbatim, the frame format between them, and the permission rules of
// the socket. It opens no network port and uses the standard library only.
//
// One connection carries one request. The client sends one request frame; the server answers with stdout and
// stderr frames as they are produced, then one exit frame, or one error frame when it cannot run the request.
package ipc
