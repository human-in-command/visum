# Changelog

Notable changes to Visum, most recent first. Versions follow `MAJOR.MINOR.PATCH`; while Visum is `0.x`, a minor
version may change the command line.

## Unreleased

## 0.4.0 — 2026-12-08

Breaking changes for calling scripts: new exit codes and error codes, approval declared by default, connector secrets
in the database, pull-based wake-up removed. See **Removed** and **Changed**.

### Added

- `preflight` and `propose` return a non-blocking `tone_check` (`score`, main features, `alert`) when a draft's form
  departs from the owner's messages in the same channel type (bullets, colon list, bold, headings, semicolons,
  exclamation marks, emoji, relative length; Bayesian prior when history is thin). Stored on the proposal
  (migration 27). Threshold 0.30, calibrated on real history (#20).
- `collection state` reports `covered_since` per account; `search` and `exchanges` return a `coverage` block and a
  one-line warning when an account is only covered recently, pointing to the source (`mail search`) (#36).
- `wakeup close N --messages <status>` qualifies the wake-up's still-open messages in the same step (reason
  `wakeup_closed`, `--dry-run` shows the counts); without it the result reports `open_messages` (#46).
- `message backfill-bursts [--dry-run|--apply]` closes burst messages left `proposed` after a completed send (#23).
- `channel list` reports `total` and `truncated`, with a one-line warning when the list is cut (#10).
- `welcome` and `preflight open`: an optional one-line `history` marker, shown only when a decision, lesson, person trust
  or fact, or resolved style has 3 or more versions (`v3 (n-1: …, n-2: …)`). Nothing is added to `welcome --short`;
  mandates have no replacement link and get no marker (#19).
- `tools/update_runtime.py`: moves a runtime checkout to the latest `vX.Y.Z` tag (or `origin/main` with `--main`) only
  when CI passed on that exact commit, after `visum backup`, fast-forward only, then `visum state`. Non-code checks such
  as the Pages `deploy` are ignored by default (`--ignore-check`) (#17, #40).
- **A public catalogue of error codes** ([`docs/ERRORS.md`](docs/ERRORS.md), generated from `assistant/erreurs.py`).
  Every failure now carries `error: {code, exit, family, message, reason, fix}` in the `--json` envelope, plus
  `subcode` (the blocking alert of `preflight_blocking_alert`) and `retry_after` (for `rate_limited`) when known.
  `message` is the stable meaning of the code, `reason` what happened in this call, `fix` the next step with the
  command to run. Refusals keep `refusal` and `refusals` unchanged; `error` describes the first refusal. Without
  `--json`, a `fix:` line follows the error on stderr. A test reads the source: no code is emitted outside the
  catalogue, no code of the catalogue is left unused.
- New codes for errors that were only `usage` or `external`: `not_found`, `message_not_found`, `person_not_found`,
  `preflight_not_found`, `proposal_not_found`, `event_not_found`, `channel_not_found`, `mandate_not_found`,
  `topic_not_found`, `state_conflict`, `already_exists`, `ambiguous_reference`, `config_invalid`, `auth_required`,
  `rate_limited`, `write_uncertain`, `bridge_failed`. Existing codes keep their name.

- **Routing (`route`, `repo`, `routing coverage`, `topic repo`) is public and modular.** Routers are chosen in
  `[routage]`: `base` (default, the database tables, no external service) or `commande` (an external project
  directory called on the command line, JSON contract in `assistant/routeurs/commande.py`), with a fallback
  router and a timeout. `route --text` routes a free text. Routing no longer requires the control bridge.
- **Leak gate for contributors** (`tools/leak_gate.py`): a `pre-push` hook (`install-hook`) and a CI step check
  every file and commit a push would publish for secrets, forbidden files, image metadata, the machine's identity,
  the blacklist of the local database and the owner's own terms. Findings never print the value found.

### Fixed

- A completed send closes every message its proposal covered (status `sent`, reason `burst_of_send #<send>`), except
  messages re-proposed after that send (#23).
- A commitment (`--commitment yes`) is allowed when any matching active rule carries a commitment mandate (unless the
  winning rule says `never`), even when a more specific rule wins the send mode (#51).
- A Teams chat is marked hot right after a successful send, so the reply is collected at once (#12).
- Teams reactions were never recorded since multi-account support: the reaction cursor upsert targeted a unique
  constraint that no longer exists, so every pass rolled back its reactions (#35).
- `collection state` read a stale legacy cursor row (`compte_id` = 0) instead of the active account's row. Migration 26
  deletes legacy cursor rows superseded by an active account's row (#1).
- `welcome`: the role text no longer says "in this repository"; it cites `README.md`, `AGENTS.md` and
  `guides/ASSISTANT.md` by absolute path of the installation, or by their GitHub URL at the installed version when they
  are not installed (#18).
- Tests: the cited-paths test checks only git-tracked files, so untracked local notes no longer make it fail (#4).
- **`--dry-run` with `--approval` writes nothing** (`send`, `chat`, `react`, `mail`, `agenda`): the approval is
  checked as for a real write, but a declared approval is no longer recorded and a verified one is no longer
  cached.
- **An empty or blank `--approval` is one `approval_missing`**, on every command: `react` and `agenda` no longer
  report it twice, and `mail` no longer takes it for an absent `--approval` (`proposal_missing`). An absent
  `--approval` behaves as before. One exception: `auto suspend` (the kill switch) never fails; it ignores an empty
  `--approval` with a warning and suspends.
- **`--help` of `--approval`** says, on every command, that it is where and when the owner said yes, verified only
  with `[approval] verify` (`send`, `react`, `proposal decide`, `message sender`, `message qualify` and
  `wakeup incoming` still cited a thread reference as the only form; `decision note` and `agenda block link` showed
  no help at all).
- **`visum welcome`** shows the active approval mode (`approval_verify`: `none`, `notes` or `bridge`, and what it
  means).

### Removed

- **Breaking**: the abandoned pull-based wake-up trial: `wakeup pull`, `wakeup pull-summary` and the
  `test_wakeup_fired` field of `welcome` are gone (#8).
- The import of legacy learning notes (`import learning|verify`), specific to the original installation.

### Changed

- Contribution flow: agent batches go through a branch, a pull request and CI; `main` is protected (pull request and
  the `Fast CI` check required, squash or rebase only); a repository pull request template replaces the organization's
  (#15, #16). GitHub Pages deployments are queued instead of cancelled (#40).
- **The owner's approval is declared by default** (`[approval] verify = none`). `--approval` is still required
  wherever it was, but it is now any non-empty text saying where and when the owner agreed (`"thread 12 msg 34"`,
  `"phone call, 12/07"`), recorded as given in the trace (send, decision, mandate; `ecritures.log` shows
  `declared: <text>`) and not verified. An empty `--approval` is refused (`approval_missing`). Mail users without
  Teams or a bridge can now approve a write. The pre-flight is unchanged. With a declared approval, Visum protects
  against mistakes (sealed text, recipients, a thread that moved, a single send), not against a malicious agent: for
  that, set `[approval] verify = notes` (owner's notes chat) or `bridge` (notes chat, plus thread messages read through
  the bridge), which keeps the previous verified behaviour; there, an approval declared earlier no longer counts, and
  a mandate granted on one stops opening `auto` until it is granted again. **What changes for a calling script**:
  nothing that used a verifiable reference is refused by default; refusals that check where the approval comes from
  (`approval_unverified`, `approval_outside_mode`, `approval_outside_thread`, `approval_predates`, `wrong_author`…)
  only occur with `verify` on.
- **Four new exit codes** (`0`, `2`, `3`, `4` keep their meaning): `5` not found, `6` conflict or stale state,
  `7` authentication, `8` rate limit. **What changes for a calling script**:
  - refusals `discussion_a_bouge` and `preflight_expired` exit `6` (was `3`); their envelope is unchanged;
  - an unknown message, person, pre-flight, proposal, event, channel, mandate, topic or record exits `5` (was `2`);
  - an object in the wrong state (already closed, decided, removed, not uncertain…) or a name that already exists
    exits `6` (was `2`);
  - a connector without a valid token (or an HTTP 401 that survives the token renewal) exits `7` (was `4`), an HTTP
    429 the connector does not retry exits `8` (was `4`);
  - those errors no longer report `error.code: "usage"` / `"external"` but the precise code; an uncertain write
    (timeout or 5xx once sent) reports `write_uncertain` (exit `4` unchanged): never replay it without checking;
  - a configuration error with `--json` now writes the envelope (`config_invalid`, exit `2`) instead of a line on
    stderr.
- **One migration chain for every installation.** The schema 0.3.2 shipped (numbered « 1 ») becomes migration 23,
  the start of the chain. A database created by 0.3.2 is recognised by its tables and renumbered 23 without any
  other change, then receives migration 24 (the `secret` table) and 25 (the routing tables); a new database gets
  the same chain. A database the chain does not know is refused and left untouched. Every later schema change is
  a numbered migration, the same everywhere.
- The routing tables have generic column names (output keys `directory_listed`, `directory_name`, `address`,
  `thread`); `repo qualify` takes `--directory-name` and `--directory-listed`.
- **Connector secrets live in the database.** Microsoft 365, Gmail and IMAP tokens and app settings (tenant and
  client IDs, Google client secret, IMAP/SMTP passwords) are stored in a new `secret` table of `assistant.db`
  instead of `token.json` / `app.env` files. Set them with `visum connection --settings` (standard input, hidden on
  a terminal); `visum connection --state` lists only the names of the stored keys. `visum backup` now carries the
  tokens: protect backups like the database.
- **Upgrading**: the first command on your default database moves the old files into it and renames them
  `*.migre` (kept for rollback). Delete those copies once everything works. Another database (`--db`,
  `ASSISTANT_DB`) takes them only with `visum connection --import-files`.

## 0.3.2

This release replaces every earlier one. The public history was rewritten from a single clean commit, and
releases 0.1.0 to 0.3.1 were withdrawn: they contained an internal example naming a real company. If you
installed one of them, upgrade (see "Upgrading" in the README); your database is migrated as before.

### Fixed

- **Commands that failed when copied** from the showcase site, the README and the guides (French names removed
  in 0.3.0: `preflight ouvrir`, `envoyer`, `veiller`, `--parole`, `phase set croisiere`…). Every `visum …`
  command cited in the documentation is now checked against the real command line by the test suite.
- **English output**: the remaining French keys and values in `--json` and text output (register, inventory,
  exchanges, pre-flight, approvals, styles), French table names in error messages, French mode names in rule
  explanations, and internal jargon in help texts.
- **`--help`** lists commands in English alphabetical order, and every command group has a description.
- **With `--json`, usage errors** (unknown command, bad value, missing argument) return the JSON envelope
  `{"ok": false, "error": {"code": "usage", …}}` with exit code 2, as documented.
- **Crashes**: `to-handle --checkpoint` without a value; `backup --dir` on an unusable folder (Python traceback);
  `--db` given as a bare file name.
- **`visum search`** returns the exact-word (FTS5) results when semantic search is not installed, with a warning,
  instead of an empty list.
- **`visum react --dry-run`** can be tried on the demo database.
- **Docker**: the examples create the mounted folders first (otherwise Docker creates them as root and Visum
  cannot write).
- **systemd units** call `visum` (they called a launcher that is not installed).

### Changed

- Some output names: `due` (was `from`) in learning signals, `address_form` with `informal_address` /
  `formal_address` in styles, `path` (was `way`) in send simulations, approvals labelled `thread N msg M`.
- Text output prints `key: value`.

### Documentation

- README: checksum verification, unsigned binaries (macOS Gatekeeper, Windows SmartScreen), an **Upgrading**
  section; SECURITY.md lists every outbound connection and what `--dry-run` may still read.

## 0.3.0

### Changed (breaking)

- **All names are in English**: commands, options, closed values and the keys of the `--json` output
  (`command`, `local_time`, `data`, `warnings`, `refusal`, `refusals`, `error`, `reason`, `rule`).
- **The old French names are no longer accepted**: no aliases remain on the command line, and the `json_keys = fr`
  setting and the `VISUM_JSON_KEYS` variable are gone. Scripts, agent skills and service units that still call
  `visum` with French names must switch to the English ones (`visum <command> --help` lists them). The display
  language is unchanged: `VISUM_LANG=fr` or `[general] langue = fr` still prints messages in French.

### Added

- **`visum demo`**: creates a fictional trial database in its own folder (`./visum-demo/demo.db`, `--dir` to choose
  another), to see Visum work without connecting an account. A trial database always uses the `demo` connector,
  whatever configuration is on the machine: it calls no service and nothing can be sent from it. The README
  examples run as-is on it (`visum --db visum-demo/demo.db …`).

## 0.2.0 and earlier

- 0.2.0: native IMAP/SMTP connector (standard library, drafts by default).
- 0.1.0: first public version (Microsoft 365 and Gmail connectors, pre-flight and visa gate, local memory).
