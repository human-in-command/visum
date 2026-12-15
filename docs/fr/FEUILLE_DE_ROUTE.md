> 🇬🇧 [English version](../reference/ROADMAP.md)

# Feuille de route

Ce qui est prévu, sans date. Chaque point est une issue ouverte ; ce qui n’est pas encore fait est listé dans [LIMITES.md](LIMITES.md).

- **Migration vers Go**, famille de commandes par famille de commandes, derrière le même contrat ([ADR 0002](../adr/0002-go-incremental-migration.md), epics [#295](https://github.com/human-in-command/visum/issues/295) à [#299](https://github.com/human-in-command/visum/issues/299)).
- **Isolation sous un compte système à part**, toujours 100 % local, pour mettre `assistant.db` et ses jetons hors de portée de l’agent ([#338](https://github.com/human-in-command/visum/issues/338)).
- **Plafonds d’envois automatiques** par heure et par jour, et blocage explicite des pièces jointes en mode automatique sur tous les canaux ([#339](https://github.com/human-in-command/visum/issues/339)).
- **Délai de veto optionnel** : quelques minutes pour annuler une réponse automatique avant son départ ([#340](https://github.com/human-in-command/visum/issues/340)).
- **Pas de tri automatique des expéditeurs** : chaque numéro a sa fiche, l’agent propose, vous décidez ([#355](https://github.com/human-in-command/visum/issues/355)).

Idées et demandes : [Discussions](https://github.com/human-in-command/visum/discussions) et [issues](https://github.com/human-in-command/visum/issues).
