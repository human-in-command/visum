> 🇫🇷 [Version française](../fr/FEUILLE_DE_ROUTE.md)

# Roadmap

What is planned, without dates. Each item is an open issue; what is not done yet is listed in [LIMITATIONS.md](LIMITATIONS.md).

- **Migration to Go**, command family by command family, behind the same contract ([ADR 0002](../adr/0002-go-incremental-migration.md), epics [#295](https://github.com/human-in-command/visum/issues/295) to [#299](https://github.com/human-in-command/visum/issues/299)).
- **Isolation under a separate system account**, still 100% local, so that `assistant.db` and its tokens are out of the agent's reach ([#338](https://github.com/human-in-command/visum/issues/338)).
- **Caps on automatic sends** per hour and per day, and an explicit block on attachments in automatic mode on every channel ([#339](https://github.com/human-in-command/visum/issues/339)).
- **Optional veto delay**: a few minutes to cancel an automatic reply before it leaves ([#340](https://github.com/human-in-command/visum/issues/340)).
- **No automatic sender sorting**: every number gets a record, the agent proposes, you decide ([#355](https://github.com/human-in-command/visum/issues/355)).

Ideas and requests: [Discussions](https://github.com/human-in-command/visum/discussions) and [issues](https://github.com/human-in-command/visum/issues).
