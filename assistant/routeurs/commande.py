"""Routeur `commande` : un annuaire de projets externe, interrogé en ligne de commande (JSON sur la sortie standard).

Configuration (`[routage]`, aucun défaut propre à un outil) :
    routeur = commande                ou tout autre nom (le nom de l'outil, rendu dans les sorties)
    commande = outil qui-gere --json  exécutable + arguments (découpés comme un shell, jamais exécutés par un shell) ;
                                      la requête remplace un argument `{query}`, sinon elle est ajoutée à la fin
    commande_projets = outil projets --json
                                      facultatif : la liste des projets, pour les chemins, postes et agents des
                                      candidats, et pour `repo complete`
    delai_s = 15                      délai maximum de chaque appel, en secondes

Contrat de sortie (lu par `noyau/routage.py`) :
    qui gère :  {"results": [{"display_name", "repository_id", "title", "mission", "match_kind": "handles" |
                "referred" | "out_of_scope", "score", "machines": [{"machine", "online"}], "referred_by"}]}
    projets :   {"items": [{"id", "display_name", "sheet": {"title", "mission"},
                "presences": [{"machine", "path", "machine_online", "archived_at"}],
                "active_agents": [{"handle", "name", "agent_type", "machine"}]}]}
    (`name`, `kind`, `summary`, `projects`, `agents` sont acceptés comme synonymes.)

Toute erreur de l'outil (absent, code non nul, délai dépassé, JSON illisible) lève ErreurExterne : le service passe
alors au routeur de repli (`[routage] repli`, `base` par défaut) avec un avertissement. Lecture seule.
"""
import shlex
import subprocess

from .. import i18n
from ..erreurs import ErreurExterne, ErreurUsage
from ..noyau import routage

NOM = "commande"
SECTION = "routage"
DELAI_DEFAUT_S = 15
JOKER = "{query}"


def lanceur_reel(argv, delai):
    """Lance `argv` sans shell ; -> (code, stdout, stderr). ErreurExterne si l'outil manque ou dépasse le délai."""
    try:
        p = subprocess.run(argv, capture_output=True, text=True, timeout=delai, shell=False, stdin=subprocess.DEVNULL)
    except FileNotFoundError:
        raise ErreurExterne(i18n.t("msg.routage.command_not_found", commande=argv[0]))
    except subprocess.TimeoutExpired:
        raise ErreurExterne(i18n.t("msg.routage.command_timeout", commande=argv[0], delai=delai))
    except OSError as e:
        raise ErreurExterne(i18n.t("msg.routage.command_failed", commande=argv[0], detail=e))
    return p.returncode, p.stdout, p.stderr


def _reglage(conf, cle):
    return (conf.get(SECTION, cle, fallback="") or "").strip() if conf is not None and conf.has_section(SECTION) else ""


def argv_de(conf, cle):
    """Arguments du réglage `cle` (liste), ou None s'il est vide. ErreurUsage s'il est mal formé."""
    brut = _reglage(conf, cle)
    if not brut:
        return None
    try:
        argv = shlex.split(brut)
    except ValueError as e:
        raise ErreurUsage(i18n.t("msg.routage.bad_setting", section=SECTION, cle=cle, detail=e), code="config_invalide")
    return argv or None


def delai(conf):
    brut = _reglage(conf, "delai_s")
    if not brut:
        return DELAI_DEFAUT_S
    try:
        return max(1, int(brut))
    except ValueError:
        raise ErreurUsage(i18n.t("msg.routage.bad_setting", section=SECTION, cle="delai_s", detail=brut),
                          code="config_invalide")


def avec_requete(argv, requete):
    """La requête remplace `{query}` ; sans joker, elle est ajoutée à la fin (un seul argument)."""
    if JOKER in argv:
        return [requete if a == JOKER else a for a in argv]
    return list(argv) + [requete]


class Routeur:
    """Routeur `commande` nommé (`[routage] routeur`), configuré par `[routage] commande`, `commande_projets`,
    `delai_s`."""

    def __init__(self, nom, conf):
        self.NOM = nom or NOM
        self.conf = conf

    def _appeler(self, argv, env):
        run = env.get("lanceur") or lanceur_reel
        code, sortie, erreur = run(argv, delai(self.conf))
        if code != 0:
            detail = ((erreur or "").strip() or (sortie or "").strip())[:200] or "exit %s" % code
            raise ErreurExterne(i18n.t("msg.routage.command_failed", commande=argv[0], detail=detail))
        return sortie

    def _lire(self, argv, env, analyser):
        sortie = self._appeler(argv, env)
        try:
            return analyser(sortie)
        except ValueError as e:
            raise ErreurExterne(i18n.t("msg.routage.unreadable_output", commande=argv[0], detail=str(e)[:200]))

    def projets(self, env):
        """La liste des projets de l'annuaire, ou None si `commande_projets` n'est pas réglé."""
        argv = argv_de(self.conf, "commande_projets")
        if argv is None:
            return None
        return self._lire(argv, env, routage.analyser_projets)

    def qui_gere(self, demande, env):
        argv = argv_de(self.conf, "commande")
        if argv is None:
            raise ErreurExterne(i18n.t("msg.routage.missing_command", section=SECTION, routeur=self.NOM))
        requetes = routage.requetes(demande)
        if not requetes:
            raise ErreurExterne(i18n.t("msg.routage.nothing_to_ask", routeur=self.NOM))
        reponses = [(q, self._lire(avec_requete(argv, q), env, routage.analyser_qui_gere)) for q in requetes]
        projets = None
        try:
            projets = self.projets(env)
        except ErreurExterne as e:       # sans la liste des projets, les candidats restent valables, moins complets
            env["avertir"](i18n.t("msg.routage.projects_unavailable", routeur=self.NOM, detail=e))
        res = routage.candidats_externes(reponses, projets, self.NOM)
        for c in res["candidats"]:
            c["agent"] = routage.agent_principal(c.pop("agents"))
        res["non_qualifie"] = []
        res["requetes"] = requetes
        return res

    def inventaire(self, env):
        projets = self.projets(env)
        return None if projets is None else routage.postes_depuis_projets(projets)
