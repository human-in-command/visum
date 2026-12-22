# ADR 0009: The kill switch stays a command

Status: accepted (owner decision on visum#769)

## Context

visum#769 asked whether an exact owner command written in the owner's own channel (for example a message that is exactly `/stop` in the notes chat or the bridge thread) should set the kill switch itself, so the owner could stop automatic sending without going through the very agent that may be the problem.

## Decision

**Stopping automatic sending stays a command**: `visum auto suspend`, run by the agent or from a terminal on the machine that hosts Visum. The owner declined the in-channel matcher. The kill switch is one plain command on the machine that owns the database; no incoming message, from any channel, ever flips it.

## Consequences

- No exact-text matcher on owner messages in the ingest, the bridge read or the core.
- `visum auto resume` brings automatic sending back, with the owner's approval as everywhere else.
