"""Rattachement des membres d'un chat à leur personne (lot N11, pur : listes en entrée, décisions en sortie).

Jamais de comparaison de noms : un membre se rattache par son mail ou son compte_id (voir `collecte.rattacher_auteur`) ; à défaut,
dans un chat 1-à-1, par le REPLI ci-dessous, qui s'appuie sur l'identité déjà établie des auteurs des messages.

Un membre sans adresse se reconnaît à son id de compte, noté sur sa ligne (`canal_membre.ref_compte`, visum#144)."""
from . import noms

SANS_ADRESSE = "(sans adresse)"      # fr-data
ADRESSE_NON_SURE = "(unverified address)"     # même texte dans toutes les langues : il se compare

# code de refus -> clé du catalogue (texte rendu par `i18n.t` à l'affichage)
RAISONS = {
    "aucun_auteur_autrui": "msg.membres.no_other_author",
    "plusieurs_auteurs": "msg.membres.several_authors",
    "aucun_membre_libre": "msg.membres.no_free_member",
    "plusieurs_membres_libres": "msg.membres.several_free_members",
    "aucun_membre_enregistre": "msg.membres.no_registered_member",
    "auteur_deja_membre": "msg.membres.author_already_member",
}


def decider_repli(auteurs, titulaire_id, deja_rattaches=(), membres_libres=1):
    """('ok', personne_id) | ('refus', raison) : l'interlocuteur d'un chat 1-à-1 non résolu par identité est l'UNIQUE auteur
    `autrui` du canal (identifié par `message.auteur_personne_id`, jamais par le nom).

    auteurs : personne_id des messages `autrui` du canal (None et le titulaire ignorés)
    deja_rattaches : personnes déjà rattachées à un membre du chat (hors le titulaire)
    membres_libres : nombre de membres non rattachés qui ne sont pas le titulaire (le chat 1-à-1 en a au plus un)"""
    distincts = {a for a in (auteurs or ()) if a is not None and a != titulaire_id}
    if not distincts:
        return "refus", "aucun_auteur_autrui"
    if len(distincts) > 1:
        return "refus", "plusieurs_auteurs"
    if membres_libres > 1:
        return "refus", "plusieurs_membres_libres"
    pid = next(iter(distincts))
    if pid in set(deja_rattaches or ()):
        return "refus", "auteur_deja_membre"
    return "ok", pid


def ligne_du_membre(lignes, membre):
    """La ligne `canal_membre` de ce membre, sinon None (visum#144). `lignes` : lignes du chat (mail, nom, ref_compte),
    par id. L'id de compte (ou `messagerie_id`) d'abord, puis l'adresse. Le nom seul ne sert qu'entre deux membres sans
    adresse, pour une ligne qui n'a pas encore d'id de compte ; une ligne qui porte un autre compte est quelqu'un
    d'autre, même nom ou non."""
    compte = membre.get("compte_id") or membre.get("messagerie_id")
    mail = (membre.get("mail") or "").strip().lower()
    if compte:
        for l in lignes:
            if l["ref_compte"] == compte:
                return l
        lignes = [l for l in lignes if not l["ref_compte"]]
    if mail:
        return next((l for l in lignes if (l["mail"] or "").strip().lower() == mail), None)
    nom = noms.normaliser(membre.get("nom"))
    return next((l for l in lignes if nom and not l["mail"] and noms.normaliser(l["nom"]) == nom), None)


def adresse_sure(membre):
    """L'adresse du membre, None s'il n'en a pas ou si la source ne la garantit pas (`mail_certain` faux)."""
    return (membre.get("mail") or None) if membre.get("mail_certain", True) else None


def etiquette(membre):
    """Comment un membre relu s'écrit dans un contrôle d'envoi : son adresse si elle est sûre, sinon son adresse ou son nom
    et son id de compte ou identifiant messagerie."""
    if adresse_sure(membre):
        return membre["mail"]
    ref = membre.get("compte_id") or membre.get("messagerie_id")
    texte = "%s %s" % ((membre["mail"], ADRESSE_NON_SURE) if membre.get("mail") else (membre.get("nom") or "?", SANS_ADRESSE))
    return "%s [%s]" % (texte, ref) if ref else texte


def par_nom(attendu):
    """Vrai pour un membre attendu écrit par son seul nom, « nom (sans adresse) »."""
    return str(attendu or "").strip().casefold().endswith(SANS_ADRESSE)


def gardes_par_compte(attendus, membres, connus=()):
    """Les membres attendus, ceux écrits par leur seul nom (« nom (sans adresse) », garde d'avant visum#144) étant remplacés
    par le compte qu'ils désignent : le seul noté sous ce nom dans ce chat (`connus` : [(nom, ref_compte)], membres partis
    compris), ou, si aucun n'est noté, celui du seul membre relu de ce nom. Plusieurs comptes pour ce nom : la garde reste
    telle quelle, donc l'envoi est refusé, et un homonyme ne passe jamais."""
    def cle(texte):
        return str(texte or "").strip().casefold()
    sortie = []
    for attendu in attendus or []:
        if not par_nom(attendu):
            sortie.append(attendu)
            continue
        comptes = {c for nom, c in connus if c and cle("%s %s" % (nom, SANS_ADRESSE)) == cle(attendu)} or {
            m["compte_id"] for m in membres or [] if not m.get("mail") and m.get("compte_id")
            and cle("%s %s" % (m.get("nom"), SANS_ADRESSE)) == cle(attendu)}
        compte = next(iter(comptes)) if len(comptes) == 1 else None
        sortie.append("%s [%s]" % (str(attendu).strip(), compte) if compte else attendu)
    return sortie
