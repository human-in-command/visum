// Package imap implements the standard IMAP/SMTP connector adapter for Visum using the Go standard library only.
//
// Reading collects messages via IMAP4rev1 (EXAMINE read-only, UIDVALIDITY tracking, UID pagination), parses
// RFC-5322/MIME payloads and iCalendar invitations in pure Go, searches mailboxes, locates moved messages by
// Message-ID, and reads attachments in memory. Writing enforces pre-flight authorization, builds RFC-5322/MIME
// messages, parses them back for defense-in-depth verification (recipients, attachments, subject), strips Bcc
// headers before SMTP delivery, and defaults to IMAP Drafts APPEND unless ENVOI=direct is explicitly set.
package imap
