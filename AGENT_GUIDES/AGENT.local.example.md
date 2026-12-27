# AGENT.local.md — Local Rules for This Machine (example)

Copy this file to `AGENT.local.md` at the root of your main checkout (it is gitignored) and adapt it. Agents read it after [AGENTS.md](../AGENTS.md). Keep here only what is specific to this machine or operator: it may add constraints, never relax a rule from `AGENTS.md`. Every value below is a placeholder.

## Operator

- Language for chat with the operator: English (the repository itself stays in English).
- Who may approve merges, deployments, releases, and live account tests: the operator only.

## Publication Window

- On weekdays from 08:00 to 20:00 (local time), do not publish anything on GitHub: no push, pull request, issue, comment, or release.
- During the day, work locally as usual (worktrees, commits, local merges into `main`, pure unit tests); publish in one batch in the evening or at the weekend.
- Exception only with the operator's explicit approval for that case.

## Local Deployment and Schedulers

- Installed launcher: `<path to launcher, e.g. ~/.local/bin/visum>`.
- Active scheduler on this host: systemd user units (`~/.config/systemd/user/`), macOS LaunchAgents (`~/Library/LaunchAgents/`), or Windows Task Scheduler (`\Assistant\`).
- Config file: `<path to assistant.ini>`.
- Backups: `<backup directory outside the repository>`, verified before every upgrade.

## Live Accounts and Test Data

- Never run commands against the owner's live accounts outside scheduled routines without explicit approval.
- For isolated CLI trials, use `visum demo` or a temporary `--db` path under a throwaway directory.
- Never paste database content, message excerpts, or real contact names into public issues, commits, or pull requests.

## Shared Host

- Cap the Go tools when this machine runs other services: `GOMAXPROCS=2` and `-p 2` on `go build`, `go vet` and `go test`, `--concurrency=2` on `golangci-lint` ([testing](testing.md)).
- Where heavy builds and full test runs go instead: `<CI, or another machine>`.

## Local Tooling

- Extra local leak-gate terms: `~/.config/assistant/leak-gate.txt` (never versioned).
- Extra test or capture tools available on this machine, and where they live.
