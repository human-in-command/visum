# Security: Reporting, Disclosure, Guardrails, and Sensitive Code

Visum gives an AI agent controlled access to an owner's messaging, email, and calendar accounts without granting unrestricted write authority. The full threat model, security architecture, and known limitations live in [.github/SECURITY.md](../.github/SECURITY.md); this guide covers how agents handle vulnerabilities and which code areas require extra care.

## Handling a Vulnerability

- **Never disclose an unfixed weakness in public**: no GitHub issue, pull request title or body, commit message, discussion, comment, or release note describing it before a fixed version ships.
- Report vulnerabilities privately through **GitHub Private Vulnerability Reporting** ([Security Advisories](https://github.com/human-in-command/visum/security/advisories)), or alert the maintainer so they open the advisory.
- Prepare the fix in a private advisory fork or an unpushed local branch. Keep commit wording neutral until release (for example, "Tighten attachment path check").
- After the fixed version is released, publish the advisory and describe the fix in the GitHub Release notes.
- Found a secret or personal data in Git history or a public artifact? Treat it as compromised immediately: alert the maintainer, rotate the credential first, then clean up history or withdraw the affected artifact.

## Code That Needs Extra Care

Changes in these areas must include negative unit tests proving that invalid, unconfirmed, or unauthorized actions are refused (exit code `3`, or `6` for expired pre-flight / moved conversation):

| Area | Rule to preserve |
|---|---|
| Pre-flight and send reservation (`internal/core/preflight_*.go`, `internal/core/guard_*.go`, `cmd/visum/write_*.go`) | Two-step open/confirm with SHA-256 payload hash, 20-minute TTL, single-use atomic reservation, live `discussion_a_bouge` check, group-member fingerprint, commitment barrier (`--commitment yes`), and `visum auto suspend` kill switch |
| Owner approval (`internal/core/approval_*.go`, `internal/store/approval_gate.go`) | Empty or blank `--approval` always fails with one `approval_missing`; under `[approval] verify = notes \| bridge`, declared approvals and mandates granted on them authorize nothing; `--dry-run` checks approvals without recording or caching them |
| Email and attachments (`internal/core/mail_write_*.go`, `cmd/visum/write_mail*.go`) | Never automatic (`mail_auto_interdit`); explicit `--to`/`--cc`/`--bcc` only (no implicit recipients; BCC empty unless declared, never inherited, sealed like to/cc, refused by a connector without blind copy support); draft read-back before send; `--attach` blocks secret/state directories, secret filenames, and forbidden extensions (`piece_interdite`) |
| Secrets and file protection (`internal/store/vault*.go`, `internal/store/backup.go`, `internal/platform/protect.go`) | Connector tokens and app settings live only in the SQLite `secret` table, never printed in stdout, `--json`, logs, or errors; directories `0700`, files/backups `0600` (user-SID NTFS ACLs on Windows); backups carry secrets |
| Connectors and control bridge (`internal/connectors/`) | External commands execute via argument list with no shell; connector errors never include tokens; uncertain writes after send lock the reservation (`write_uncertain`, exit `4`) instead of retrying |
| Search and pre-flight excerpts (`internal/core/search_secrets.go`) | `MaskSecrets` redacts tokens, keys, passwords, and long hex/base64 strings before truncation |

## Writes Under a Client Key's Reach (#794)

A key with a reach is cut by TEMP views over the conversation tables. A guard reading through them counts less than there is, so:

- **The target and what is shown go through the cut.** A target the cut does not show answers as a missing one (`outside_reach`, one text for both).
- **Every guard reads `main.`**: the automatic-send cap, the single use of an approval, the answered message, the duplicate or uncertain delivery, the member guards, mandates. Its refusal cites nothing out of reach: no number, no send id, no date. The guard queries are listed in `internal/store/reach_guards.go`, and `reach_guards_test.go` checks each one; a new guard goes into that list.
- **A write is opened by name** (the `reachWrite` field of `cmd/visum/command_catalog.go`), once its targets are checked (`cmd/visum/write_reach_gate.go`), its sending account is decided on the resolved account (none = refused), and a new row finds its parents in the reach (`reachInsertParents`). Everything else stays refused.

## What Belongs to One Client Key (#797)

A mandate, a cap or a suspension of one key never widens another, and the global suspension stays above them all. The rules are pure (`internal/core/key_scope.go`), and the store has one door for each: `modeRulesOnConn` for the mode lines, `mandateOnConn` for a mandate read by its id, `autoSuspendedOnConn` for the switches, `scopedCapsOnConn` for the caps. Never read `v_matrice` or weigh a mandate with a query of your own: it would count the mandate of another key.

## The Trial Copy Without Secrets (#913)

`backup --without-secrets` promises that no token, connection setting or usable client key is in the file. Every table has a rule in `internal/core/trial_copy.go` (kept, emptied or scrubbed): a migration that adds a table adds its rule, and `schema_test.go` fails without it. A new column that holds a secret, a provider's page token, a program to run, a path Visum may delete or the raw error of a provider, or a copy of one (a wake-up detail, a history line), needs a scrub statement in `internal/store/trial_copy.go`, even in a kept table. Strip in memory only: nothing to remove may reach a file before `VACUUM INTO`.

## Everyday Hygiene

- Never commit real names, email addresses, private domains, tenant/client IDs, tokens, databases, or logs; use synthetic fixtures everywhere.
- No check sees a name or a situation told in prose: the author rereads each text, above all tickets and pull requests, and writes no personal data at all.
- Keep dependencies to what `go.mod` lists, each with its license in `NOTICE`; pin GitHub Actions by commit SHA.
- Run `python3 tools/leak_gate.py check` before every push and `python3 tools/leak_gate.py text` before posting or editing any GitHub issue or pull request.
- The leak gate remembers the files it found clean, outside the repository, as salted digests only (no path, value or term). Each file is kept with the generation at which it was checked, and each value of the blacklist with the generation at which it appeared: a file is checked again only against the values added since. Any change of the gate, of the ticket patterns, of the owner terms or of the allowances empties that memory, and so does a missing, damaged or partial file. The memory is private, like the database: never share or commit it. `--no-cache` checks everything, and CI never uses the memory. Never make the gate skip a file it has not been checked against every value that matters.
- Never weaken a guardrail (`preflight`, `--approval`, attachment check, leak-gate rule) to make a test or workflow pass.
