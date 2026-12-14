"""Deterministic memory prompts at the end of `wakeup close` and of a send (visum#323). Strictly read-only.

Everything here is read from what is already measured: the people of the exchange and whether they are qualified
(`noyau/qualification.est_personne_qualifiee`), the last durable fact or note of each of them compared with the start
of the exchange, the topic of each message (or of the pre-flight), and whether a dated follow-up is already set
(`echeance_relance`, a declared follow-up, or an open case with a deadline). No text is read, no name is guessed.
Pure line shapes and ordering: `noyau/memory_prompts.py`."""
from . import i18n, services_suite
from .noyau import depot, memory_prompts as pur, qualification as qualif_pur

STATUTS_ATTENTE = ("a_repondre", "envoye")
DOSSIERS_OUVERTS = ("ouvert", "attente_titulaire", "attente_tiers")


def _valeur(objet, cle):
    """`objet[cle]` for a dict or a row, None when absent."""
    if objet is None:
        return None
    try:
        return objet[cle]
    except (KeyError, IndexError, TypeError):
        get = getattr(objet, "get", None)
        return get(cle) if callable(get) else None


def _en_dict(objet):
    """A plain dict copy of a row or a dict, or None."""
    if objet is None:
        return None
    if isinstance(objet, dict):
        return dict(objet)
    try:
        return {cle: objet[cle] for cle in objet.keys()}
    except Exception:       # noqa: BLE001 : a shape we cannot read prompts nothing about this message
        return None


def _humain(con, personne_id):
    """The person row when it is a non-owner human record still usable, else None."""
    if personne_id is None:
        return None
    pe = depot.un(con, "SELECT * FROM personne WHERE id=?", (personne_id,))
    if pe is None or pe["est_titulaire"] or pe["archive_le"] or pe["nature"] in qualif_pur.NATURES_IGNOREES:
        return None
    return pe


def _qualifiee(con, pe):
    """Whether this person record is qualified today (same reading as `required_actions`)."""
    pid = pe["id"]
    vue = depot.un(con, "SELECT fonction, organisation FROM v_index WHERE personne_id=?", (pid,)) or {}
    conf = depot.un(con, "SELECT niveau FROM confiance WHERE personne_id=? AND valide_au IS NULL "
                         "ORDER BY id DESC LIMIT 1", (pid,))
    faits = depot.tous(con, "SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL",
                       (pid,))
    return qualif_pur.est_personne_qualifiee(
        {"nature": pe["nature"], "est_titulaire": pe["est_titulaire"],
         "confiance": conf["niveau"] if conf else None, "faits": faits,
         "fonction": vue.get("fonction"), "organisation": vue.get("organisation")})


def _sans_fait_recente(con, personne_id, debut):
    """True when no current durable fact and no current note of this person dates from the start of the exchange."""
    if not debut:
        return True
    dernier_fait = depot.un(
        con, "SELECT MAX(cree_le) AS le FROM fait_personne WHERE personne_id=? AND valide_au IS NULL",
        (personne_id,))
    dernier_note = depot.un(
        con, "SELECT MAX(cree_le) AS le FROM note WHERE objet_table='personne' AND objet_id=? "
             "AND valide_au IS NULL", (personne_id,))
    for ligne in (dernier_fait, dernier_note):
        le = ligne["le"] if ligne else None
        if le is not None and le >= debut:
            return False
    return True


def _sujets_connus(con, m):
    """Slugs of the topics already seen in this message's conversation, then of its author."""
    slugs = []
    if m.get("canal_id") is not None:
        slugs += [x["slug"] for x in depot.tous(
            con, "SELECT s.slug FROM message mm JOIN sujet s ON s.id=mm.sujet_id WHERE mm.canal_id=? "
                 "GROUP BY s.id ORDER BY MAX(mm.recu_le) DESC", (m["canal_id"],))]
    if m.get("auteur_personne_id") is not None:
        slugs += [x["slug"] for x in depot.tous(
            con, "SELECT s.slug FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id WHERE ps.personne_id=? "
                 "AND ps.valide_au IS NULL ORDER BY ps.id", (m["auteur_personne_id"],))]
    return list(dict.fromkeys(slugs))[:4]


def _a_relance(con, m):
    """Whether a dated follow-up is already set for this message: its retry date, a declared follow-up, or its open
    case with a deadline."""
    if m.get("echeance_relance"):
        return True
    if services_suite.courante(con, m["id"]):
        return True
    did = m.get("dossier_id")
    if did is not None:
        d = depot.un(con, "SELECT etat, echeance FROM dossier WHERE id=?", (did,))
        if d and d["etat"] in DOSSIERS_OUVERTS and d["echeance"]:
            return True
    return False


def _lignes_personnes(con, ids, debut, *, exclure_non_qualifies=False, bruts=()):
    """(unqualified lines, durable-fact lines) for these resolved people ids, in first-seen order."""
    non_qualifies, durables = [], []
    for pid in dict.fromkeys(ids or ()):
        pe = _humain(con, pid)
        if pe is None:
            continue
        if not exclure_non_qualifies and not _qualifiee(con, pe):
            non_qualifies.append(pur.ligne_non_qualifiee(pe["id"], pe["nom"], pe["slug"]))
        if _sans_fait_recente(con, pe["id"], debut):
            durables.append(pur.ligne_fait_durable(pe["id"], pe["nom"], pe["slug"]))
    if not exclure_non_qualifies:
        for adresse in dict.fromkeys(a or "" for a in bruts or ()):
            adresse = adresse.strip()
            if adresse:
                non_qualifies.append(pur.ligne_non_qualifiee_brute(adresse))
    return non_qualifies, durables


def _bloc(con, *, ids_personnes=(), bruts=(), debut=None, messages=(), canal=None,
          preflight=None, avec_relance=False, exclure_non_qualifies=False):
    """The `memory_prompts` block from measured readings, or None. `messages`: rows of the exchange (with their
    channel type under `canal_type` when it differs from `canal`)."""
    non_qualifies, durables = _lignes_personnes(
        con, ids_personnes, debut, exclure_non_qualifies=exclure_non_qualifies, bruts=bruts)
    sans_sujet = []
    for m in messages:
        type_canal = m.get("canal_type") or _valeur(canal, "type")
        if m.get("sujet_id") is not None or m.get("emetteur") not in (None, "autrui") \
                or m.get("statut") in ("ignore", "clos") or type_canal == "notes":
            continue
        sans_sujet.append(pur.ligne_sujet_manquant(m["id"], _sujets_connus(con, m)))
    if not messages and preflight is not None and _valeur(preflight, "sujet_id") is None \
            and _valeur(canal, "type") != "notes":
        sans_sujet.append(pur.ligne_sujet_preflight())
    relances = []
    if avec_relance:
        for m in messages:
            if m.get("statut") in STATUTS_ATTENTE and not _a_relance(con, m):
                relances.append(pur.ligne_relance(m["id"], i18n.nom_en("values", m["statut"])))
    return pur.assembler(unqualified_people=non_qualifies, durable_facts=durables,
                         unlinked_topic=sans_sujet, dated_follow_up=relances)


def _avec_bloc(bloc):
    return {"memory_prompts": bloc} if bloc else {}


def pour_reveil(con, ctx, reveil_id, *, suite, statut_messages=None, a_sec=False):
    """The trailing block of `wakeup close`, or {} when there is nothing to prompt. Nothing is prompted for a
    dry run, a close that brings nothing, or a close that ignores the messages."""
    if con is None or a_sec or statut_messages in ("ignore", "ignored") or suite in ("rien", "nothing"):
        return {}
    lignes = depot.tous(
        con, "SELECT m.*, c.type AS canal_type FROM reveil_message rm JOIN message m ON m.id=rm.message_id "
             "JOIN canal c ON c.id=m.canal_id WHERE rm.reveil_id=? ORDER BY m.recu_le, m.id", (reveil_id,))
    if not lignes:
        return {}
    debut = min((m["recu_le"] for m in lignes if m.get("recu_le")), default=None)
    ids = [m["auteur_personne_id"] for m in lignes if m.get("auteur_personne_id") is not None]
    return _avec_bloc(_bloc(con, ids_personnes=ids, debut=debut, messages=lignes,
                            avec_relance=suite in ("agi", "acted")))


def pour_envoi(con, ctx, *, canal, message=None, preflight=None, destinataires_ids=(), destinataires_bruts=(),
               simule=False, exclure_non_qualifies=False):
    """The trailing block of a real send (`send`, first chat message, `mail create|reply|forward`), or {}.
    A simulation and the owner's notes chat prompt nothing."""
    if con is None or simule or canal is None or _valeur(canal, "type") == "notes":
        return {}
    frais = _en_dict(message)
    if frais is not None and frais.get("id") is not None:
        frais = depot.un(con, "SELECT * FROM message WHERE id=?", (frais["id"],)) or frais
    ids = list(destinataires_ids or ())
    if frais is not None and frais.get("auteur_personne_id") is not None:
        ids.append(frais["auteur_personne_id"])
    if frais is not None and frais.get("recu_le"):
        debut = frais["recu_le"]
    elif preflight is not None and _valeur(preflight, "cree_le"):
        debut = _valeur(preflight, "cree_le")
    else:
        debut = ctx.maintenant() if ctx is not None else None
    messages = [dict(frais, canal_type=_valeur(canal, "type"))] if frais is not None else []
    return _avec_bloc(_bloc(
        con, ids_personnes=ids, bruts=destinataires_bruts, debut=debut, messages=messages, canal=canal,
        preflight=preflight, avec_relance=frais is not None, exclure_non_qualifies=exclure_non_qualifies))
