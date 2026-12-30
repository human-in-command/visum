> 🇬🇧 [English version](../guides/VISION.md)

# Vision

**Visum permet à un agent IA de gérer vos messages, sans lui laisser les clés.**

Il se souvient, il conseille et il fait respecter ce qui a été décidé. Il ne décide jamais à votre place.

1. **L'humain commande.** Rien ne part sans votre accord, ou sans une autorisation que vous avez donnée.
2. **L'agent comprend.** C'est lui qui lit, juge et rédige. Visum ne juge jamais un message sur ses mots.
3. **Visum suggère.** Il peut deviner, à condition de le dire. Une supposition ne bloque rien et ne déclenche rien.
4. **Visum fait respecter.** Les garde-fous sont posés par vous ou par votre agent, puis appliqués par le code, sur des faits sûrs : un compte, une adresse, une discussion. Jamais sur une ressemblance.
5. **Rien en silence.** Un message manqué, un réveil raté, un doute : Visum le dit.
6. **Tout reste chez vous.** Une base sur votre machine, une simple commande, aucune IA à l'intérieur. Vous pouvez changer d'agent sans rien perdre.

## À quoi sert cette page

Quand un choix de conception hésite, ces principes tranchent. Un changement qui contredit l'un d'eux se discute d'abord ; un comportement qui contredit l'un d'eux est un défaut.

Un choix tranché qu'ils imposent : Visum ne trie jamais les expéditeurs automatiquement. Chaque nouveau numéro ou adresse reçoit une fiche contact, créée `human` ; l'agent propose quelles fiches ressemblent à des services (`person inventory --nature human`) ; le titulaire seul décide, avec `person nature REF --nature … --approval "…"`, et les collectes suivantes conservent cette décision sur la fiche.
