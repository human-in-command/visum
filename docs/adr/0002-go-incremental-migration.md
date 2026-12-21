# ADR 0002: Incremental migration from Python to Go

Status: accepted — **Completed**

## Completion

The migration is finished: all 168 of 168 commands run natively in Go, the Python runtime is removed (#490), and Visum 1.0 ships as a single static binary (`CGO_ENABLED=0`) for Linux (x86_64, arm64), macOS (Apple Silicon, Intel) and Windows (x86_64), plus a container image. The sections below record the decision and the plan as they were written during the migration.

## Context

Visum is a Python 3.12+ CLI built on the standard library and SQLite, and packaged with PyInstaller for Linux, macOS and Windows. The move to Go is decided: a typed and compiled code base lets the compiler check the domain contracts and the ports a guardrail depends on, and a static binary removes the packaging layer. This record settles how the move happens.

What makes it delicate is not the language. It is what is already in use: every command, one live database, and a public contract (command names, the JSON envelope, exit codes, the configuration file, the SQLite schema) that owners and agents rely on every day. Scripts act on `error.code`, never on the wording of a reason, and a release is installed on machines that work. A rewrite delivered in one piece could not be compared with the real behavior before its end, and would freeze the product until then.

## Decision

**Move incrementally, on `main`, command family by command family (Strangler Fig).** No long-lived branch. Every step merges behind the same launcher and the same contract, so an owner who installs a release gets a working tool at every point. A family is ported only once the previous one runs natively in production.

**Four layers, one direction of dependency.** The Go module is cut by what a layer is allowed to touch:

| Layer | Holds | May depend on |
|---|---|---|
| `internal/core/` | The pure core: domain rules, guardrails, decisions, tokenizer, pooling, install planning. No I/O, no network, no SQL, no clock. | The standard library only |
| `internal/store/` | SQLite: the connection, the transactions, the numbered and immutable migrations | The core |
| `internal/connectors/` | The adapters of the external systems (Microsoft 365, Gmail, IMAP, the demo) | The core, `net/http` |
| `internal/onnx/` | Optional local ONNX Runtime inference adapter (`purego` dynamic loading of `libonnxruntime`) and installer | The core, `net/http`, `github.com/ebitengine/purego` |
| `cmd/visum/` | The entry point: argv, the JSON envelope, the exit codes, the hand-over to Python | The others |

Go forbids importing a package stored in an internal directory from outside its module, so no other repository can depend on the layers. The core imports none of the other three: it reaches the outside only through the ports it declares (`SecretStore`, `WriteAuthorization`, `ConnectorRead`, `ConnectorWrite`), which the store and the connectors implement. A guardrail is decided in the core and enforced at the port. An adapter executes; it never decides, and no rule lives in a prompt.

**The contract stays as it is.** The migration changes the implementation, never what a caller sees.

- Names are not renamed: commands, options, JSON keys, error codes, configuration keys. There is no alias between the two implementations either: [ADR 0001](0001-pre-1-0-no-compat-aliases.md) applies to each of them.
- The JSON envelope and the exit codes follow the same rules in both languages, a failure included (`ok` false, an `error` object with `code`, `exit`, `family`, `message`, `reason` and `fix`). A script acts on `error.code`.
- The configuration file, `assistant.ini`, is read as it is: same keys, same dynamic sections for the spaces and the accounts, same `ASSISTANT_CONF` variable, same overlay of the settings stored in the database.
- The SQLite schema is the one the Python migrations built, and it moves only by a new numbered, immutable migration. Both implementations open the owner's database during the migration. The driver is the pure-Go `modernc.org/sqlite`, so the binary stays static (`CGO_ENABLED=0`) and no C toolchain is needed on any of the three systems.
- The network and the clock come from the standard library only: `net/http`, with the certificate store of the operating system and its proxy variables, and `time/tzdata`, which embeds the timezone database so a system that has none renders local times like the others.

**A catalogue shared by the two implementations has one source.** The public catalogues, the error catalogue first, are declarative files at the root of the module: the Go code embeds them with the standard `embed` package, the Python code reads them as data. A published code, message or fix is written once, so it cannot differ between the two languages.

**The standard library first.** This first step has no dependency. A third-party one is an exception: it is accepted only when nothing else will do, with a license compatible with the project's, and it is recorded in `NOTICE`.

**Native Go ONNX semantic search with `CGO_ENABLED=0` (#486).** Optional local semantic search (`visum search`, `search index`, `search state`, `search install`) runs natively in Go with zero Python runtime or virtualenv dependency:

- **Dynamic loading via `purego` (`CGO_ENABLED=0` preserved).** Rather than linking ONNX Runtime through CGO or shipping a second companion binary, `internal/onnx/` dynamically loads the official Microsoft `libonnxruntime` shared library (`.so`, `.dylib`, `.dll`, MIT license) at runtime through `github.com/ebitengine/purego` (Apache-2.0, zero transitive dependencies, AGPL-3.0-or-later compatible). The `visum` binary therefore keeps `CGO_ENABLED=0` across Linux, macOS, and Windows: no C compiler or platform headers are needed in developer toolchains, Go CI, release workflows, or container builds.
- **Rejected alternatives.** Direct CGO bindings were rejected because they break `CGO_ENABLED=0` static cross-compilation and require per-OS C toolchains and ONNX Runtime headers on every CI and release runner. A separate Go companion binary over the JSONL protocol (`internal/store/search_worker.go`) was unnecessary because `purego` invokes the ABI-frozen `OrtApi` v1 table (`slots 0..101`) directly from `visum` while keeping the JSONL worker client available as an injectable `core.Embedder`.
- **Pure-Go tokenization and pooling.** `internal/core/` implements the HuggingFace `tokenizer.json` pipeline (SentencePiece `Unigram` with `PrecompiledCharsMap` double-array trie normalization and `WordPiece`), model task prefixes (`query: ` / `passage: ` for `multilingual-e5-small`), masked mean pooling, and L2 normalization to 384-dim unit `float32` vectors using only the Go standard library.
- **Resource bounds and graceful degradation.** Inference runs strictly on demand inside the ephemeral CLI process with bounded CPU threads (`intra_op_num_threads`, `inter_op_num_threads = 1`, `OMP_NUM_THREADS`), Unix scheduling priority lowering (`nice -n 15` via `setpriority`), zero background daemon, and zero open port. When the runtime library or model files are not installed (or the index is empty), `visum search` degrades cleanly to FTS5 lexical search.
- **On-demand verified install.** `visum search install` downloads the pinned ONNX Runtime archive and quantized ONNX model + `tokenizer.json` into the user's local data directory, verifying every file against pinned SHA-256 checksums before use.

**The license does not change.** The repository stays under `AGPL-3.0-or-later`, as `pyproject.toml` declares it and `LICENSE` and `NOTICE` carry it. The Go code is part of the same project under the same license.

**Two CI workflows.** The Python workflow keeps its required check. The Go workflow runs beside it (formatting, `go vet`, the unit tests under the race detector, a build of the binary) and becomes a required check when the launcher switches. The leak gate reads the file the Go tooling keeps its hashes in (go.sum) under its generic rules: the module path and the version of a line are checked like any text, the hash at its end is not read, since it is derived public data that random characters would sooner or later make look like a secret.

### Roadmap

Six epics, #294 to #299. Each one merges on `main` with both workflows green.

| Epic | Delivers | Ends when |
|---|---|---|
| 0 — #294 | This record, the module skeleton, the Go workflow, the go.sum support of the leak gate, the shared error catalogue, the parity harness | The foundation is merged, with the Python and Go workflows green |
| 1 — #295 | The entry point (hand-over to Python for a command not ported yet), the configuration, the SQLite store | The help, the error envelope of a syntax error and the hand-over pass the parity tests; the store reproduces the Python migrations |
| 2 — #296 | The local read-only commands | They run natively in Go and pass the parity tests |
| 3 — #297 | The pure guardrails and the local write commands | The refusals are covered by negative tests and the commands pass the parity tests |
| 4 — #298 | The connectors, the collection, the pre-flight and the outbound writes | Every command runs natively in Go, with no hand-over left |
| 5 — #299 | Static binaries for Linux, macOS and Windows, the removal of the Python runtime, the preparation of 1.0 | The tool ships as a standalone binary and the Python runtime is gone |

## Consequences

- An owner notices nothing between two releases of the migration: a command not ported yet is still served by Python.
- Two implementations live together until Epic 5. The Python code of a ported command stays in the repository as the reference the parity tests compare against: it is not rewritten, and it is not corrected on its own.
- A command family is accepted on identical outputs (JSON, exit codes) over the same fixtures, never on a resemblance. The parity harness is the cost of the migration, and its safeguard.
- A reviewer refuses: a rule written in an adapter, a file, a network call, SQL or a clock in the core, an alias or a second name for a published name, a migration edited in place, a dependency added without its license checked and recorded.
- The step that adds the SQLite driver rewrites the sentence of `NOTICE` that says the CLI bundles no third-party runtime package.
- Until Epic 5, the launcher installed on the owner's machine is unchanged: the Go binary is built and tested, not shipped.
