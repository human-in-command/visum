# Testing: Pure Offline Unit Tests

All product tests are Go tests (`*_test.go`) next to the code they cover.

- **Pure offline tests only**: tests must never make live network requests or depend on any real user account, token, config file, or personal database.
- **Never run live tests against an owner's accounts** (even read-only) outside agreed routines without explicit permission.
- **Synthetic fixtures only**: use clearly fictitious names, `@example.com` / `@exemple.test` emails, and synthetic IDs. Never copy real names or message excerpts into test data.
- **Negative guardrail tests**: every new guardrail, policy rule, or connector must include negative tests proving invalid or unconfirmed actions are refused with exit code `3` (or `6` for stale state).

Run the test suite and static checks before handing over any change (or let CI run them, when `AGENT.local.md` says so):

```bash
gofmt -l .                  # prints nothing
go vet ./...
golangci-lint run
CGO_ENABLED=0 go test ./...
go test -race ./...         # the race detector needs cgo
```

By default the Go tools use every core. On a machine that also runs other services, cap them, and check only the packages you touched; CI covers the rest:

```bash
GOMAXPROCS=2 go vet -p 2 ./internal/core
GOMAXPROCS=2 golangci-lint run --concurrency=2 ./internal/core
GOMAXPROCS=2 go test -p 2 -parallel 2 ./internal/core
```

A run can be isolated without the real installation: `ASSISTANT_DB` + `ASSISTANT_CONF` + `ASSISTANT_PIECES` are enough: the write journal then sits in the database's folder (set `ASSISTANT_ECRITURES_LOG` to put it elsewhere).

Built-in guards that run inside the suite (fix failures at the root, never silence them):

| Guard test | What it verifies |
|---|---|
| `internal/architecture_test.go` | Layering of the module, file size and naming, repository root layout, internal Markdown links |
| `internal/comments_test.go` | Comment lines per package, against a ceiling that only goes down |
| `internal/store/schema_test.go` | Migration chain integrity, base schema, expected tables/columns |
| `internal/core/errors_test.go` | The error catalogue: families, exit codes, every code |
| `internal/core/i18n_test.go` | English and French catalogues in parity |

`tools/leak_gate.py` is checked separately ([workflow](workflow.md#leak-gate)).
