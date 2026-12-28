# Command Contract: i18n, Error Codes, and the JSON Envelope

Rules for the public surface of commands: English-only names and keys, localized user messages, the error-code catalogue, and the `--json` output contract. Related: [architecture](architecture.md) for where logic goes, [database](database.md) for migrations, [testing](testing.md) for how tests enforce these rules.

## English-Only Public Surface

CLI commands, options, `--json` keys, enum values, error codes, commit messages, and root/English docs are English. No French command or option names remain on the CLI. Before `1.0` there were no compatibility aliases ([ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md)); from `1.0`, a rename or removal on this surface is a breaking change for a new major version.

## User-Facing i18n

Localized messages live in `locales/en.json` and `locales/fr.json`, always with the same keys (a test checks it). Do not hardcode French strings in code, CLI `--help`, or English docs, except deliberate French lexical fixtures or patterns.

## Error Codes (`locales/errors.json`)

Every emitted `error.code` must be declared in `locales/errors.json` (family, exit code, message, fix). A new code is added to `locales/errors.json` only; then regenerate the public reference, [docs/reference/ERRORS.md](../docs/reference/ERRORS.md), with `go run ./tools/errors_doc` (it keeps the hand-written introduction and rewrites the tables), and commit both in the same change. A test fails when the page differs.

Never rename a published `error.code`.

## Closure Reasons Are Stable Codes

When code closes a message (`message_status` by `code`), its reason is a stable English code with the id that justifies it (`burst_of_send #ID`, `covered_by_reply #ID`), built and parsed by a pure helper in `internal/core/`, never translated free text, so it can be queried. Never rename a published reason code. Word lists a rule depends on (such as holding phrases) live in the locales, one list per language, and every language is checked.

## French Documentation

Translated user docs live under `docs/fr/`. `README.md` and `docs/fr/README.fr.md` must keep the same section outline.

## Adding a Command: One Descriptor Entry

`cmd/visum/command_catalog.go` holds one `commandDescriptor` per command leaf. A new command is **one entry** there plus its handler; never edit a command map, a verb list or an MCP list by hand.

- `path`: the public words (`proposal decide`).
- `verb`: a `func() verbDecl` beside the handler, with the internal name, options, positionals and the handler run over an open database. A leaf that reads its own command line gives `run`, `name` and `args` instead.
- `effect`: the strongest thing the leaf can do (`effectRead`, `effectLocal`, `effectExternal`, `effectGovernance`).
- `mcp`: leave it out: every leaf is a tool of `visum mcp --all-tools`, named after its path, and a server whose calls need a client key shows it only when the role of that key allows its `class` (`listedAsTool`, the one place of those rules). `mcpShort` also puts it in the default list, kept short: a decision, pinned by its names in a test. `mcpNever` keeps out a leaf that cannot be a tool; a positional shown as `{a,b}` gives `property`, its MCP name.
- `reach`: set only when every read of the leaf is cut to a client key's reach and every write stays inside it (deny by default).
- `class`: what a client key needs to call the leaf (`core.CommandClass`: read, draft, send, governance, key administration, console), the worst of what its options can do. A leaf without one fails the tests and is refused to every key.
- `forms`: the sub-commands and options that need a higher class than the leaf; the handler checks each with `requireFormRole` before acting.

`cmd/visum/help_texts.json` is generated: never edit it by hand. Regenerate it with `VISUM_UPDATE_HELP=1 go test ./cmd/visum -run HelpTextsAreTheRender`; a test fails when the committed file differs from the render. The golden files of `cmd/visum/testdata/` pin every help page (`VISUM_UPDATE_GOLDEN=1 go test ./cmd/visum -run Golden` records an intended change).

What the help of a leaf needs, the texts going in `locales/en.json` and `locales/fr.json`:

- its description, under the key `cmd.<internal name>`;
- on every option and positional, `help`: the locale key of its text;
- `metavar` only when the default is wrong (the choices, else the flag name in capitals), `optionalValue` when the value may be left out, `public` when a positional is shown under another name than the internal one;
- on a shared option list, `withHelp` for the options a command words its own way;
- for a new group, one entry in `commandGroups` (`cmd/visum/help_generate.go`).

## Command Catalog in the Reference Pages

`docs/reference/REFERENCE.md` and `docs/fr/REFERENCE.fr.md` list every command between `<!-- BEGIN GENERATED: command-catalog -->` and `<!-- END GENERATED: command-catalog -->`. That part is the render of `commandTable()`, its groups (`commandGroups()`), the usage groups of `objectOverview` in `cmd/visum/help_objects.go`, and the locale texts, by `renderCatalogBlock` in `cmd/visum/command_catalog_doc.go`. Never edit the text between the markers: regenerate it.

- Regenerate both pages: `VISUM_UPDATE_REFERENCE=1 go test ./cmd/visum -run CommandCatalog`. It rewrites only the text between the markers.
- `TestCommandCatalogPagesAreTheRender` fails when a page differs from its render; `TestCommandCatalogRendersEveryCommand` and `TestCommandCatalogFailsOnAnObjectInNoUsage` fail when a command of the table is missing from the render, or when its object belongs to no usage of `objectOverview`.
- The table below the markers is written by hand: what the list does not say (defaults, aliases, read-only promises, pointers). The English and the French tables describe the same areas; change both.
