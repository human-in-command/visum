"""Erreurs métier de l'application et catalogue public de leurs codes.

Chaque échec d'une commande porte un code (`error.code` de l'enveloppe `--json`). Les codes ont une seule source, le
fichier déclaratif `locales/errors.json` (ADR 0002) : famille, code de sortie, message générique et remède (`fix`, la
commande à lancer quand il y en a une). Ce module le charge dans `FAMILLES` et `CATALOGUE`, et l'implémentation Go
embarque le même fichier (`embed.go`, à la racine du module). La référence publique `docs/reference/ERRORS.md` en est générée
(`python3 -m assistant.erreurs > docs/reference/ERRORS.md`) ; le test `tests/test_codes_erreur.py` parcourt le code source :
aucun code émis hors du catalogue, aucun code du catalogue jamais émis.

Le code interne reste en français (comme le reste du code) ; le code public est son nom anglais, le même que celui que
donne la table `values` de `locales/names.json`. Un code public ne se renomme jamais : un script appelant s'y fie.

Codes de sortie : 0 succès, 2 usage ou configuration, 3 refus d'un garde-fou, 4 système externe, 5 introuvable,
6 conflit ou état périmé, 7 authentification, 8 limite de débit. Un code Python non intercepté sort en 1 (défaut, sans
enveloppe).
"""
import json
from pathlib import Path
from typing import NamedTuple

CODE_SUCCES = 0
CODE_USAGE = 2
CODE_REFUS = 3
CODE_EXTERNE = 4
CODE_INTROUVABLE = 5
CODE_CONFLIT = 6
CODE_AUTH = 7
CODE_LIMITE = 8


class Famille(NamedTuple):
    public: str
    sortie: int
    sens: str


class Code(NamedTuple):
    interne: str        # code émis dans le code (français)
    public: str         # `error.code` (anglais, stable)
    famille: str        # clé de FAMILLES
    message: str        # message générique (anglais) ; le détail de l'appel est dans `reason`
    fix: str = ""       # remède ; une commande entre accents graves quand il y en a une


CHEMIN_CATALOGUE = Path(__file__).resolve().parent / "locales" / "errors.json"
SCHEMA_CATALOGUE = 1


def charger_catalogue(chemin=CHEMIN_CATALOGUE):
    """(FAMILLES, CATALOGUE) lus dans le catalogue déclaratif `errors.json`, dans l'ordre du fichier (pur : le fichier
    seul). Un code y désigne sa famille par son nom public ; `Code.famille` reste la clé interne de `FAMILLES`."""
    with open(chemin, encoding="utf-8") as f:
        doc = json.load(f)
    if doc.get("schema_version") != SCHEMA_CATALOGUE:
        raise ValueError("error catalogue: schema version %r, %d expected" % (doc.get("schema_version"), SCHEMA_CATALOGUE))
    familles = {fam["internal"]: Famille(fam["name"], fam["exit"], fam["meaning"]) for fam in doc["families"]}
    cles = {fam["name"]: fam["internal"] for fam in doc["families"]}
    catalogue = tuple(Code(c["internal"], c["code"], cles[c["family"]], c["message"], c["fix"]) for c in doc["codes"])
    return familles, catalogue


# famille interne -> (nom public, code de sortie, sens)
FAMILLES, CATALOGUE = charger_catalogue()
PAR_INTERNE = {c.interne: c for c in CATALOGUE}
PAR_PUBLIC = {c.public: c for c in CATALOGUE}
SEPARATEUR_SOUS_CODE = ":"       # « preflight_alerte_bloquante:mode_jamais » : le code, puis le sous-code


def scinder(code):
    """« code:sous_code » -> (code, sous_code) ; (code, None) sans sous-code (pur)."""
    code = code or "usage"
    base, sep, sous = code.partition(SEPARATEUR_SOUS_CODE)
    return base, (sous if sep else None)


def entree(code):
    """L'entrée du catalogue d'un code interne (sous-code compris) ; un code inconnu (défaut) vaut `usage`."""
    return PAR_INTERNE.get(scinder(code)[0]) or PAR_INTERNE["usage"]


def sortie(code):
    """Code de sortie de la CLI pour un code interne (pur)."""
    return FAMILLES[entree(code).famille].sortie


def bloc_erreur(code, raison, retry_after=None, fix=None):
    """`error` de l'enveloppe (clés et code publics, anglais) : code, exit, message, fix, reason, family ; subcode et
    retry_after quand ils sont connus (pur)."""
    base, sous = scinder(code)
    e = PAR_INTERNE.get(base)
    if e is None:                  # défaut : un code hors catalogue (le test l'interdit) garde son nom
        e = Code(base, base, PAR_INTERNE["usage"].famille, PAR_INTERNE["usage"].message, PAR_INTERNE["usage"].fix)
    bloc = {"code": e.public, "exit": FAMILLES[e.famille].sortie, "family": FAMILLES[e.famille].public,
            "message": e.message, "reason": raison, "fix": (fix if fix is not None else e.fix) or None}
    if sous:
        bloc["subcode"] = sous
    if retry_after is not None:
        bloc["retry_after"] = retry_after
    return bloc


class ErreurUsage(Exception):
    """Mauvais appel -> code `usage` (sortie 2) par défaut ; `code` : un code plus précis du catalogue (introuvable 5,
    conflit 6, configuration 2…)."""
    code_defaut = "usage"

    def __init__(self, *args, code=None):
        super().__init__(*args)
        self.code_erreur = code or type(self).code_defaut


class Refus(Exception):
    """Un garde-fou refuse -> code 3 (ou 6 pour un état périmé, selon le catalogue). `refus` peut porter plusieurs
    refus simultanés ; le premier fait le code de sortie."""

    def __init__(self, code, raison, regle=None, refus=None):
        super().__init__(raison)
        self.code, self.raison, self.regle = code, raison, regle
        self.refus = refus or [{"code": code, "raison": raison, "regle": regle}]


class ErreurExterne(Exception):
    """Un système externe (connecteur, pont de contrôle) a échoué -> code `externe` (sortie 4) par défaut. Un statut
    HTTP 401 donne `auth_requise` (7), 429 `limite_debit` (8, avec `retry_after` s'il est connu) ; `code` force un code
    du catalogue."""
    code_defaut = "externe"

    def __init__(self, *args, code=None, retry_after=None):
        super().__init__(*args)
        self._code_erreur, self.retry_after = code, retry_after

    @property
    def code_erreur(self):
        if self._code_erreur:
            return self._code_erreur
        statut = getattr(self, "statut", None)
        if statut == 401:
            return "auth_requise"
        if statut == 429:
            return "limite_debit"
        return type(self).code_defaut


def code_de(exc):
    """Code interne d'une erreur de l'application (Refus : le premier refus)."""
    if isinstance(exc, Refus):
        return exc.refus[0]["code"] if exc.refus else exc.code
    return getattr(exc, "code_erreur", None) or "usage"


# ====================================================================== référence publique (docs/reference/ERRORS.md)

def reference_markdown():
    """La référence publique des codes, en Markdown (pur) : `python3 -m assistant.erreurs > docs/reference/ERRORS.md`."""
    l = ["# Error codes", "",
         "<!-- Generated from `assistant/erreurs.py` (`python3 -m assistant.erreurs > docs/reference/ERRORS.md`): do not edit. -->",
         "",
         "Every failed command carries an error code. With `--json`, the envelope is:", "",
         "```json",
         '{"ok": false, "command": "send", "error": {"code": "preflight_expired", "exit": 6, "family": "conflict",',
         ' "message": "The pre-flight expired (20 minutes).", "reason": "pre-flight expired (…): open a new one",',
         ' "fix": "open a new pre-flight: …"}, "refusal": {…}, "refusals": […]}',
         "```", "",
         "- `code`: stable; a published code is never renamed. Some older codes keep their original internal name "
         "(`discussion_a_bouge`).",
         "- `exit`: the process exit code (table below).",
         "- `message`: what the code means (English, stable); `reason`: what happened in this call (in the "
         "configured language).",
         "- `fix`: what to do next, with the command to run when there is one (`null` when there is nothing to "
         "do but read `reason`).",
         "- `subcode`: the precise cause when a code has several (the blocking alert of "
         "`preflight_blocking_alert`).",
         "- `retry_after`: seconds to wait, for `rate_limited`, when the external system said so.",
         "- Owner approval: by default (`[approval] verify = none`) the approval is declared, recorded as given and not "
         "verified. The codes that check where it comes from (`approval_unverified`, `approval_unverifiable`, "
         "`approval_outside_mode`, `approval_outside_thread`, `approval_predates`, `wrong_author`, "
         "`mandate_approval_unverified`) belong to `verify = notes` or `bridge`.",
         "- Refusals also keep `refusal` (the first one) and `refusals` (all of them, each with `code`, `reason`, "
         "`rule`); the first refusal gives `error` and the exit code.",
         "", "## Exit codes", "", "| Exit | Family | Meaning |", "|---|---|---|",
         "| `0` | — | Success. |",
         "| `1` | — | Unexpected crash (a bug): no envelope, a Python traceback on stderr. Please report it. |"]
    for f in sorted(FAMILLES.values(), key=lambda f: f.sortie):
        l.append("| `%d` | `%s` | %s |" % (f.sortie, f.public, f.sens))
    l += ["", "## Codes", ""]
    for cle, f in sorted(FAMILLES.items(), key=lambda kv: kv[1].sortie):
        codes = sorted((c for c in CATALOGUE if c.famille == cle), key=lambda c: c.public)
        l += ["### `%s` — exit %d" % (f.public, f.sortie), "", "| Code | Meaning | Fix |", "|---|---|---|"]
        for c in codes:
            l.append("| `%s` | %s | %s |" % (c.public, c.message.replace("|", "\\|"),
                                           (c.fix or "—").replace("|", "\\|")))
        l.append("")
    return "\n".join(l)


if __name__ == "__main__":
    print(reference_markdown(), end="")
