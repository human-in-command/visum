# ADR 0003: 1.x keeps the public surface

Status: accepted

## Context

[ADR 0001](0001-pre-1-0-no-compat-aliases.md) ruled only before `1.0`: there, a rename or a removal shipped in one breaking change with a `feat!:` / `fix!:` title. With `1.0` released, nothing stated the rule from then on. Owners and their agents build scripts and configurations on the public surface — CLI commands and options, JSON keys, error codes, configuration keys — and `1.0` is what made that reliance a commitment (visum#767).

## Decision

**From `1.0`, a rename or a removal on the public surface is a breaking change, and a breaking change ships only in a new major version.** A `1.x` release keeps every published name and adds to the surface without taking from it. A name that must go is first announced (release notes, docs, a warning when it is used) and is actually removed no earlier than the next major version.

The pre-`1.0` rules that carry no version deadline stay in force, without the one-shot breaking change: no alias or second name for a published name, migrations stay numbered and immutable, and the error catalogue holds one public code per meaning that a script can rely on.

## Consequences

- Upgrading within `1.x` cannot break a script or a configuration file.
- The `## Breaking` section of a pull request title or body is reserved for a major version.
- Reviewers refuse a rename or a removal in a `1.x` release, and refuse an alias anywhere.

## Exception: French values in the JSON contract (visum#774)

The public surface is English. A few JSON **values** shipped in French (pre-flight alert codes, `refusal.rule` labels, `modified` values, two keys): they break that rule rather than form a name anyone should keep. The owner decided to fix them in one `1.x` minor release, as bugs, announced under `## Breaking` in that release's notes, with the alert codes catalogued like error codes. This exception covers those values only, once. Configuration keys stay as they are until the next major version, which ships a command that migrates the configuration file.
