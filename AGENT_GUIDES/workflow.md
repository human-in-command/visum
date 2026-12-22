# Development Workflow: Issues, Worktrees, Merging, and Leak Gate

How a change moves from an issue to `main` and then to GitHub. External contributors follow the fork-and-PR checklist in [.github/CONTRIBUTING.md](../.github/CONTRIBUTING.md#pull-request-checklist); this guide covers tracking, the agentic worktree flow, the branch, pull request, and CI flow, the protection of `main`, and the leak gate. Change discipline (one concern per commit, docs moving with behavior) comes from [architecture](architecture.md).

## Source of Truth and Issue Tracking

- GitHub (`human-in-command/visum`) is the single source of truth. Local `main` tracks `origin/main`; it is never committed to directly.
- Bugs, features, and tasks are tracked in [GitHub Issues](https://github.com/human-in-command/visum/issues), following the [Human in Command contribution guide](https://github.com/human-in-command/.github/blob/main/CONTRIBUTING.md) and [AI contribution policy](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md).
- Before starting work, sync local `main` and check recent history so work is not duplicated:

  ```bash
  git fetch origin && git switch main && git merge --ff-only origin/main
  git log --oneline -20
  ```

- Before creating or editing any public GitHub issue or pull request, check the exact title and body with `tools/leak_gate.py text` (see [Leak Gate](#leak-gate)).
- Issues hold confirmed bugs and the topics the owner has accepted, nothing else. Ideas from the community go to [Discussions → Ideas](https://github.com/human-in-command/visum/discussions/categories/ideas); ideas from maintainers and agents are put to the owner first, outside GitHub, and only an accepted one becomes an issue.
- A new issue reproduces the `###` headings of one of the organization's forms (`human-in-command/.github`: Bug report, Feature or task, Epic), including from the CLI. The `issue-template` workflow checks opened and edited issues: one that does not conform gets the `needs-template` label and a comment listing the missing sections. Bots and epics are exempt; tasks and studies follow the Feature form.
- Every issue belongs on the [Visum project](https://github.com/orgs/human-in-command/projects/3). Nothing is added to it automatically: from the CLI, pass the project explicitly (`gh issue create --project Visum …`). Closing an issue moves it to *Done* on its own.
- A study carries the `study` label: it measures and reports, and opens no branch and no pull request until the owner decides.
- **Contributor labels (`good first issue` / `help wanted`)**: do not manufacture artificial starter tasks, and fix right away what maintainers can handle immediately. When a simple issue is deferred to the backlog, offer it to contributors at creation time:
  - `good first issue`: bounded to one clear spot, little context needed.
  - `help wanted`: doable from the outside with moderate context.
  - No contributor label: complex or architectural work, urgent items, or anything touching security, access control, outbound guardrails, or sensitive data (kept by maintainers).
  - Every labeled issue must be self-contained: state the problem, the exact files to look at, the expected result, and how to verify it.
  - Before taking back a labeled issue internally, verify that no external contributor has opened a pull request or volunteered to work on it, then remove the label. If someone is working on it, leave it to them.
- **Issue assignment**:
  - Before starting work on an issue, verify that nobody is assigned to it and no open pull request addresses it, then assign it to the repository maintainer account (`gh issue edit <n> --add-assignee @me`).
  - Unassign it if work stops. When multiple internal agent sessions share the maintainer account, the project owner tracks which session owns each assigned issue.
  - Never work on an issue assigned to an external contributor.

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
- Before opening the pull request, run only the fast checks you need (for example `python3 tools/leak_gate.py check --range main..HEAD`). The full unit suite runs in CI; the local full run is optional and not required for agent batches.

## Branch, Pull Request, and CI (Trunk-Based)

`main` is the trunk and only moves through a pull request. This replaces the former "local merge, evening push" routine for agent batches.

1. **Branch**: one issue, one branch, one worktree (see above).
2. **Commit and push**: commit on the branch with the `#N:` prefix, then `git push -u origin <topic>`. The `pre-push` leak gate runs on every push.
3. **Open the pull request** against `main` with `Closes #N` and a **normalized title** (checked by CI via `tools/release_notes.py`; with squash merge, the title becomes the commit on `main` and feeds GitHub Release notes):
   - `feat: <summary> (#N)` -> label `feature`
   - `fix: <summary> (#N)` -> label `fix`
   - `perf: <summary> (#N)` -> label `perf`
   - `feat!: <summary> (#N)` / `fix!: <summary> (#N)` / `perf!: <summary> (#N)` -> label `breaking` (must include a non-empty `## Breaking` section in the pull request description stating what callers must do)
   - `refactor:`, `docs:`, `ci:`, `chore:`, `test:` -> label `docs` or `internal` (issue number `(#N)` is optional; `!` is also supported and requires `## Breaking`)

   The repository template (`.github/pull_request_template.md`) asks for the summary, issue link, CI result, and leak gate result. Run `python3 tools/leak_gate.py text` on the title and body first, and state any deviation from the issue.

   ```bash
   gh pr create --base main --title "feat: <summary> (#N)" --body-file <body.md>
   ```

4. **Follow CI**: `gh pr checks <n> --watch`. CI checks the title and `## Breaking` section, sets the matching type label (`feature`, `fix`, `perf`, `breaking`, `docs`, `internal`), and runs the checks. Editing the PR title or body re-triggers CI automatically. If it is red, read `gh run view --log-failed`, fix on the branch, and push again.
5. **Review and merge**: the maintainer (project owner role) reviews the diff and CI result, requests changes on the pull request, and merges on GitHub. **An agent never merges its own pull request.** Release history is generated from merged pull requests on GitHub Releases rather than edited by hand.
6. **Clean up** after the merge: `git worktree remove .worktrees/<topic>` and `git branch -d <topic>` (use `-D` after a squash merge).

### Protection of `main`

The `protect-main` ruleset enforces this on GitHub:

- A pull request is required; direct pushes to `main` are refused.
- The required status checks are those the ruleset lists, and the branch must be up to date with `main`. All verification lives in `.github/workflows/go.yml`, job `Go CI (ubuntu-latest)` (PR title and `## Breaking` check, type labeling, the leak gate, tools unit tests, formatting, `go vet`, `golangci-lint`, unit tests, and a build).
- Only squash or rebase merges are allowed.
- No force-push, no deletion of `main`, and no bypass.

A job name is a contract: renaming it breaks a required check, so change the ruleset in the same step. Keep CI fast (no network in tests, no database server) so it can stay required on every pull request.

## Merging and Publication

- **Agent batches and internal work**: always the branch, pull request, and CI flow above. A task session reports the pull request number and the CI state, and does not merge.
- **External contributors**: open a pull request from a fork referencing `Closes #N`; it follows the same checks and is merged on GitHub.
- Never force-push `main`. Never push on behalf of a human without explicit approval. Publication windows set in `AGENT.local.md` still apply to what is pushed.

## Leak Gate

Anything leaving the machine — a push, commit, issue, comment, pull request, or release — is public and may be indexed permanently.

Install the `pre-push` hook once per clone:

```bash
python3 tools/leak_gate.py install-hook
```

Once the leak gate lets a push through, the same hook runs `tools/form_check.py`, which refuses what CI would refuse on the form of the code, in what the branch changes since `origin/main`: the function limits of `.github/golangci-limits.yml`, the file length ceiling, and `os` imported by `internal/core`. Each finding names the file, the rule and what to do. It builds no more than the changed packages and runs no test. Without `golangci-lint` installed, it says so and lets the push go: CI stays the reference. It reads the work tree, so it skips a push that does not include the checked-out commit. A clone that installed the hook earlier runs `install-hook` again.

What `tools/leak_gate.py` checks (findings print only `path:line [category]` or `line N [category]`, never the matched value):

1. **Generic rules (always on, including CI)**: forbidden files (`*.db`, `*.sqlite*`, `*.ini`, `*.env`, `.env*`, `app.env`, `*.pem`, `*.key`, `token*.json`, `*.migre`, `*.lock`, `*.log`, `*.jsonl`, `AGENT.local.md`, `CLAUDE.local.md`, `.mcp.json`), binaries outside `docs/assets/` and `site/`, assets over 1 MiB, text metadata inside PNG/JPEG/WebP images, private keys, tokens, bearer secrets, private network IPs, GUIDs, and numbered discussion thread references.
2. **Machine identity (local)**: current username, home directory, and hostname (read at run time, never stored).
3. **Local Visum database blacklist (local, read-only, in memory)**: if a local database exists, checks against phone numbers, email addresses (including channel members') and non-generic domains, channel titles, connector IDs, routing addresses, and project keys. Names are not checked: a reviewer rereads the text.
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

## Change Discipline

- **Read before editing**: inspect the relevant pure package under `internal/core/`, its command handler in `cmd/visum/`, and nearby tests first.
- **One concern per commit**: avoid unrelated refactors or formatting churn in the same diff.
- **Docs move with behavior**: update `README.md`, `docs/`, and affected guides in the same change as any CLI, config, or behavior change.
- **Comments explain why**, not what the code already says.
