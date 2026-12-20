// Package notifier delivers the wake-up line to the owner by the configured channel (ported from
// `assistant/notification.py`): the control bridge, a wake command run without a shell, or the self-notes chat
// through the core.NotesSender port. It only executes: the core rules decide, and a failure is answered as a fact
// (ok=false and a detail) so a wake-up is never lost because its notification failed.
package notifier
