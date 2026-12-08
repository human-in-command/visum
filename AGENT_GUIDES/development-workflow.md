# Development Workflow: Issues, Worktrees, Merging, and Leak Gate

How a change moves from an issue to `main` and then to GitHub. External contributors follow the fork-and-PR checklist in [CONTRIBUTING.md](../CONTRIBUTING.md#pull-request-checklist); this guide covers tracking, the agentic worktree flow, local merging, and the leak gate.

## Source of Truth and Issue Tracking

- GitHub (`human-in-command/visum`) is the single source of truth. Local `main` tracks `origin/main`.
- Bugs, features, and tasks are tracked in [GitHub Issues](https://github.com/human-in-command/visum/issues), following the [Human in Command contribution guide](https://github.com/human-in-command/.github/blob/main/CONTRIBUTING.md) and [AI contribution policy](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md).
- Before starting work, sync local `main` and check recent history so work is not duplicated:

  ```bash
  git fetch origin && git switch main && git merge --ff-only origin/main
  git log --oneline -20
  ```

- Before creating or editing any public GitHub issue or pull request, check the exact title and body with `tools/leak_gate.py text` (see [Leak Gate](#leak-gate)).
- Every issue belongs on the organization's [Roadmap project](https://github.com/orgs/human-in-command/projects/1). Issues opened from the web forms are added automatically; from the CLI, pass the project explicitly: `gh issue create --project Roadmap …`. Closing an issue moves it to *Done* on its own.

## Agentic Workflow: One Batch, One Worktree

- Create a dedicated local branch and worktree from up-to-date local `main` for each batch of work, so parallel sessions never share a working tree:

  ```bash
  git worktree add .worktrees/<topic> -b <topic> main
  ```

  `.worktrees/` is gitignored. Never switch the branch of the main checkout from a task session.
- Parallel batches must touch disjoint files; never run two sessions editing the same file.
- Branch names are short, English, kebab-case, and describe the topic (for example `agent-guides`, `fix-mail-cursor`).
- Stage files explicitly by path (avoid blind `git add -A` so untracked scratch files cannot slip in).
- **Commit messages**: English, concise, explain *why*, and prefix with the GitHub issue number:

  ```text
  #13: turn AGENTS.md into a summary routing to topic guides
  ```

  Never include private tracker IDs, internal hostnames, or personal data in commit messages.
- Before handing over a branch, run the isolated unit test suite ([engineering](engineering.md#pure-unit-testing)) and `python3 tools/leak_gate.py check --range main..HEAD`.

## Merging and Publication

- **Internal work and agent batches (no PR)**: a task session commits on its worktree branch and does **not** merge or push unless explicitly instructed. It reports the branch, commit SHA, and verification results. The maintainer reviews and fast-forward merges locally into `main`:

  ```bash
  git switch main
  git merge --ff-only <topic>
  git worktree remove .worktrees/<topic>
  git branch -d <topic>
  ```

  (Rebase `<topic>` onto `main` first if `main` moved.)
- **Batched evening push**: local commits and local merges into `main` happen freely; push to `origin/main` in a batch (typically in the evening, or according to any publication window set in `AGENT.local.md`).
- **External contributors**: open a pull request from a fork referencing `Closes #N`; it is reviewed and merged on GitHub.
- Never force-push `main`. Never push on behalf of a human without explicit approval.

## Leak Gate

Anything leaving the machine — a push, commit, issue, comment, pull request, or release — is public and may be indexed permanently.

Install the `pre-push` hook once per clone:

```bash
python3 tools/leak_gate.py install-hook
```

What `tools/leak_gate.py` checks (findings print only `path:line [category]` or `line N [category]`, never the matched value):

1. **Generic rules (always on, including CI)**: forbidden files (`*.db`, `*.sqlite*`, `*.ini`, `*.env`, `.env*`, `app.env`, `*.pem`, `*.key`, `token*.json`, `*.migre`, `*.lock`, `*.log`, `*.jsonl`, `AGENT.local.md`, `CLAUDE.local.md`, `.mcp.json`), binaries outside `docs/assets/` and `site/`, assets over 1 MiB, text metadata inside PNG/JPEG/WebP images, private keys, tokens, bearer secrets, LAN IPs, GUIDs, and numbered discussion thread references.
2. **Machine identity (local)**: current username, home directory, and hostname (read at run time, never stored).
3. **Local Visum database blacklist (local, read-only, in memory)**: if a local database exists, checks against stored people, email addresses and non-generic domains, channel titles, connector IDs, routing hostnames, and project keys.
4. **Owner terms (local, unversioned)**: optional regexes in `~/.config/assistant/leak-gate.txt` (`label<TAB>regex[<TAB>files]`).

Required checks:

```bash
# Check commits on your branch before handing over
python3 tools/leak_gate.py check --range main..HEAD

# Check the entire tracked repository (CI runs `check --ci`)
python3 tools/leak_gate.py check

# Mandatory before posting or editing any public GitHub issue or pull request
python3 tools/leak_gate.py text < draft-issue.md
```

Fix real findings at the source. Only add a reviewed false positive to `tools/leak-gate-allow.txt` (`glob<TAB>exact text`) with a clear reason.
