# ADR 0006: No automatic sender sorting

Status: accepted (visum#355, done through #669, #671 and #687)

## Context

Collection used to decide by itself, by parsing numbers and identifiers, whether a sender was a person or an automated service. The owner refused the whole idea: the tool does not judge a sender by its shape (vision principle 2, "Visum never judges a message by its words").

## Decision

**Visum never sorts senders automatically, product-wide.** No connector classifies a sender as a person, a service or an automated account by parsing its number, its address or its identifier. Every new number or address gets a contact record, created `human`. The agent proposes which records look like services (`person inventory --nature human`); the owner alone decides, with `person nature REF --nature … --approval "…"`, and later collections keep that decision on the record. The same refusal covers triage: no address-based "automated sender" classification in triage, wake-ups, ingest or search (#687).

## Consequences

- A wrong nature comes from a declared decision that the owner can correct, never from a heuristic nobody can point to.
- Unclassified senders exist and are visible: the agent lists them and proposes, instead of the code deciding in the dark.
