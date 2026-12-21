> 🇬🇧 [English version](../../CHANGELOG.md)

# Journal des versions

Visum ne tient pas de journal écrit à la main : l’historique est généré à partir des pull requests fusionnées, il ne peut donc pas s’écarter du code.

- **Notes de version** : chaque version sur [GitHub Releases](https://github.com/human-in-command/visum/releases) liste ses pull requests par type (fonctionnalités, corrections, changements incompatibles avec leur étape de migration).
- **Lisible par une machine** : chaque version porte un `changelog.json` (version, version précédente, date, et une entrée par pull request avec son type, son issue et sa note d’incompatibilité), à côté de `SHA256SUMS.txt`.
- **Versions** : étiquettes SemVer (la série `1.x` garde compatibles le contrat CLI, le JSON, la configuration et la base locale ; les changements incompatibles attendent une majeure) ; les versions candidates (`vX.Y.Z-rc.N`) sont publiées comme préversions.

Comment les versions sont construites : [AGENT_GUIDES/release.md](../../AGENT_GUIDES/release.md) (en anglais). Ce qui n’est pas encore fait : [LIMITES.md](LIMITES.md).
