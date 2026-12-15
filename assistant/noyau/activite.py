"""Cross-channel and same-topic freshness check (visum#333): PURE rules (no DB, no network, no clock).

Strict certain-fact matching only (`docs/guides/VISION.md` principle 4):
- Same person across other channels: strict `person_id` match (authored by or addressed to target `person_id`(s)
  on channels other than the current conversation). Never fuzzy display-name, email-string, or subject matching.
- Same topic across all channels: strict `sujet_id` match (including exchanges with other participants) on any
  messaging/mail channel.
- Collection freshness: warns visibly when the latest finished collection pass for a source is older than the
  threshold, and NEVER blocks sending.
"""
from datetime import timedelta

from .. import i18n
from . import echanges as ech, emetteur as em, recherche as rch, temps

FENETRE_RECENTE_JOURS = 7
SEUIL_FRAICHEUR_MIN = 60
MAX_APERCU = 5
MAX_EXTRAIT = 160
CANAUX_EXCLUS = ("notes", "agenda")

RAISON_PERSONNE = "same_person"
RAISON_SUJET = "same_topic"


def depuis_fenetre_recente(maintenant_iso, jours=FENETRE_RECENTE_JOURS):
    """Lookback timestamp (UTC ISO) when there is no reference message (new mail, new chat, empty channel)."""
    return temps.vers_utc_iso(temps.analyser(maintenant_iso) - timedelta(days=jours))


def cle_suivi(message):
    """Stable identifier for `preflight.messages_vus`: remote `ref_message` when present, else `msg:<id>`."""
    ref = message.get("ref_message")
    if ref is not None and str(ref).strip():
        return str(ref)
    return "msg:%d" % int(message["id"])


def _ids_entiers(valeurs):
    sortie = set()
    for v in valeurs or ():
        if v is None or isinstance(v, bool):
            continue
        try:
            sortie.add(int(v))
        except (TypeError, ValueError):
            continue
    return sortie


def correspondances(message, personne_ids=(), sujet_ids=(), canal_id=None, titulaire_ids=()):
    """Deterministic match reasons for a candidate message: subset of `['same_person', 'same_topic']`.

    Never matches on display names, raw email addresses, or subject resemblance. Notes and agenda channels are
    always excluded.
    """
    if not isinstance(message, dict) or message.get("canal_type") in CANAUX_EXCLUS:
        return []
    titulaires = _ids_entiers(titulaire_ids)
    pids = _ids_entiers(personne_ids) - titulaires
    sids = _ids_entiers(sujet_ids)
    raisons = []

    msg_canal = message.get("canal_id")
    autre_canal = (canal_id is None) or (msg_canal is None) or (int(msg_canal) != int(canal_id))
    if pids and autre_canal:
        auteur_pid = message.get("auteur_personne_id")
        auteur_ok = auteur_pid is not None and not isinstance(auteur_pid, bool) and int(auteur_pid) in pids
        dest_ok = bool(_ids_entiers(message.get("destinataire_personne_ids")) & pids)
        membre_1a1_ok = (
            message.get("canal_type") == "chat_1a1"
            and bool(_ids_entiers(message.get("chat_1a1_membre_ids")) & pids)
        )
        if auteur_ok or dest_ok or membre_1a1_ok:
            raisons.append(RAISON_PERSONNE)

    msg_sid = message.get("sujet_id")
    if sids and msg_sid is not None and not isinstance(msg_sid, bool) and int(msg_sid) in sids:
        raisons.append(RAISON_SUJET)

    return raisons


def selectionner_activite(candidats, *, personne_ids=(), sujet_ids=(), canal_id=None, depuis_iso=None,
                          exclure_message_ids=(), titulaire_ids=(), mode="apercu", max_id_ouverture=None, vus=()):
    """Select matching cross-channel / same-topic messages (pure).

    - `mode="apercu"` (`preflight open`, `propose`): messages with `recu_le > depuis_iso`, sorted newest first.
    - `mode="post_preflight"` (`controle_bouge`): unseen messages arrived after pre-flight opening
      (`recu_le > depuis_iso`, or `id > max_id_ouverture` when snapshot id is known, else `cree_le > depuis_iso`),
      sorted chronologically (oldest to newest).
    """
    exclus = _ids_entiers(exclure_message_ids)
    vus_set = {str(x) for x in (vus or ()) if x is not None}
    depuis = temps.analyser(depuis_iso) if depuis_iso else None
    retenus = {}

    for m in candidats or ():
        if not isinstance(m, dict):
            continue
        mid = m.get("id")
        if mid is None or isinstance(mid, bool) or m.get("canal_id") is None or not m.get("recu_le"):
            continue
        mid_int = int(mid)
        if mid_int in exclus or mid_int in retenus:
            continue
        cle = cle_suivi(m)
        ref = m.get("ref_message")
        if mode == "post_preflight" and (cle in vus_set or (ref is not None and str(ref) in vus_set)):
            continue
        raisons = correspondances(m, personne_ids=personne_ids, sujet_ids=sujet_ids,
                                  canal_id=canal_id, titulaire_ids=titulaire_ids)
        if not raisons:
            continue
        try:
            recu = temps.analyser(m["recu_le"])
        except ValueError:
            continue
        if mode == "apercu":
            if depuis is not None and recu <= depuis:
                continue
        else:
            apres_recu = (depuis is None) or (recu > depuis)
            if max_id_ouverture is not None:
                apres_base = mid_int > int(max_id_ouverture)
            else:
                cree_iso = m.get("cree_le")
                try:
                    apres_base = bool(cree_iso and depuis is not None and temps.analyser(cree_iso) > depuis)
                except ValueError:
                    apres_base = False
            if not (apres_recu or apres_base):
                continue
        entree = dict(m)
        entree["raisons"] = raisons
        entree["ref_message"] = cle
        retenus[mid_int] = entree

    liste = list(retenus.values())
    if mode == "apercu":
        liste.sort(key=lambda x: (temps.analyser(x["recu_le"]), int(x["id"])), reverse=True)
    else:
        liste.sort(key=lambda x: (temps.analyser(x["recu_le"]), int(x["id"])))
    return liste


def _canal_libelle(m):
    return m.get("canal_titre") or m.get("canal_ref") or ("#%s" % m["canal_id"])


def _commande_voir(mid):
    return "%s message show %d" % (i18n.prog(), int(mid))


def presenter_apercu(messages, quand_paris, limite=MAX_APERCU):
    """Concise cross-channel / same-topic block for `preflight open` and `propose` (None when empty)."""
    if not messages:
        return None
    total = len(messages)
    gardes = list(messages[:limite]) if limite and limite > 0 else list(messages)
    items = []
    for m in gardes:
        corps = m.get("corps_texte") or ""
        objet = (m.get("objet") or "").strip()
        if objet and not corps.lstrip().startswith(objet):
            corps = ("%s — %s" % (objet, corps)) if corps.strip() else objet
        extrait_txt = ech.extrait(rch.masquer_secrets(rch.lisible(corps)), MAX_EXTRAIT)[0]
        items.append({
            "id": int(m["id"]),
            "canal": _canal_libelle(m),
            "canal_id": int(m["canal_id"]),
            "canal_type": m.get("canal_type"),
            "quand_paris": quand_paris(m["recu_le"]),
            "auteur": em.auteur_affiche(m) or "?",
            "raisons": list(m.get("raisons") or ()),
            "commande": _commande_voir(m["id"]),
            "extrait": extrait_txt,
        })
    sortie = {"messages": items, "total": total}
    if total > len(items):
        sortie["reste"] = total - len(items)
    return sortie


def presenter_bouge(messages, quand_paris):
    """Full-text entries (secrets masked, bounded) for `controle_bouge` refusal and dry-run reporting."""
    sortie = []
    for m in messages or ():
        corps = m.get("corps_texte") or ""
        if m.get("objet") and not corps.startswith(m["objet"]):
            corps = "%s\n%s" % (i18n.t("msg.preflight.subject_line", objet=m["objet"]), corps)
        texte, tronque = ech.borner_texte(corps)
        sortie.append({
            "id": int(m["id"]),
            "ref_message": cle_suivi(m),
            "canal": _canal_libelle(m),
            "canal_id": int(m["canal_id"]),
            "canal_type": m.get("canal_type"),
            "quand_paris": quand_paris(m["recu_le"]),
            "auteur": em.auteur_affiche(m) or "?",
            "raisons": list(m.get("raisons") or ()),
            "commande": _commande_voir(m["id"]),
            "texte": texte,
            "tronque": tronque,
        })
    return sortie


def texte_alerte_activite(bloc):
    """Concise localized alert/warning summarizing surfaced cross-channel / same-topic messages."""
    msgs = (bloc or {}).get("messages") or []
    if not msgs:
        return ""
    exemples = "; ".join(
        "#%d (%s, %s: `%s`)" % (m["id"], m["canal"], "+".join(m["raisons"]), m["commande"])
        for m in msgs[:3]
    )
    return i18n.m("msg.activite.recent_found", n=bloc.get("total", len(msgs)), exemples=exemples)


def evaluer_fraicheur_collecte(passes_par_connecteur, maintenant_iso, quand_paris, seuil_min=SEUIL_FRAICHEUR_MIN):
    """Collection freshness warning (pure). Returns None when fresh or when no passes exist. Never blocks."""
    if not passes_par_connecteur or seuil_min is None or seuil_min <= 0:
        return None
    maintenant = temps.analyser(maintenant_iso)
    obsoletes = []
    for row in sorted(passes_par_connecteur, key=lambda r: str(r.get("connecteur") or "")):
        conn = row.get("connecteur")
        if not conn:
            continue
        fin = row.get("fin")
        if not fin:
            obsoletes.append({"connecteur": conn, "derniere_collecte_paris": None, "age_minutes": None})
            continue
        try:
            delta_s = (maintenant - temps.analyser(fin)).total_seconds()
        except ValueError:
            continue
        if delta_s > seuil_min * 60:
            obsoletes.append({
                "connecteur": conn,
                "derniere_collecte_paris": quand_paris(fin),
                "age_minutes": int(delta_s // 60),
            })
    if not obsoletes:
        return None
    details = []
    for s in obsoletes:
        if s["age_minutes"] is None:
            details.append(i18n.t("msg.activite.source_never_finished", source=s["connecteur"]))
        else:
            details.append(i18n.t("msg.activite.source_stale", source=s["connecteur"],
                                  age=s["age_minutes"], quand=s["derniere_collecte_paris"]))
    avertissement = i18n.m("msg.activite.collection_stale",
                           sources=", ".join(details), seuil=int(seuil_min))
    return {
        "seuil_minutes": int(seuil_min),
        "sources": obsoletes,
        "avertissement": avertissement,
    }
