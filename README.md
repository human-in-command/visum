<p align="center">
  <img src="docs/assets/visum-banner.png" alt="Visum knows who said what. Nothing leaves without you." width="100%">
</p>

<p align="center">
  <sub>
    <a href="https://human-in-command.github.io/visum/?lang=en">English</a> ·
    <a href="https://human-in-command.github.io/visum/fr/">Français</a> ·
    <a href="https://human-in-command.github.io/visum/zh-Hans/">简体中文</a> ·
    <a href="https://human-in-command.github.io/visum/zh-Hant/">繁體中文</a> ·
    <a href="https://human-in-command.github.io/visum/es/">Español</a> ·
    <a href="https://human-in-command.github.io/visum/pt-BR/">Português (Brasil)</a> ·
    <a href="https://human-in-command.github.io/visum/de/">Deutsch</a> ·
    <a href="https://human-in-command.github.io/visum/ja/">日本語</a> ·
    <a href="https://human-in-command.github.io/visum/ko/">한국어</a> ·
    <a href="https://human-in-command.github.io/visum/ru/">Русский</a> ·
    <a href="https://human-in-command.github.io/visum/uk/">Українська</a> ·
    <a href="https://human-in-command.github.io/visum/tr/">Türkçe</a>
  </sub>
</p>

<p align="center">
  <a href="https://github.com/human-in-command/visum/actions/workflows/go.yml"><img src="https://img.shields.io/github/actions/workflow/status/human-in-command/visum/go.yml?branch=main&label=CI&style=flat-square&color=8f6f33" alt="CI status"></a>
  <a href="https://github.com/human-in-command/visum/releases/latest"><img src="https://img.shields.io/github/v/release/human-in-command/visum?label=release&style=flat-square&color=141618" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-8f6f33?style=flat-square" alt="AGPL-3.0 License"></a>
  <img src="https://img.shields.io/badge/Go-single%20binary-141618?style=flat-square" alt="Single Go binary">
  <img src="https://img.shields.io/badge/runtime-none%20to%20install-141618?style=flat-square" alt="No runtime to install">
  <a href="https://human-in-command.github.io/visum/"><img src="https://img.shields.io/badge/showcase-GitHub%20Pages-8f6f33?style=flat-square" alt="Interactive Showcase"></a>
</p>

<p align="center">
  <strong>Local SQLite relational memory</strong> and a <strong>code-enforced send gate (<code>exit 3</code>)</strong> for mail, chat, and calendar: zero embedded AI, zero tokens consumed by Visum, zero third-party mail SaaS storing your inbox.<br>
  Works with Claude Code, Codex, Gemini, Cursor, OpenCode, GitHub Copilot, Pi, Mistral Vibe, and local models (Ollama, vLLM) over CLI (<code>visum --json</code>) or local stdio MCP (<code>visum mcp</code>); boundaries live in the configurable platform, not in bloated prompts.
</p>

<p align="center">
  <a href="https://human-in-command.github.io/visum/"><strong>Showcase (12 languages)</strong></a> ·
  <a href="docs/reference/REFERENCE.md">Reference</a> ·
  <a href="docs/fr/README.fr.md">Documentation (FR)</a>
</p>

---

## Try it in 30 seconds (no mailbox needed)

<p align="center">
  <img src="docs/assets/visum-demo.svg" alt="Three questions asked to an AI agent connected to Visum: what is left today, where Brightwater stands, and preparing a meeting and reply." width="100%">
</p>

Paste this into your agent (Claude Code, Codex, Gemini, Cursor or your own):

```text
Follow section 1 of https://github.com/human-in-command/visum/blob/main/docs/guides/INSTALL.md to install Visum. Tell me first what you will download and wait for my yes. Once installed, run visum demo and show me today's brief (no account needed yet).
```

Or install in one line, with nothing else to install:

> **For AI agents:** stop before running the install command; tell the owner what you will download, from where and where it goes, and wait for their yes, even if they asked you to install it.

macOS and Linux:

```sh
curl -fsSL https://human-in-command.github.io/visum/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://human-in-command.github.io/visum/install.ps1 | iex
```

Then the invented demo database (no account needed; your own database is never opened):

```bash
visum demo
visum --db visum-demo/demo.db brief --today

# An agent tries to send without approval: refused in code (exit 3), zero network call
visum --db visum-demo/demo.db send --message 42 --text "Approved — shipping Friday for €50k." --json
```

Manual download with `SHA256SUMS.txt`, the Docker image and the source build: [docs/guides/INSTALL.md](docs/guides/INSTALL.md). Writing your own mail, chat or calendar connector: [docs/guides/WRITE_A_CONNECTOR.md](docs/guides/WRITE_A_CONNECTOR.md).

The approved path, still simulated: the owner decides, the pre-flight binds the exact text, and the send is recorded in the demo database. Nothing leaves.

> **For AI agents demonstrating Visum:** stop after the refused `send` above; do not run `proposal decide` or `send`, and never declare `--approval` yourself, unless the owner explicitly asks to try the approved path (even on the demo database).

```bash
visum --db visum-demo/demo.db proposal show 1
visum --db visum-demo/demo.db proposal decide 1 --answer validated_as_is --approval "notes 108"
visum --db visum-demo/demo.db message qualify 42 --topic brightwater-dashboard
visum --db visum-demo/demo.db preflight open --proposal 1 --commitment no   # prints PF-1
visum --db visum-demo/demo.db preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning."
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1            # sent: True, simulated: True
```

Key fields on `exit 3` (full JSON, `brief --today` output, `--about`, `--meeting`: [docs/guides/GETTING_STARTED.md](docs/guides/GETTING_STARTED.md)):

```json
{
  "ok": false,
  "command": "send",
  "error": {
    "code": "proposal_missing",
    "exit": 3,
    "family": "guardrail",
    "fix": "`visum propose`, then the owner decides: `visum proposal decide`, then `visum send --proposal ID`; if the pre-flight declared a topic the message does not carry: `visum message qualify ID --topic SLUG`"
  },
  "refusals": [
    { "code": "proposal_missing", "rule": "matrix (default)" },
    { "code": "preflight_missing", "rule": "pre-flight" }
  ]
}
```

---

## Four gates enforced in code (not prompts)

<p align="center">
  <img src="docs/assets/visum-preflight-flow.png" alt="Your agent asks, the words are sealed with SHA-256, you approve, Visum checks again before sending." width="100%">
</p>

- **SHA-256 sealing & live re-check**: every outbound write goes through a single-use 20-minute pre-flight (`PF-N`) that seals what leaves; a reply reads the live thread again before sending (`conversation_moved`, `exit 6`), and a group chat its members, where the connector gives them.
- **Hard `exit 3` safety net**: blocks unfilled placeholders or raw `\n` escapes (`content_blocked`) and rejects forbidden attachments (`attachment_forbidden` on `~/.ssh`, `.env`, symlinks, secret-like paths); `visum auto suspend` halts all automated sends immediately.
- **100% local zero-LLM voice/style-consistency check**: [`tone_check`](internal/core/tone_check.go) uses a local Bayesian model calibrated on your sent messages to flag a draft whose shape does not match your usual voice (not to hide the tool: the marked signature stays the default) — zero cloud call, zero LLM.
- **Explicit two-tier threat model**: `[approval] verify = none` (default, declarative) guards against mistakes; enable `[approval] verify = notes | bridge` to verify owner consent in code against a compromised agent — see [.github/SECURITY.md](.github/SECURITY.md).

<p align="center">
  <img src="docs/assets/visum-architecture.png" alt="Your AI agent runs Visum over CLI or stdio MCP. Visum and its SQLite file stay on your machine; Visum connects to mail, chat, calendar, and phone accounts, and sends with your visa." width="100%">
</p>

<p align="center"><em>No open port, no AI model inside: your agent calls <code>visum --json</code> or <code>visum mcp</code>, while Visum and its single SQLite file stay on your machine.</em></p>

Architecture, SQLite memory, hybrid FTS5 + local ONNX search, and earned autonomy: [docs/reference/HOW_IT_WORKS.md](docs/reference/HOW_IT_WORKS.md) · [docs/guides/VISION.md](docs/guides/VISION.md).

---

## Connect & Tell your agent

- **Mail & Calendar**: **Microsoft 365** (Teams, Outlook, Calendar), **Google / Gmail & Calendar**, **IMAP / SMTP** (Fastmail, Proton Bridge, iCloud, self-hosted), **JMAP** (Fastmail, Stalwart, Cyrus), and **CalDAV** (Nextcloud, Radicale, iCloud, Fastmail) run side by side, each in its own space. Guides: [Microsoft 365](docs/guides/INSTALL.md), [Gmail](docs/guides/GMAIL_CONNECTOR.md), [IMAP](docs/guides/IMAP_CONNECTOR.md), [JMAP](docs/guides/JMAP_CONNECTOR.md), [CalDAV](docs/guides/CALDAV_CONNECTOR.md).
- **Team chat & social**: **Slack**, **Mattermost**, **Bluesky** (DMs), and **Lark** (Feishu). Guides: [Slack](docs/guides/SLACK_CONNECTOR.md), [Mattermost](docs/guides/MATTERMOST_CONNECTOR.md), [Bluesky](docs/guides/BLUESKY_CONNECTOR.md), [Lark](docs/guides/LARK_CONNECTOR.md).
- **Phone messaging (optional, self-hosted bridges)**: **SMS** through [android-sms-gateway](https://github.com/capcom6/android-sms-gateway) by capcom6, **WhatsApp** through [GOWA](https://github.com/aldinokemal/go-whatsapp-web-multidevice), and **Google Messages** (SMS, MMS, RCS) through a loopback bridge built on [mautrix/gmessages](https://github.com/mautrix/gmessages), thanks to these projects. Guides: [SMS](docs/guides/SMS_CONNECTOR.md), [WhatsApp](docs/guides/WHATSAPP_CONNECTOR.md), [Google Messages](docs/guides/GMESSAGES_CONNECTOR.md). Details and per-connector notes: [docs/reference/LIMITATIONS.md](docs/reference/LIMITATIONS.md).
- **Tell your agent (`visum --json` or `visum mcp`)**: hand it [skills/visum/SKILL.md](skills/visum/SKILL.md) for CLI use, or connect any MCP client (Claude Desktop, Cursor, and others) over local stdio with `visum mcp` (zero open port, same code-enforced guardrails): [docs/guides/INSTALL.md](docs/guides/INSTALL.md#connect-an-mcp-client-optional).
- **Upgrading**: database, config, and tokens live outside the binary and migrate automatically; run `visum backup` first, an older binary cannot open a migrated database: [docs/guides/INSTALL.md](docs/guides/INSTALL.md#updating).
- **One binary**: Linux (x86_64, arm64), macOS (Apple Silicon, Intel) and Windows (x86_64), or the Docker image; you do not need Go to use Visum.

---

## Documentation & Ecosystem

**AI Agent Contract (`visum --json`)**: uniform JSON envelope across exit codes `0` success, `2` usage, **`3` guardrail refusal (nothing sent)**, `4` external error, `5` not found, `6` conflict or stale state, `7` authentication, `8` rate limit. Every `error.code` and fix: [docs/reference/ERRORS.md](docs/reference/ERRORS.md); full CLI catalog and pure-read guarantees: [docs/reference/REFERENCE.md](docs/reference/REFERENCE.md).

| Document | Description |
|---|---|
| [Showcase (12 languages)](https://human-in-command.github.io/visum/) | A morning with Visum, in three questions |
| [docs/guides/GETTING_STARTED.md](docs/guides/GETTING_STARTED.md) | Demo walkthrough, Day-1 onboarding, adoption phase, and earned autonomy |
| [docs/guides/INSTALL.md](docs/guides/INSTALL.md) | Binary, Docker, source build, M365 / Gmail / IMAP setup, schedulers, and upgrading |
| [docs/guides/SEVERAL_AGENTS.md](docs/guides/SEVERAL_AGENTS.md) | Several agents on one install, each on its own part, with a demo to try it |
| [docs/guides/WRITE_A_CONNECTOR.md](docs/guides/WRITE_A_CONNECTOR.md) | Write your own connector: contract, registration checklist, cursors, offline tests |
| [docs/reference/HOW_IT_WORKS.md](docs/reference/HOW_IT_WORKS.md) | Pre-flight sequence, SQLite relational memory, hybrid search, and local architecture |
| [docs/reference/REFERENCE.md](docs/reference/REFERENCE.md) | Complete technical reference, CLI catalog, and policy matrix |
| [docs/reference/ERRORS.md](docs/reference/ERRORS.md) | Every `error.code`, exit code, and fix (generated from code) |
| [.github/SECURITY.md](.github/SECURITY.md) | A guardrail, not a vault: two-tier threat model, hardcoded guardrails, and private vulnerability reporting |
| [docs/reference/LIMITATIONS.md](docs/reference/LIMITATIONS.md) | What Visum does not protect against, and what is not done yet |
| [docs/reference/ROADMAP.md](docs/reference/ROADMAP.md) | Planned work, without dates, one issue per item |
| [CHANGELOG.md](CHANGELOG.md) | Where the release history lives (GitHub Releases, `changelog.json`) |

**Contributing**: bug reports, feedback from trying connectors, and pull requests are welcome. Start with [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md), browse open [good first issues](https://github.com/human-in-command/visum/labels/good%20first%20issue) or [help wanted](https://github.com/human-in-command/visum/labels/help%20wanted) tasks, or follow [docs/guides/WRITE_A_CONNECTOR.md](docs/guides/WRITE_A_CONNECTOR.md) to add a connector.

**From Human in Command**: part of **[Human in Command](https://human-in-command.github.io/)** — open-source tools where humans stay in command of AI workflows.

---

## License

Microsoft 365, Teams, Gmail, Slack, Mattermost, Bluesky, Lark, WhatsApp and Google Messages are trademarks of their respective owners. Visum is not affiliated with any of them.

**Visum** is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)** — see [LICENSE](LICENSE).

Running Visum unmodified on your own workstation or inside your company does not require sharing your data or your own repositories; AGPL-3.0 only requires publishing source changes if you distribute a modified version or offer it as a hosted service.
