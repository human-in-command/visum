# Security: Reporting, Disclosure, Guardrails, and Sensitive Code

Visum gives an AI agent controlled access to an owner's messaging, email, and calendar accounts without granting unrestricted write authority. The full threat model, security architecture, and known limitations live in [.github/SECURITY.md](../../.github/SECURITY.md); this guide covers how agents handle vulnerabilities and which code areas require extra care.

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
| Pre-flight and send reservation (`assistant/noyau/preflight.py`, `assistant/noyau/regles.py`, `assistant/services_*.py`) | Two-step open/confirm with SHA-256 payload hash, 20-minute TTL, single-use atomic reservation, live `discussion_a_bouge` check, group-member fingerprint, commitment barrier (`--commitment yes`), and `visum auto suspend` kill switch |
| Owner approval (`assistant/paroles.py`) | Empty or blank `--approval` always fails with one `approval_missing`; under `[approval] verify = notes \| bridge`, declared approvals and mandates granted on them authorize nothing; `--dry-run` checks approvals without recording or caching them |
| Email and attachments (`assistant/noyau/mail.py`, `assistant/services_mail.py`) | Never automatic (`mail_auto_interdit`); explicit `--to`/`--cc`/`--bcc` only (no implicit recipients; BCC empty unless declared, never inherited, sealed like to/cc, refused by a connector without `COPIE_CACHEE`); draft read-back before send; `--attach` blocks secret/state directories, secret filenames, and forbidden extensions (`piece_interdite`) |
| Secrets and file protection (`assistant/noyau/schema.py`, `assistant/plateforme.py`, `assistant/services_connexion.py`, `assistant/sauvegarde.py`) | Connector tokens and app settings live only in the SQLite `secret` table, never printed in stdout, `--json`, logs, or exceptions; directories `0700`, files/backups `0600` (user-SID NTFS ACLs on Windows); backups carry secrets |
| Connectors and control bridge (`assistant/connecteurs/`, `assistant/pont.py`) | External commands execute via argument list with no shell; connector errors never include tokens; uncertain writes after send lock the reservation (`write_uncertain`, exit `4`) instead of retrying |
| Search and pre-flight excerpts (`assistant/noyau/recherche.py`) | `masquer_secrets` redacts tokens, keys, passwords, and long hex/base64 strings before truncation |

## Everyday Hygiene

- Never commit real names, email addresses, private domains, tenant/client IDs, tokens, databases, or logs; use synthetic fixtures everywhere.
- No check sees a name or a situation told in prose: the author rereads each text, above all tickets and pull requests, and writes no personal data at all.
- Keep zero mandatory third-party runtime dependencies in `assistant/`; pin GitHub Actions by commit SHA.
- Run `python3 tools/leak_gate.py check` before every push and `python3 tools/leak_gate.py text` before posting or editing any GitHub issue or pull request.
- Never weaken a guardrail (`preflight`, `--approval`, attachment check, leak-gate rule) to make a test or workflow pass.
