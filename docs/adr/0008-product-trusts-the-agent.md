# ADR 0008: The product trusts the agent; no echoed approval code

Status: accepted (owner decisions on visum#768)

## Context

visum#768 asked the owner to decide how an approval is bound to the action it approves: whether Visum should post a short code naming the action and accept only an owner reply containing that exact code for the writes that widen authority, and whether those writes should require a verified approval even under `[approval] verify = none`. The owner declined both points.

## Decision

**No echoed approval code; the product trusts the agent that stands between the owner and the messages.** Visum proves *who* wrote an approval (`verify = notes | bridge`), never *what* it approved: it never reads the words (vision principle 2). Under the default `verify = none`, the agent keeps declaring the approval for every write, including the ones that widen its own authority (activating an automatic mandate, `phase set cruise`, `auto resume`, relaxing caps or the access mode). A deliberately hostile agent is out of scope ([LIMITATIONS.md](../reference/LIMITATIONS.md)); ordinary mistakes and injections are the threat model. The protections that remain are facts, not readings: a verified approval is single-use and fresh (#742), the sealed text is checked byte for byte, and the live thread and membership checks refuse a send when the conversation moved.

## Consequences

- No approval code is generated, posted or matched.
- The trust posture is shown as facts in `state` and `welcome` (#743), so the owner sees what they are running.
