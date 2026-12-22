# ADR 0007: Shown is not read (marking policy)

Status: accepted (visum#29)

## Context

Messages at the `watch` level (`to_read`) need no action, but they are not read just because they were shown: an owner who answers the first two items of a long checkpoint list has not read the rest. visum#29 settled the policy; "mark as read once shown" was rejected by the owner.

## Decision

**The code never closes a `to_read` message itself.** The code does the judgment-free work: it groups messages by conversation and source, records which messages each checkpoint showed, computes the reading signals, and ages and caps the groups. The agent closes on a signal: the owner replied or reacted in the conversation, quoted the message or the group, or answered a checkpoint and named the group. Two things are not signals: acknowledging a checkpoint, and age. In bulk, a `to_read` group closes only on the owner's explicit answer at the weekly review (`seen_per_owner`).

## Consequences

- "Shown at N checkpoints" is a counting fact, never a mark of read.
- A group nobody ever reads stays open, becomes a count (`old_unread`), and may lead the agent to suggest muting it — not to close it silently.
