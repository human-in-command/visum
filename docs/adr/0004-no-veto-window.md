# ADR 0004: No veto window before an automatic send

Status: accepted (owner decision, visum#340 closed as not planned)

## Context

visum#340 asked for an opt-in delay before an automatic send leaves: the approved automatic reply would wait a few minutes as pending, be announced to the owner, and stay cancellable. The closing comment argued from a product without a background queue or daemon — a description that time has partly overtaken (`visum watch` loops, `visum serve` holds a socket).

## Decision

**No veto window.** The refusal stands, on the boundary that matters, not on the absence of a daemon: Visum keeps two send modes with a clear edge between them — proposal mode, where nothing leaves without the owner's explicit approval, and automatic mandates, bounded by scope, by the optional caps and attachment block (#339, #674, #675), and stopped at any moment by `visum auto suspend`. A deferred, cancellable dispatch would be a third, in-between mode: part automatic, part awaiting a veto, which blurs that edge and makes what left, and when, harder to state.

An owner who wants to see a message before it leaves has a proposal; an owner who wants replies to leave alone has a mandate. There is nothing between, by design.

## Consequences

- No `veto_delay_seconds` setting, no pending automatic-send queue.
- `visum auto suspend` remains the one way to stop automatic sending mid-flight.
