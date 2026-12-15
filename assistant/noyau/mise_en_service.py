"""Onboarding state derived from measured fill (visum#342) — pure.

A source (an account, or a legacy connector without an account row) is *in onboarding* while it is
fresh — commissioned within `FENETRE_JOURS` of the injected `maintenant` — and measured work from its
commissioning remains: it was never collected, contacts discovered from it are still unqualified, or
groups of it still have no follow-up decision. Nothing is stored: the commissioning date handed in here
is the earliest measured existence of the source (first pass, account creation, or first channel — see
the read service), and the counts are measured there too. Once the work is done — or the window has
passed, after which the standing debt surfaces (first contacts, undecided groups) remain visible where
they already live — the prompt disappears on its own. An already populated and qualified source never
matches: its commissioning is old and nothing remains to qualify.

Pure: no I/O, no database, no clock (`maintenant` is injected), no heuristic — counts and dates only.
"""
from .. import i18n
from . import temps

FENETRE_JOURS = 30            # a commissioning nudge window; permanent debt stays on its own surfaces
ETAT = "en_mise_en_service"


def systeme_depuis_etiquette(etiquette):
    """Base system of a `passe.connecteur` label: the Teams/Notes passes are labelled `systeme:teams`
    (`collecte.etiquette_passe`), every other pass carries the bare system name."""
    return (etiquette or "").split(":")[0] or None


def age_jours(commissionnement_le, maintenant):
    """Whole days from the commissioning instant to `maintenant` (injected); None when unmeasured.
    A commissioning in the future (clock skew) reads as a negative age, which is fresh, never an error."""
    if not commissionnement_le or not maintenant:
        return None
    return (temps.analyser(maintenant) - temps.analyser(commissionnement_le)).days


def source_en_attente(source, maintenant, fenetre=FENETRE_JOURS):
    """True when this measured source is freshly commissioned and commissioning work remains on it."""
    age = age_jours(source.get("mis_en_service_le"), maintenant)
    if age is None or age > fenetre:
        return False
    if not source.get("passes"):
        return True                       # configured, but no collection pass has run yet
    return bool(source.get("personnes_a_qualifier") or source.get("groupes_a_decider"))


def _lignes_source(source, age):
    le = (source.get("mis_en_service_le") or "")[:10]
    compte, connecteur = source.get("compte"), source.get("connecteur")
    lignes = []
    if not source.get("passes"):
        lignes.append(i18n.t("msg.mise_en_service.entete_sans_collecte", compte=compte, connecteur=connecteur,
                             le=le, age=max(age or 0, 0)))
        return lignes
    lignes.append(i18n.t("msg.mise_en_service.entete", compte=compte, connecteur=connecteur, le=le,
                         age=max(age or 0, 0), messages=source.get("messages") or 0,
                         historique=source.get("historique_initial") or 0))
    if source.get("messages"):
        lignes.append(i18n.t("msg.mise_en_service.etape_historique", prog=i18n.prog()))
    if source.get("personnes_a_qualifier"):
        lignes.append(i18n.t("msg.mise_en_service.etape_qualifier", prog=i18n.prog(),
                             n=source["personnes_a_qualifier"]))
    if source.get("groupes_a_decider"):
        lignes.append(i18n.t("msg.mise_en_service.etape_groupes", prog=i18n.prog(),
                             n=source["groupes_a_decider"]))
    return lignes


def evaluer(sources, maintenant, vierge_le=None, fenetre=FENETRE_JOURS):
    """The onboarding block from measured sources, or None when nothing is pending (zero noise).

    `sources`: per-source measured dicts from the read service (`compte`, `connecteur`,
    `mis_en_service_le`, `passes`, `messages`, `historique_initial`, `personnes`,
    `personnes_a_qualifier`, `groupes_a_decider`). `vierge_le`: the measured creation date of a database
    where nothing was ever collected (no account, pass, channel or message), else None."""
    en_attente = []
    for s in sources or ():
        if source_en_attente(s, maintenant, fenetre):
            age = age_jours(s.get("mis_en_service_le"), maintenant)
            en_attente.append(dict(s, age_jours=max(age or 0, 0)))
    vierge = False
    if not en_attente and vierge_le:
        age = age_jours(vierge_le, maintenant)
        vierge = age is not None and age <= fenetre
    if not en_attente and not vierge:
        return None
    lignes = []
    for s in en_attente:
        lignes += _lignes_source(s, s.get("age_jours"))
    if vierge:
        lignes = [i18n.t("msg.mise_en_service.vierge_entete"),
                  i18n.t("msg.mise_en_service.vierge_etape", prog=i18n.prog())]
    return {"etat": ETAT, "vierge": vierge, "sources": en_attente, "lignes": lignes}
