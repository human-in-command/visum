> 🇫🇷 [Version française](../fr/VISION.fr.md)

# Vision

**Visum lets an AI agent handle your messages without handing it the keys.**

It remembers, it advises, and it enforces what was decided. It never decides in your place.

1. **The human is in command.** Nothing leaves without your approval, or without an authorization you gave.
2. **The agent understands.** It reads, judges, and writes. Visum never judges a message by its words.
3. **Visum suggests.** It may guess, as long as it says so. A guess blocks nothing and triggers nothing.
4. **Visum enforces.** Guardrails are set by you or by your agent, then applied by code, on certain facts: an account, an address, a conversation. Never on a resemblance.
5. **Nothing fails in silence.** A missed message, a failed wake-up, a doubt: Visum says so.
6. **Everything stays with you.** One database on your machine, one plain command, no AI inside. You can change agents without losing anything.

## Using this page

When a design choice is unclear, these principles decide. A change that contradicts one of them is discussed first; behavior that contradicts one of them is a bug.

One settled choice they decide: Visum never sorts senders automatically. Every new number or address gets a contact record, created `human`; the agent proposes which records look like services (`person inventory --nature human`); the owner alone decides, with `person nature REF --nature … --approval "…"`, and later collections keep that decision on the record.
