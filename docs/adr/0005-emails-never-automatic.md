# ADR 0005: Emails never send automatically

Status: accepted

## Context

Automatic sending under a mandate answers a chat message that is still open. No issue records the email rule; it lives in the code and in the public docs. This record states it so it can be cited (visum#767).

## Decision

**An email never leaves automatically.** Every mail write — reply, forward, new mail — goes through pre-flight and waits for the owner's approval. In code, the coded system-wide default for every mail channel is `never` (`internal/core/governance_matrix.go`, the mail default that `ResolveSendMode` applies), and the signature mark does not apply to mail ("email: signature mark only applies to chat messages (owner policy)"). In the docs: "Emails always wait for your approval" ([HOW_IT_WORKS.md](../reference/HOW_IT_WORKS.md)).

## Consequences

- A mandate, however wide, never covers email; a mail send always carries the owner's approval.
- The mail default is in code, not a setting; changing it would be a design change, discussed first.
