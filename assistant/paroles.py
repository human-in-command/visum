"""Owner consent (`--approval`): every owner-authorized write cites the owner's approval.

`exiger(con, ctx, reference)` is the single gate across all services. What it does depends on `[approval] verify`:
- `none` (default): the approval is DECLARED by the agent. Any non-empty text (« thread 12 msg 34 »,
  « oral, 07/12 ») is recorded as given, one `parole` row per declaration, and NOT verified: `source='declaree'`,
  `statut_verif='non_verifiee'`, `citation=<text>`, `canal_fil=-1`, `canal_msg=<sequence>`. Visum then guards
  against mistakes (sealed text, recipients, thread that moved, single send), not against a malicious agent.
- `notes`: verified in the owner's self-notes chat (`notes <id>`), locally against SQLite, stored with
  `canal_fil=0`, `canal_msg=<message.id>`, `source='notes'`, `ref_externe=<external_ref>`. Thread references are
  refused.
- `bridge`: `notes <id>` as above; with `[notification] mode = bridge`, also `fil N msg M` / `thread N msg M` /
  `channel N msg M` / `N/M`, verified via `pont.read(conf, channel, message_id)` against `[bridge] owner_author`
  and cached in `parole`.
Whether a stored approval authorizes a write is `regles.parole_acceptee(parole, verification)`: verified, or
declared while `verify = none`.
"""
import inspect
from typing import NamedTuple

from . import config, i18n, notification, pont
from .erreurs import ErreurExterne, ErreurUsage, Refus
from .noyau import depot, regles, temps

SEUIL_ID_GRAPH = 10         # `notes N`: >= 10 digits = external message id; else local `message.id`

VERIFICATIONS = ("none", "notes", "bridge")     # `[approval] verify`; `none` = declared approval (default)
DECLAREE = regles.SOURCE_DECLAREE               # `parole.source` of a declared approval
FIL_DECLAREE = -1                               # `parole.canal_fil` of a declared approval (bound to no thread)

# one statement, so two concurrent declarations never get the same `canal_msg`
SQL_DECLARER = ("INSERT INTO parole (canal_fil, canal_msg, citation, statut_verif, source) "
                "SELECT ?, COALESCE(MAX(canal_msg), 0) + 1, ?, 'non_verifiee', ? FROM parole WHERE canal_fil=?")


def verification(conf):
    """`[approval] verify`: `none` (default, declared approval) | `notes` | `bridge`. Unknown value: ErreurUsage."""
    v = (conf.get("approval", "verify", fallback="none") or "none").strip().lower()
    if v not in VERIFICATIONS:
        raise ErreurUsage(i18n.t("erreur.approval.verify_inconnu", valeur=v, valeurs=" | ".join(VERIFICATIONS)),
                          code="config_invalide")
    return v


def donnee(reference):
    """True when `--approval` was given, even empty or blank (pure). Given, it goes through the gate, which refuses an
    empty one once (`parole_absente`); only an absent `--approval` (None) means « no approval »."""
    return reference is not None


def est_declaree(parole):
    """True for an approval declared by the agent, recorded without verification (pure)."""
    return bool(parole) and parole.get("source") == DECLAREE


def ligne_declaree(reference):
    """The `parole` row a declared approval would get, without its `id` (pure): the text as given, not verified.
    Empty text: Refus `parole_absente`."""
    texte = "" if reference is None else str(reference)
    if not texte.strip():
        raise Refus("parole_absente", i18n.t("refus.parole.absente_declaree"), i18n.t("regle.parole_titulaire"))
    return {"id": None, "canal_fil": FIL_DECLAREE, "canal_msg": None, "citation": texte,
            "statut_verif": "non_verifiee", "source": DECLAREE}


def declarer(con, reference):
    """Record a declared approval (`[approval] verify = none`): the text as given, not verified; empty text: Refus.
    Returns the new `parole.id`. Each declaration is its own row, dated by `cree_le`."""
    texte = ligne_declaree(reference)["citation"]
    return con.execute(SQL_DECLARER, (FIL_DECLAREE, texte, DECLAREE, FIL_DECLAREE)).lastrowid


_REFUS_PAR_STATUT = {
    "introuvable": ("parole_non_verifiee", "refus.parole.introuvable"),
    "auteur_faux": ("auteur_faux", "refus.parole.auteur_faux"),
}


def refus_pour(statut, auteur=None, auteur_attendu=None):
    """(code, reason) for a non-verified consent status; None if verified. Pure."""
    if statut == "verifiee":
        return None
    if statut == "auteur_faux":
        return "auteur_faux", i18n.t("refus.parole.auteur_faux_detail",
                                     auteur=auteur or "?", attendu=auteur_attendu or "?")
    code, cle = _REFUS_PAR_STATUT.get(statut, ("parole_non_verifiee", "refus.parole.non_verifiee"))
    return code, i18n.t(cle)


def est_notes(parole):
    """True for a consent row coming from the owner's self-notes chat (pure)."""
    return bool(parole) and parole.get("source") == "notes"


def sans_fil(parole):
    """True for a consent row bound to no bridge thread: a local channel such as `notes`, or a declared approval
    (pure)."""
    return bool(parole) and (parole.get("source") in CANAUX_PAROLE or est_declaree(parole))


def libelle(parole):
    """Human-readable consent reference: `fil N msg M` (French) / `thread N msg M` (English), both parsed back by
    `lire_reference`, `<channel> <external_id>`, or `declared: <text as given>` (pure)."""
    if not parole:
        return None
    if est_declaree(parole):
        return i18n.t("paroles.libelle_declaree", texte=parole.get("citation") or "")
    if sans_fil(parole):
        return "%s %s" % (parole["source"], parole.get("ref_externe") or parole["canal_msg"])
    mot = "fil" if i18n.langue() == "fr" else "thread"
    return "%s %s msg %s" % (mot, parole["canal_fil"], parole["canal_msg"])


AUTEURS_AFFICHES = {"titulaire (notes)": "label.auteur.titulaire_notes", "titulaire": "label.auteur.titulaire"}


def auteur_affiche(auteur):
    """Stored author label of a consent row (`titulaire (notes)`) as shown to the reader (pure)."""
    cle = AUTEURS_AFFICHES.get(auteur)
    return i18n.t(cle) if cle else auteur


def pour_affichage(parole):
    """Copy of a consent row with its author label readable in the active language (pure)."""
    if not parole or "auteur" not in parole:
        return parole
    return dict(parole, auteur=auteur_affiche(parole["auteur"]))


def lire_reference(reference):
    """`fil 10 msg 42` / `thread 10 msg 42` / `10/42` -> (fil, msg); `notes 42` -> ("notes", "42"); else Refus."""
    if reference is None or not str(reference).strip():
        raise Refus("parole_absente", i18n.t("refus.parole.absente"), i18n.t("regle.parole_titulaire"))
    for canal in CANAUX_PAROLE.values():
        ref = canal.analyser(str(reference)) if canal.analyser else None
        if ref is not None:
            return canal.nom, ref
    ref = regles.analyser_reference_parole(str(reference))
    if ref is None:
        raise Refus("parole_absente", i18n.t("refus.parole.illisible", ref=reference),
                    i18n.t("regle.parole_titulaire"))
    return ref


def refuser_fil_sans_pont(conf, reference):
    """Without an active bridge (`[notification] mode != bridge`), thread/channel references are refused."""
    m = notification.mode(conf)
    if m != "bridge":
        raise Refus("parole_hors_mode",
                    i18n.t("refus.parole.hors_mode", ref=str(reference).strip(), mode=m),
                    i18n.t("regle.parole_titulaire"))


def controler(con, ctx, fil, msg, lanceur=None, stocker=True):
    """Verify a bridge consent (unless already cached as `verifiee`), store and return the `parole` row.
    `stocker=False` (dry run): the same verification (the bridge is read), nothing written; the row returned keeps the
    `id` of a row already stored, None otherwise."""
    existante = depot.un(con, "SELECT * FROM parole WHERE canal_fil=? AND canal_msg=?", (fil, msg))
    if existante and existante["statut_verif"] == "verifiee":
        return existante
    conf = ctx.conf
    auteur_attendu = config.exiger(conf, "bridge", "owner_author")
    try:
        message = pont.read(conf, fil, msg, lanceur=lanceur)
    except ErreurExterne as e:
        if "refus" in str(e).lower() or "denied" in str(e).lower():
            raise Refus("parole_non_verifiable",
                        i18n.t("refus.parole.pont_refus", fil=fil, detail=str(e).strip()[:200]),
                        i18n.t("regle.parole_titulaire"))
        raise
    v = regles.verifier_parole(message, fil, auteur_attendu)
    maintenant = ctx.maintenant()
    valeurs = {"auteur": v["auteur"], "dite_le": v["dite_le"], "citation": v["citation"],
               "statut_verif": v["statut"], "verifiee_le": maintenant}
    if not stocker:
        return dict(existante or {"id": None, "source": "bridge"}, canal_fil=fil, canal_msg=msg, **valeurs)
    if existante:
        con.execute("UPDATE parole SET auteur=?, dite_le=?, citation=?, statut_verif=?, verifiee_le=? WHERE id=?",
                    (valeurs["auteur"], valeurs["dite_le"], valeurs["citation"], valeurs["statut_verif"],
                     valeurs["verifiee_le"], existante["id"]))
        pid = existante["id"]
    else:
        pid = depot.inserer(con, "parole", dict(valeurs, canal_fil=fil, canal_msg=msg, source="bridge"))
    return depot.un(con, "SELECT * FROM parole WHERE id=?", (pid,))


def controler_notes(con, ctx, ref, stocker=True):
    """Verify a consent from the owner's self-notes chat locally in SQLite (no external bridge).
    `stocker=False` (dry run): the same verification, nothing written (`id` None unless already stored)."""
    ref = str(ref)
    message = None
    if len(ref) >= SEUIL_ID_GRAPH:
        message = depot.un(con, "SELECT * FROM message WHERE ref_message=?", (ref,))
    if message is None and len(ref) < SEUIL_ID_GRAPH:
        message = depot.un(con, "SELECT * FROM message WHERE id=?", (int(ref),))
    canal = depot.un(con, "SELECT type FROM canal WHERE id=?", (message["canal_id"],)) if message else None
    envoye = bool(message and message.get("ref_message") and depot.un(
        con, "SELECT 1 AS x FROM envoi WHERE ref_message=?", (message["ref_message"],)))
    v = regles.verifier_parole_notes(message, canal and canal["type"], envoye)
    if v["statut"] != "verifiee":
        raise Refus("parole_non_verifiee" if v["statut"] == "introuvable" else "auteur_faux",
                    i18n.t("refus.parole.notes_refusee", ref=ref, raison=v["raison"]), i18n.t("regle.parole_notes"))
    existante = depot.un(con, "SELECT * FROM parole WHERE canal_fil=0 AND canal_msg=?", (message["id"],))
    if existante and existante["statut_verif"] == "verifiee" and existante.get("source") == "notes":
        return existante
    valeurs = {"auteur": "titulaire (notes)", "dite_le": v["dite_le"], "citation": v["citation"],
               "statut_verif": "verifiee", "verifiee_le": ctx.maintenant(), "source": "notes",
               "ref_externe": message["ref_message"]}
    if not stocker:
        return dict(valeurs, id=None, canal_fil=0, canal_msg=message["id"])
    pid = depot.inserer(con, "parole", dict(valeurs, canal_fil=0, canal_msg=message["id"]))
    return depot.un(con, "SELECT * FROM parole WHERE id=?", (pid,))


# ---------------------------------------------------------------- consent channels
# `bridge` is the external control channel (`fil N msg M` / `thread N msg M`). Any registered local consent
# channel designates an owner message already in SQLite (`canal_fil=0`, `canal_msg=message.id`, `source=name`).

class CanalParole(NamedTuple):
    nom: str
    controler: object          # (con, ctx, reference, stocker=True) -> verified `parole` row, or Refus
    analyser: object = None    # (text) -> reference | None; None uses `regles.analyser_reference_parole`


CANAUX_PAROLE = {}


def _accepte_stocker(fonction):
    try:
        params = inspect.signature(fonction).parameters
    except (TypeError, ValueError):
        return False
    return "stocker" in params or any(p.kind is inspect.Parameter.VAR_KEYWORD for p in params.values())


def enregistrer_canal_parole(nom, controler, analyser=None):
    """Register a local consent channel. `controler(con, ctx, reference, stocker=True)` verifies and returns the
    `parole` row; with `stocker=False` (dry run) it writes nothing. A controller without `stocker` still works for
    real writes, and refuses a dry run rather than write during it."""
    if nom == "bridge":
        raise ValueError("`bridge` is the default external control channel and cannot be overridden")
    if not _accepte_stocker(controler):
        sans_stocker = controler

        def controler(con, ctx, reference, stocker=True):
            if not stocker:
                raise ErreurUsage(i18n.t("erreur.approval.canal_sans_simulation", canal=nom))
            return sans_stocker(con, ctx, reference)
    CANAUX_PAROLE[nom] = CanalParole(nom, controler, analyser)


def retirer_canal_parole(nom):
    if nom != "notes":
        CANAUX_PAROLE.pop(nom, None)


enregistrer_canal_parole("notes", controler_notes)


def exiger(con, ctx, reference, verifier=True, lanceur=None):
    """Return the `parole.id` of the owner's approval backing a write, or raise Refus.
    `[approval] verify = none` (default): declared, recorded as given, not verified (`declarer`).
    `notes` / `bridge`: verified (`exiger_verifiee`)."""
    v = verification(ctx.conf)
    if v == "none":
        return declarer(con, reference)
    return exiger_verifiee(con, ctx, reference, verifier=verifier, lanceur=lanceur, fil_permis=v == "bridge")


def exiger_ligne(con, ctx, reference, simuler=False, lanceur=None):
    """The `parole` row of the owner's approval backing a write, or Refus: `exiger`, then the row.
    `simuler` (`--dry-run`): the same checks in both modes, NOTHING written. A declared approval is not recorded; a
    verified one is checked (the bridge may be read) but neither cached nor updated. The row returned then has
    `id` None, unless it was already stored."""
    if not simuler:
        return depot.un(con, "SELECT * FROM parole WHERE id=?", (exiger(con, ctx, reference, lanceur=lanceur),))
    v = verification(ctx.conf)
    if v == "none":
        return ligne_declaree(reference)
    return _ligne_verifiee(con, ctx, reference, lanceur=lanceur, fil_permis=v == "bridge", stocker=False)


def exiger_verifiee(con, ctx, reference, verifier=True, lanceur=None, fil_permis=True):
    """Return a verified `parole.id` (`notes <id>`, or a bridge thread reference), or raise Refus.
    `fil_permis=False` (`[approval] verify = notes`): thread references are refused, only local channels count.
    `approval verify` calls it directly: an explicit bridge verification, whatever `[approval] verify` says."""
    return _ligne_verifiee(con, ctx, reference, verifier=verifier, lanceur=lanceur, fil_permis=fil_permis)["id"]


def _ligne_verifiee(con, ctx, reference, verifier=True, lanceur=None, fil_permis=True, stocker=True):
    fil, msg = lire_reference(reference)
    if fil in CANAUX_PAROLE:
        return CANAUX_PAROLE[fil].controler(con, ctx, msg, stocker=stocker)
    if not fil_permis:
        raise Refus("parole_hors_mode", i18n.t("refus.parole.hors_mode_notes", ref=str(reference).strip()),
                    i18n.t("regle.parole_titulaire"))
    refuser_fil_sans_pont(ctx.conf, reference)
    if not verifier:
        existante = depot.un(con, "SELECT * FROM parole WHERE canal_fil=? AND canal_msg=?", (fil, msg))
        if existante or not stocker:
            return existante or {"id": None, "canal_fil": fil, "canal_msg": msg, "source": "bridge",
                                 "statut_verif": "non_verifiee"}
        pid = depot.inserer(con, "parole", {"canal_fil": fil, "canal_msg": msg, "source": "bridge",
                                            "statut_verif": "non_verifiee"})
        return depot.un(con, "SELECT * FROM parole WHERE id=?", (pid,))
    fil_titulaire = config.exiger(ctx.conf, "bridge", "owner_channel")
    if str(fil) != str(fil_titulaire):
        ctx.avertir(i18n.t("warn.parole.hors_fil", fil=fil, fil_titulaire=fil_titulaire))
    ligne = controler(con, ctx, fil, msg, lanceur=lanceur, stocker=stocker)
    r = refus_pour(ligne["statut_verif"], ligne.get("auteur"), config.exiger(ctx.conf, "bridge", "owner_author"))
    if r:
        raise Refus(r[0], r[1], i18n.t("msg.paroles.rule_label", fil=fil, msg=msg))
    return ligne


def _notes_posterieure(parole, question_le):
    """True if the self-notes consent timestamp is strictly after the question timestamp (pure)."""
    if not question_le or not parole.get("dite_le"):
        return True
    return temps.analyser(parole["dite_le"]) > temps.analyser(question_le)


def refus_liaison_decision(parole, fil_titulaire, canal_msg_proposition, deja_utilisee, question_le=None):
    """Refusals (list) for a consent deciding a proposal (pure)."""
    refus = []
    regle = i18n.t("regle.parole_liaison")
    if canal_msg_proposition is not None and not est_declaree(parole):     # declared: no thread, no date to check
        if sans_fil(parole):
            if not _notes_posterieure(parole, question_le):
                refus.append({"code": "parole_anterieure", "regle": regle,
                              "raison": i18n.t("refus.parole.anterieure_notes",
                                               dite_le=parole.get("dite_le"), question_le=question_le)})
        elif str(parole["canal_fil"]) != str(fil_titulaire):
            refus.append({"code": "parole_hors_fil", "regle": regle,
                          "raison": i18n.t("refus.parole.hors_fil",
                                           fil=parole["canal_fil"], fil_titulaire=fil_titulaire)})
        elif int(parole["canal_msg"]) <= int(canal_msg_proposition):
            refus.append({"code": "parole_anterieure", "regle": regle,
                          "raison": i18n.t("refus.parole.anterieure_pont",
                                           msg=parole["canal_msg"], question=canal_msg_proposition)})
    if deja_utilisee:
        refus.append({"code": "parole_deja_utilisee", "regle": regle,
                      "raison": i18n.t("refus.parole.deja_utilisee")})
    return refus


def refus_liaison_surcharge(parole, fil_titulaire, deja_utilisee):
    """Refusals (list) for a consent authorizing a signature-mark override (pure)."""
    refus = []
    regle = i18n.t("regle.parole_surcharge")
    if not sans_fil(parole) and str(parole["canal_fil"]) != str(fil_titulaire):
        refus.append({"code": "parole_hors_fil", "regle": regle,
                      "raison": i18n.t("refus.parole.hors_fil_surcharge",
                                       fil=parole["canal_fil"], fil_titulaire=fil_titulaire)})
    if deja_utilisee:
        refus.append({"code": "parole_deja_utilisee", "regle": regle,
                      "raison": i18n.t("refus.parole.deja_utilisee_surcharge")})
    return refus
