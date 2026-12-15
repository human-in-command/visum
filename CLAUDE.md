# CLAUDE.md — Pointer for Claude Code

`AGENTS.md` at the repository root is the single entry point for every AI
agent working in this repository, Claude Code included. Read it first and
follow it; this file adds no rule of its own.

- Local machine rules, when present, live in `AGENT.local.md` at the root of
  the main checkout (gitignored) and complement `AGENTS.md` without weakening
  it. Template: [docs/agents/AGENT.local.example.md](docs/agents/AGENT.local.example.md).
- Claude-specific local settings, when present, live in `CLAUDE.local.md`
  (gitignored).

Keep it this way: any rule change belongs in `AGENTS.md` (or the guides it
references under `docs/agents/`), never duplicated here.
