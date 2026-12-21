> 🇫🇷 [Version française](docs/fr/JOURNAL_DES_VERSIONS.md)

# Changelog

Visum keeps no hand-written changelog: the history is generated from merged pull requests, so it cannot drift from the code.

- **Release notes**: each version on [GitHub Releases](https://github.com/human-in-command/visum/releases) lists its pull requests by type (features, fixes, breaking changes with their migration step).
- **Machine-readable**: every release carries a `changelog.json` (version, previous version, date, and one entry per pull request with its type, issue and breaking note), next to `SHA256SUMS.txt`.
- **Versions**: SemVer tags (`1.x` keeps the CLI, JSON contract, configuration, and local database compatible; breaking changes wait for a new major); release candidates (`vX.Y.Z-rc.N`) are published as pre-releases.

How releases are built: [AGENT_GUIDES/release.md](AGENT_GUIDES/release.md). What is not done yet: [docs/reference/LIMITATIONS.md](docs/reference/LIMITATIONS.md).
