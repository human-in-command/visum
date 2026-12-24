# Where Each Document Goes

One place per information: a page answers one question, and the others link to it.

| Place | Answers | Kept up to date |
|---|---|---|
| [README.md](../README.md) | What is it, and how do I start? | Yes, at each stable version |
| [docs/guides/](guides/) | How do I use it? | Yes, in the pull request that changes the behavior |
| [docs/reference/](reference/) | What is true today? | Yes, in the pull request that changes the fact |
| [docs/reference/ROADMAP.md](reference/ROADMAP.md) | What comes next? | Yes, at each version |
| [docs/adr/](adr/) | Why was this decided? | **No**: never rewritten, a new decision replaces the old one |
| [docs/assets/](assets/) | What does it look like? | Yes, before each stable version; an image nothing shows is removed |
| [docs/fr/](fr/) | The same pages, in French | Yes, in the pull request that changes the English page |
| [AGENT_GUIDES/](../AGENT_GUIDES/) | How do we work here? | Only when a rule changes |
| [AGENTS.md](../AGENTS.md) | Which rules always hold, and which guide to open? | Only with the maintainer's approval |
| [CHANGELOG.md](../CHANGELOG.md) | What changed? | Nobody writes it: the releases are made from the pull requests |

## What goes in a page

- **The code says what happens, and the tests check it.** The documentation keeps what the code does not say: why, how to use it, how to work.
- **Lists are generated from the code**, never corrected by hand: [ERRORS.md](reference/ERRORS.md) and [ALERTS.md](reference/ALERTS.md) today; the command list follows ([#949](https://github.com/human-in-command/visum/issues/949)).
- **An agent guide states rules and where to look.** It may name a folder, a command or a test. It names a piece of code only inside a rule or a step, never to describe it.
- **An ADR fits on one page**: the context, the decision, the consequences. Write one only for a lasting decision that is hard to undo. The description of a feature goes in the reference, or in its issue until it exists.
