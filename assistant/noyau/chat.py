"""Démarrer un chat Teams à deux : règles pures.

Un premier message à une personne avec qui le titulaire n'a pas encore de chat 1-à-1 passe par les mêmes garde-fous que
tout envoi (matrice, proposition validée ou mandat, marque, engagement, interrupteur, pre-flight). Tant que le chat n'existe
pas, la base le représente par un canal « pseudo » de type `chat_1a1` (référence `chat-nouveau:<personne_id>`), créé au
pre-flight (écriture en base seulement) ; le chat Teams n'est créé par Graph (`POST /chats`, oneOnOne) qu'à l'envoi, puis le
canal pseudo prend l'identifiant réel (la collecte le retrouve alors comme tout chat).
"""
import re

from .. import i18n
from . import membres as membres_mod, telephone as telephone_mod

PREFIXE_PSEUDO = "chat-nouveau:"
_RE_PSEUDO = re.compile(r"chat-nouveau:(\d+)")


def ref_pseudo(personne_id):
    return "%s%d" % (PREFIXE_PSEUDO, int(personne_id))


def personne_de_ref(ref):
    """Id de la personne d'un canal pseudo, sinon None."""
    m = _RE_PSEUDO.fullmatch(str(ref or ""))
    return int(m.group(1)) if m else None


def est_ref_pseudo(ref):
    return personne_de_ref(ref) is not None


def choisir_chat_existant(canaux, personne_id, titulaire_ids):
    """Le chat 1-à-1 déjà connu avec la personne, s'il y en a un : canal de type `chat_1a1` (pas pseudo) dont les membres
    connus, hors titulaire (sauf si la personne ciblée est le titulaire elle-même), sont EXACTEMENT {personne_id}.
    Plusieurs : le plus récemment actif (`dernier`, ISO UTC), les autres sont rendus dans `ecartes`.
    `canaux` : [{id, type, ref_externe, membres: [personne_id], dernier}].
    Rend {"canal_id": id ou None, "ecartes": [ids]}."""
    titulaire = set(titulaire_ids or ())
    exclu = set() if personne_id in titulaire else titulaire
    bons = [c for c in canaux if c.get("type") == "chat_1a1" and not est_ref_pseudo(c.get("ref_externe"))
            and {m for m in (c.get("membres") or []) if m is not None} - exclu == {personne_id}]
    if not bons:
        return {"canal_id": None, "ecartes": []}
    bons.sort(key=lambda c: (c.get("dernier") or "", c["id"]), reverse=True)
    return {"canal_id": bons[0]["id"], "ecartes": [c["id"] for c in bons[1:]]}


def cible_connecteur(identites):
    """Qui inviter dans le chat, depuis les identités en cours de la personne ([{type, valeur}]) : l'id AAD d'abord (sûr),
    sinon l'adresse mail, supposée être le nom d'utilisateur (UPN) du compte Microsoft (avertissement : Graph refuse sinon,
    et rien ne part). Plusieurs valeurs du même type sans id AAD unique : refus (jamais deviné).
    Rend {"utilisateur", "par", "compte_id", "mail", "avertissement", "refus"}."""
    aad = sorted({str(i["valeur"]).strip() for i in identites if i.get("type") == "compte_id" and str(i.get("valeur") or "").strip()})
    mails = sorted({str(i["valeur"]).strip().lower() for i in identites
                    if i.get("type") == "mail" and str(i.get("valeur") or "").strip()})
    sortie = {"utilisateur": None, "par": None, "compte_id": aad[0] if len(aad) == 1 else None, "mail": mails[0] if len(mails) == 1 else None, "avertissement": None,
              "refus": None}
    if len(aad) == 1:
        sortie.update(utilisateur=aad[0], par="compte_id")
    elif len(aad) > 1:
        sortie["refus"] = i18n.t("msg.chat.several_account_ids")
    elif len(mails) == 1:
        sortie.update(utilisateur=mails[0], par="mail",
                      avertissement=i18n.t("msg.chat.address_assumed_account", mail=mails[0]))
    elif len(mails) > 1:
        sortie["refus"] = i18n.t("msg.chat.several_addresses_no_id")
    else:
        sortie["refus"] = i18n.t("msg.chat.no_identity")
    return sortie


def cible_messagerie(identites, prefixe):
    """Qui joindre sur un connecteur de messagerie téléphonique (`prefixe`: `'sms'`, `'wa'` ou `'gm'`), depuis les
    identités en cours de la personne ([{type, valeur}]). Pur.

    - `sms`, `gm` : un unique numéro `telephone` normalisé E.164 (un premier message 1-à-1 cible le numéro).
    - `wa` : un unique `messagerie_id` commençant par `wa:`, sinon `<chiffres>@s.whatsapp.net` depuis un unique
      `telephone`.
    - Plusieurs valeurs ou aucune : refus explicite, jamais deviné.
    """
    pref = (prefixe or "").strip().lower().rstrip(":")
    tag = pref + ":"
    tels = sorted({t for i in (identites or ()) if i.get("type") == "telephone"
                   for t in (telephone_mod.essayer(i.get("valeur")),) if t})
    mids = sorted({str(i["valeur"]).strip() for i in (identites or ())
                   if i.get("type") == "messagerie_id"
                   and str(i.get("valeur") or "").strip().startswith(tag)
                   and len(str(i.get("valeur") or "").strip()) > len(tag)})
    sortie = {"utilisateur": None, "par": None, "compte_id": None, "mail": None,
              "telephone": tels[0] if len(tels) == 1 else None, "ref_externe": None,
              "avertissement": None, "refus": None}
    if pref in ("sms", "gm"):
        if len(tels) == 1:
            sortie.update(utilisateur=tels[0], par="telephone", ref_externe="%s:%s" % (pref, tels[0]))
        elif len(tels) > 1:
            sortie["refus"] = i18n.t("msg.chat.several_phones")
        else:
            sortie["refus"] = i18n.t("msg.chat.no_phone")
        return sortie
    if pref == "wa":
        if len(mids) == 1:
            jid = mids[0][len(tag):]
            sortie.update(utilisateur=jid, par="messagerie_id", ref_externe=mids[0])
        elif len(mids) > 1:
            sortie["refus"] = i18n.t("msg.chat.several_phones")
        elif len(tels) == 1:
            jid = "%s@s.whatsapp.net" % tels[0].lstrip("+")
            sortie.update(utilisateur=jid, par="telephone", ref_externe="wa:" + jid)
        elif len(tels) > 1:
            sortie["refus"] = i18n.t("msg.chat.several_phones")
        else:
            sortie["refus"] = i18n.t("msg.chat.no_phone")
        return sortie
    if len(mids) == 1:
        val = mids[0][len(tag):]
        sortie.update(utilisateur=val, par="messagerie_id", ref_externe=mids[0])
    elif len(mids) > 1:
        sortie["refus"] = i18n.t("msg.chat.several_phones")
    elif len(tels) == 1:
        sortie.update(utilisateur=tels[0], par="telephone", ref_externe="%s:%s" % (pref, tels[0]))
    elif len(tels) > 1:
        sortie["refus"] = i18n.t("msg.chat.several_phones")
    else:
        sortie["refus"] = i18n.t("msg.chat.no_phone")
    return sortie


def choisir_compte(demande, defaut_atteint, autres_atteignant):
    """Choisit le compte de chat à utiliser pour joindre une personne (pur, jamais de choix arbitraire).

    - `demande` (`--account`) : gagne s'il atteint la personne, sinon refus explicite.
    - Sinon `defaut_atteint` (slug du compte par défaut s'il atteint la personne, sinon None) : comportement actuel
      strictement inchangé.
    - Sinon l'unique compte de `autres_atteignant`.
    - Plusieurs autres sans compte par défaut : refus qui les liste.
    - Aucun compte n'atteint sans demande : `{"compte": None, "refus": None}` (l'appelant rend le refus d'identité).
    """
    dem = (demande or "").strip() or None
    defaut = (defaut_atteint or "").strip() or None
    autres = list(dict.fromkeys(str(c).strip() for c in (autres_atteignant or ()) if str(c or "").strip() and str(c).strip() != defaut))
    atteignants = ([defaut] if defaut else []) + autres
    if dem is not None:
        if dem in atteignants:
            return {"compte": dem, "refus": None}
        return {"compte": None, "refus": i18n.t("msg.chat.account_cannot_reach", compte=dem)}
    if defaut is not None:
        return {"compte": defaut, "refus": None}
    if len(autres) == 1:
        return {"compte": autres[0], "refus": None}
    if len(autres) > 1:
        return {"compte": None, "refus": i18n.t("msg.chat.several_accounts", comptes=", ".join(autres))}
    return {"compte": None, "refus": None}


def _norm(x):
    return str(x or "").strip().casefold()


def _est(membre, aad, mails):
    if aad and _norm(membre.get("compte_id")) == _norm(aad):
        return True
    mail = membres_mod.adresse_sure(membre)
    return bool(mail) and _norm(mail) in {_norm(m) for m in mails if m}


def ecart_membres(membres, moi, cible):
    """Écarts entre les membres relus du chat créé et ce qui est attendu : exactement deux membres, le titulaire (`moi` :
    {compte_id, adresses}) et la personne (`cible` : {compte_id, mail}). Liste vide = conforme. Rien ne part sur un écart."""
    ecarts = []
    if len(membres) != 2:
        ecarts.append(i18n.t("msg.chat.member_count_pair", n=len(membres)))
    moi_mails = list((moi or {}).get("adresses") or []) + [(moi or {}).get("mail")]
    if not any(_est(m, (moi or {}).get("compte_id"), moi_mails) for m in membres):
        ecarts.append(i18n.t("msg.chat.owner_not_member"))
    cible_mail = (cible or {}).get("mail")
    if (cible or {}).get("par") == "mail" and not cible_mail:
        cible_mail = (cible or {}).get("utilisateur")
    if not any(_est(m, (cible or {}).get("compte_id"), [cible_mail]) for m in membres):
        ecarts.append(i18n.t("msg.chat.person_absent"))
    autres = [m for m in membres if not _est(m, (moi or {}).get("compte_id"), moi_mails)
              and not _est(m, (cible or {}).get("compte_id"), [cible_mail])]
    if autres:
        ecarts.append(i18n.t("msg.chat.unexpected_members", membres=", ".join(
            membres_mod.etiquette(m) if m.get("mail") else m.get("nom") or m.get("compte_id") or "?" for m in autres)))
    return ecarts


# ====================================================================== discussion à plusieurs
# Un premier message dans une NOUVELLE discussion Teams à plusieurs (`chatType: group`, sans équipe) : canal pseudo de type
# `chat_groupe`, référence `chat-groupe-nouveau:<ids triés>` (les destinataires, titulaire exclu), créé au pre-flight ; le chat
# n'est créé par Graph qu'à l'envoi. Contrairement au oneOnOne, Graph NE RÉUTILISE PAS un groupe existant : chaque `POST /chats`
# crée un nouveau chat. D'où : jamais de rejeu, et un chat créé sans message est retenu (lien `graph/chat_cree`) pour qu'un nouvel
# essai y poste au lieu d'en créer un autre.

PREFIXE_GROUPE = "chat-groupe-nouveau:"
_RE_GROUPE = re.compile(r"chat-groupe-nouveau:(\d+(?:,\d+)+)")


def ref_pseudo_groupe(personne_ids):
    """Référence du canal pseudo d'un groupe : les ids des destinataires (2 au moins, titulaire exclu), triés, sans doublon."""
    ids = sorted({int(i) for i in personne_ids})
    if len(ids) < 2:
        raise ValueError(i18n.t("msg.chat.group_needs_two"))
    return PREFIXE_GROUPE + ",".join(str(i) for i in ids)


def personnes_de_ref_groupe(ref):
    """Ids des destinataires d'un canal pseudo de groupe (liste triée), sinon None."""
    m = _RE_GROUPE.fullmatch(str(ref or ""))
    return [int(x) for x in m.group(1).split(",")] if m else None


def est_ref_pseudo_groupe(ref):
    return personnes_de_ref_groupe(ref) is not None


def est_ref_nouveau(ref):
    """Canal pseudo d'un chat pas encore créé : à deux ou à plusieurs."""
    return est_ref_pseudo(ref) or est_ref_pseudo_groupe(ref)


def choisir_groupe_existant(canaux, personne_ids, titulaire_ids):
    """Chats de groupe déjà connus dont les membres connus, hors titulaire, sont EXACTEMENT ces personnes (pour avertir :
    une nouvelle discussion n'est jamais fusionnée avec eux). `canaux` : [{id, type, ref_externe, membres}]. Rend [ids]."""
    titulaire, voulu = set(titulaire_ids or ()), set(personne_ids)
    return sorted(c["id"] for c in canaux if c.get("type") == "chat_groupe" and not est_ref_nouveau(c.get("ref_externe"))
                  and {m for m in (c.get("membres") or []) if m is not None} - titulaire == voulu)


def cibles_connecteur(identites_par_personne):
    """Cible Graph de chaque destinataire (`cible_connecteur`), dans l'ordre donné. `identites_par_personne` :
    [{"personne_id", "nom", "identites": [{type, valeur}]}]. Rend {"cibles": [...], "refus": [phrases], "avertissements": [...]}
    ; un refus (identité manquante ou ambiguë) ou deux destinataires désignant le même compte : rien ne part."""
    cibles, refus, avert, vus = [], [], [], {}
    for p in identites_par_personne:
        c = dict(cible_connecteur(p.get("identites") or []), personne_id=p.get("personne_id"), nom=p.get("nom"))
        cibles.append(c)
        if c["refus"]:
            refus.append("%s : %s" % (p.get("nom"), c["refus"]))
        elif c["avertissement"]:
            avert.append("%s : %s" % (p.get("nom"), c["avertissement"]))
        cle = _norm(c["utilisateur"])
        if cle:
            if cle in vus:
                refus.append(i18n.t("msg.chat.same_account", premier=vus[cle], second=p.get("nom"), compte=c["utilisateur"]))
            vus[cle] = p.get("nom")
    return {"cibles": cibles, "refus": refus, "avertissements": avert}


def _cible_mail(cible):
    mail = (cible or {}).get("mail")
    if (cible or {}).get("par") == "mail" and not mail:
        mail = (cible or {}).get("utilisateur")
    return mail


_TITULAIRE = object()


def _nom_attendu(nom):
    return i18n.t("msg.chat.the_owner") if nom is _TITULAIRE else nom


def ecart_membres_groupe(membres, moi, cibles):
    """Écarts entre les membres relus d'une discussion à plusieurs et l'ensemble attendu : le titulaire (`moi` : {compte_id,
    adresses}) et CHAQUE cible ({compte_id, mail, par, utilisateur, nom}), personne d'autre, chacun une seule fois. Un membre relu
    se reconnaît par son id AAD, à défaut par son adresse. Liste vide = conforme ; rien ne part sur un écart."""
    moi = moi or {}
    attendus = [(_TITULAIRE, moi.get("compte_id"), list(moi.get("adresses") or []) + [moi.get("mail")])]
    attendus += [(c.get("nom") or c.get("utilisateur") or "?", c.get("compte_id"), [_cible_mail(c)]) for c in cibles or []]
    ecarts = []
    if len(membres) != len(attendus):
        ecarts.append(i18n.t("msg.chat.member_count_group", n=len(membres), attendus=len(attendus),
                             destinataires=len(attendus) - 1))
    reconnus = [False] * len(membres)
    for nom, aad, mails in attendus:
        trouves = [i for i, m in enumerate(membres) if _est(m, aad, mails)]
        if not trouves:
            ecarts.append(i18n.t("msg.chat.owner_not_member") if nom is _TITULAIRE
                          else i18n.t("msg.chat.member_absent", nom=nom))
        elif len(trouves) > 1:
            ecarts.append(i18n.t("msg.chat.member_repeated", nom=_nom_attendu(nom), n=len(trouves)))
        for i in trouves:
            reconnus[i] = True
    autres = [m for i, m in enumerate(membres) if not reconnus[i]]
    if autres:
        ecarts.append(i18n.t("msg.chat.unexpected_members", membres=", ".join(
            membres_mod.etiquette(m) if m.get("mail") else m.get("nom") or m.get("compte_id") or "?" for m in autres)))
    return ecarts


# ====================================================================== images dans un message Teams (visum#113)
# Même forme qu'un mail (visum#77) : un repère `[image: NOM]` et un `--inline NOM=CHEMIN`, scellés au pre-flight. Chez Graph,
# chaque image part dans `hostedContents` du même POST, avec un identifiant temporaire (« 1 », « 2 »…) que le corps HTML
# appelle par `<img src="../hostedContents/N/$value">`. Pas de OneDrive.

def images_hebergees(images):
    """Les images en ligne numérotées pour `hostedContents` (pur) : chacune reçoit `id_temporaire` (« 1 », « 2 »…, dans
    l'ordre des `--inline`). `images` : [{"nom", …}] ; rend une copie de chaque."""
    return [dict(i, id_temporaire=str(n)) for n, i in enumerate(images or (), start=1)]


def source_hebergee(image):
    """L'adresse d'une image hébergée dans le corps du message (pur) : `../hostedContents/N/$value`."""
    return "../hostedContents/%s/$value" % image["id_temporaire"]


def ecart_images_postees(declarees, hebergees):
    """Après l'envoi : le message relu porte-t-il une image hébergée par image déclarée ? (pur). `declarees` : nombre
    d'images envoyées ; `hebergees` : nombre relu chez Graph, ou None si la relecture a échoué. Rend None (rien à
    signaler) ou le texte de l'écart. Jamais de renvoi : l'écart se signale seulement."""
    if not declarees:
        return None
    if hebergees is None:
        return i18n.t("msg.chat.images_not_reread", n=declarees)
    if hebergees < declarees:
        return i18n.t("msg.chat.images_missing_after_send", n=declarees, vues=hebergees)
    return None
