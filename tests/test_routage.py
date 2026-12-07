"""Routage générique : croisement (routeur `base`), routeur `commande` (annuaire externe), registre, repli, plan de
remplissage. Purs : aucune base (une fausse connexion qui ne rend rien), aucun appel externe (lanceur injecté)."""
import configparser
import json
import unittest

from assistant import i18n, services_routage as sv
from assistant.cli import Contexte
from assistant.erreurs import ErreurExterne, ErreurUsage
from assistant.noyau import routage as r
from assistant.routeurs import base, commande, registre

SD = [
    {"sujet_id": 1, "slug": "incubateur", "libelle": "incubateur", "mots_cles": "incubateur, POC, onboarding",
     "depot_id": 10, "depot": "incubateur-demo", "chemin": "~/p/inc", "statut_routage": "qualifie", "rang": 1},
    {"sujet_id": 1, "slug": "incubateur", "libelle": "incubateur", "mots_cles": "incubateur, POC, onboarding",
     "depot_id": 11, "depot": "guichet-incubateur", "chemin": None, "statut_routage": "a_qualifier", "rang": 2},
    {"sujet_id": 2, "slug": "ci", "libelle": "CI", "mots_cles": "CI, build, buildkit",
     "depot_id": 12, "depot": "forge-locale", "chemin": "~/p/forge", "statut_routage": "qualifie", "rang": 1},
]
POSTES = [
    {"depot_id": 10, "poste": "portable", "ordre": 2, "chemin": "/n/inc", "coche_annuaire": 1,
     "nom_annuaire": "incubateur-demo", "outil": "claude-code", "source": "referentiel"},
    {"depot_id": 10, "poste": "serveur", "ordre": 1, "chemin": "/s/inc", "coche_annuaire": 1,
     "nom_annuaire": "incubateur-demo", "outil": "claude-code", "source": "referentiel"},
    {"depot_id": 12, "poste": "serveur", "ordre": 1, "chemin": "/s/forge", "coche_annuaire": 1,
     "nom_annuaire": "forge-locale", "outil": "claude-code", "source": "referentiel"},
]
AGENTS = [{"depot_id": 10, "role": "Agent incubateur", "adresse": "incubateur-demo-claude@serveur",
           "fil": None, "source": "observe"},
          {"depot_id": 12, "role": "Agent forge", "adresse": "forge-locale-claude@serveur", "source": "observe"}]

# Réponses au format du contrat de `routeurs/commande.py` (annuaire fictif).
QUI_GERE = {"topic": "forge", "results": [
    {"repository_id": 1, "display_name": "infra/forge-locale", "title": "Forge locale", "mission": "La forge.",
     "match_kind": "handles", "score": 146, "machines": [{"machine": "serveur", "online": False}],
     "referred_by": ["equipe/projet-demo"]},
    {"repository_id": 3, "display_name": "equipe/projet-demo", "match_kind": "referred", "score": 300,
     "machines": [{"machine": "serveur", "online": True}]},
    {"repository_id": 4, "display_name": "equipe/audit", "match_kind": "out_of_scope", "score": 10, "machines": []},
    {"repository_id": 5, "display_name": "equipe/petit", "match_kind": "handles", "score": 20, "machines": ["portable"]},
]}
PROJETS = {"count": 3, "items": [
    {"id": 1, "display_name": "infra/forge-locale", "sheet": {"title": "Forge locale", "mission": "La forge."},
     "presences": [{"machine": "serveur", "path": "/h/projects/infra/forge-locale", "machine_online": True,
                    "archived_at": None},
                   {"machine": "ancien", "path": "/old", "machine_online": False, "archived_at": "2026-01-01"}],
     "active_agents": [{"handle": "forge-locale-claude@serveur", "name": "forge-locale-claude",
                        "agent_type": "claude-code", "machine": "serveur"}]},
    {"id": 3, "display_name": "equipe/projet-demo", "presences": [
        {"machine": "serveur", "path": "/h/projects/equipe/projet-demo", "machine_online": True},
        {"machine": "portable", "path": "/n/projet-demo", "machine_online": False}], "active_agents": []},
    {"id": 6, "display_name": "equipe/assistant", "presences": [
        {"machine": "serveur", "path": "/h/projects/equipe/assistant", "machine_online": True}],
     "active_agents": [{"handle": "assistant-claude@serveur", "agent_type": "claude-code", "machine": "serveur"},
                       {"handle": "assistant-gemini@serveur", "agent_type": "gemini", "machine": "serveur"}]},
]}


def conf(**reglages):
    c = configparser.ConfigParser()
    if reglages:
        c["routage"] = reglages
    return c


class FauxCon:
    """Connexion qui ne rend aucune ligne et refuse toute écriture : prouve la lecture seule."""

    def __init__(self):
        self.sql = []

    def execute(self, sql, params=()):
        if sql.lstrip().split()[0].upper() in ("INSERT", "UPDATE", "DELETE", "BEGIN"):
            raise AssertionError("écriture interdite : %s" % sql[:40])
        self.sql.append(sql)
        return self

    def fetchall(self):
        return []

    def fetchone(self):
        return None


class Lanceur:
    """Lanceur injecté : rend les sorties prévues par premier argument après l'exécutable, note les appels."""

    def __init__(self, sorties):
        self.sorties, self.appels = sorties, []

    def __call__(self, argv, delai):
        self.appels.append((list(argv), delai))
        rep = self.sorties.get(argv[1])
        if isinstance(rep, Exception):
            raise rep
        if isinstance(rep, tuple):
            return rep
        return 0, json.dumps(rep), ""


class TestCroiser(unittest.TestCase):
    def test_sujet_exact_puis_rang_et_postes_ordonnes(self):
        c = r.croiser([], SD, POSTES, AGENTS, {"sujet_id": 1})
        self.assertEqual([x["depot"] for x in c], ["incubateur-demo", "guichet-incubateur"])
        self.assertGreater(c[0]["score"], c[1]["score"])
        self.assertEqual([p["poste"] for p in c[0]["postes"]], ["serveur", "portable"])
        self.assertEqual(c[0]["agents"][0]["adresse"], "incubateur-demo-claude@serveur")
        self.assertTrue(c[0]["qualifie"])
        self.assertEqual(c[0]["raison"], i18n.t("msg.routage.reason_exact_topic", sujet="incubateur", rang=1))

    def test_depot_sans_poste_est_rendu_a_qualifier(self):
        g = r.croiser([], SD, POSTES, AGENTS, {"sujet_id": 1})[1]
        self.assertFalse(g["qualifie"])
        self.assertTrue(g["mention"])
        self.assertEqual(g["postes"], [])
        self.assertIsNone(g["chemin"])         # rien d'inventé

    def test_mots_cles_dans_le_texte(self):
        c = r.croiser([], SD, POSTES, AGENTS, {"sujet_id": None, "texte": "Le build de l'image CI a échoué (buildkit)"})
        self.assertEqual(c[0]["depot"], "forge-locale")
        self.assertLess(c[0]["score"], r.SCORE_SUJET_EXACT)

    def test_mot_court_et_sous_chaine_ne_comptent_pas(self):
        self.assertEqual(r.croiser([], SD, POSTES, AGENTS, {"texte": "il a décidé d'en discuter"}), [])   # « ci »
        self.assertEqual(r.croiser([], SD, POSTES, AGENTS, {"texte": "incubateurs"}), [])                 # mot entier

    def test_sujet_de_la_personne_en_dernier(self):
        perso = [{"sujet_id": 2, "slug": "ci", "libelle": "CI"}]
        c = r.croiser(perso, SD, POSTES, AGENTS, {"sujet_id": 1})
        self.assertEqual(c[0]["depot"], "incubateur-demo")
        self.assertEqual(c[-1]["depot"], "forge-locale")

    def test_raisons_cumulees_augmentent_le_score(self):
        perso = [{"sujet_id": 1, "slug": "incubateur", "libelle": "incubateur"}]
        seul = r.croiser([], SD, POSTES, AGENTS, {"sujet_id": 1})[0]["score"]
        cumul = r.croiser(perso, SD, POSTES, AGENTS, {"sujet_id": 1})[0]
        self.assertEqual(cumul["score"], seul + 1)
        self.assertEqual(len(cumul["raisons"]), 2)

    def test_chemin_de_repli_depuis_le_poste(self):
        c = r.croiser([], [dict(SD[2], chemin=None)], POSTES, AGENTS, {"sujet_id": 2})
        self.assertEqual(c[0]["chemin"], "/s/forge")

    def test_aucun_candidat(self):
        self.assertEqual(r.croiser([], [], [], [], {"sujet_id": 5}), [])


class TestStatut(unittest.TestCase):
    def test_qualifie_exige_poste_avec_chemin_et_agent_fiables(self):
        p = [{"chemin": "/x", "source": "referentiel"}]
        a = [{"adresse": "x@serveur", "source": "observe"}]
        self.assertEqual(r.statut_calcule(p, a), "qualifie")            # sans annuaire : pas de nom d'annuaire exigé
        self.assertEqual(r.statut_calcule(p, []), "a_qualifier")
        self.assertEqual(r.statut_calcule([], a), "a_qualifier")
        self.assertEqual(r.statut_calcule([dict(p[0], chemin=None)], a), "a_qualifier")
        self.assertEqual(r.statut_calcule([dict(p[0], source="suppose")], a), "a_qualifier")

    def test_lacunes_et_pseudo_depot(self):
        self.assertEqual(r.lacunes({"nom": "x"}, [], []), [i18n.t("msg.routage.gap_no_machine"),
                                                          i18n.t("msg.routage.gap_no_agent")])
        self.assertEqual(r.lacunes({"nom": "sans repo (X)"}, [], []), [])
        self.assertTrue(r.est_pseudo("sans repo (X)"))

    def test_meme_depot_par_dernier_segment(self):
        self.assertTrue(r.meme_depot("equipe/projet_demo", "Projet-Demo"))
        self.assertFalse(r.meme_depot("equipe/projet", "projet-demo"))
        self.assertFalse(r.meme_depot(None, "x"))


class TestRequetes(unittest.TestCase):
    def test_ordre_de_precision(self):
        sujet = {"id": 1, "slug": "ci", "libelle": "Chaîne CI"}
        personne = {"slug": "p", "sujets": [{"slug": "a", "libelle": "A"}, {"slug": "b", "libelle": "A"},
                                            {"slug": "c", "libelle": None}, {"slug": "d", "libelle": "D"},
                                            {"slug": "e", "libelle": "E"}]}
        self.assertEqual(r.requetes({"texte_libre": "  reverse\n proxy ", "sujet": sujet}), ["reverse proxy"])
        self.assertEqual(r.requetes({"sujet": sujet, "message": {"objet": "x"}}), ["Chaîne CI"])
        self.assertEqual(r.requetes({"message": {"objet": "Build cassé"}, "texte": "Build cassé corps"}), ["Build cassé"])
        self.assertEqual(r.requetes({"message": {"objet": ""}, "texte": "corps seul"}), ["corps seul"])
        self.assertEqual(r.requetes({"personne": personne}), ["A", "c", "D"])     # sans doublon, au plus 3
        self.assertEqual(r.requetes({}), [])
        self.assertEqual(len(r.requetes({"texte_libre": "x" * 500})[0]), r.REQUETE_LONGUEUR_MAX)


class TestAnalyse(unittest.TestCase):
    def test_qui_gere(self):
        for entree in (json.dumps(QUI_GERE), QUI_GERE, QUI_GERE["results"]):
            res = r.analyser_qui_gere(entree)
            self.assertEqual([x["nom"] for x in res], ["infra/forge-locale", "equipe/projet-demo", "equipe/audit",
                                                       "equipe/petit"])
            self.assertEqual(res[0]["postes"], [{"poste": "serveur", "en_ligne": False}])
            self.assertEqual(res[3]["postes"], [{"poste": "portable", "en_ligne": None}])
            self.assertEqual(res[2]["correspondance"], "out_of_scope")

    def test_synonymes_et_valeurs_inconnues(self):
        res = r.analyser_qui_gere([{"name": "x", "kind": "bizarre", "summary": "s", "score": "fort"}, {"score": 3}, 7])
        self.assertEqual(res, [{"nom": "x", "id": None, "titre": None, "mission": "s", "correspondance": "handles",
                                "score": 0, "postes": [], "cite_par": []}])

    def test_sortie_illisible(self):
        for mauvaise in ("", "{pas du json", "{\"autre\": 1}", "42"):
            with self.assertRaises(ValueError):
                r.analyser_qui_gere(mauvaise)

    def test_projets(self):
        p = r.analyser_projets(json.dumps(PROJETS))
        self.assertEqual([x["nom"] for x in p], ["infra/forge-locale", "equipe/projet-demo", "equipe/assistant"])
        self.assertEqual(p[0]["presences"], [{"poste": "serveur", "chemin": "/h/projects/infra/forge-locale",
                                              "en_ligne": True}])     # présence archivée ignorée
        self.assertEqual(p[0]["titre"], "Forge locale")
        self.assertEqual(p[0]["agents"][0]["adresse"], "forge-locale-claude@serveur")


class TestCandidatsExternes(unittest.TestCase):
    def setUp(self):
        self.res = r.candidats_externes([("forge", r.analyser_qui_gere(QUI_GERE))], r.analyser_projets(PROJETS), "outil")

    def test_classement_handles_puis_score_et_hors_perimetre_a_part(self):
        self.assertEqual([c["depot"] for c in self.res["candidats"]],
                         ["infra/forge-locale", "equipe/petit", "equipe/projet-demo"])
        self.assertEqual(self.res["hors_perimetre"], [{"depot": "equipe/audit", "mission": None}])

    def test_chemins_postes_et_agents_depuis_les_projets(self):
        f = self.res["candidats"][0]
        self.assertEqual(f["chemin"], "/h/projects/infra/forge-locale")
        self.assertEqual([(p["poste"], p["ordre"], p["en_ligne"]) for p in f["postes"]], [("serveur", 1, True)])
        self.assertEqual(f["agents"][0]["adresse"], "forge-locale-claude@serveur")
        self.assertTrue(f["qualifie"])
        self.assertIsNone(f["mention"])
        self.assertEqual(f["raison"], i18n.t("msg.routage.reason_external", routeur="outil", correspondance="handles",
                                             requete="forge"))

    def test_sans_projet_connu_rien_d_invente(self):
        petit = self.res["candidats"][1]
        self.assertIsNone(petit["chemin"])
        self.assertEqual(petit["agents"], [])
        self.assertFalse(petit["qualifie"])
        self.assertTrue(petit["mention"])
        self.assertEqual([p["poste"] for p in petit["postes"]], ["portable"])

    def test_plusieurs_requetes_gardent_le_meilleur(self):
        a = [{"nom": "x", "id": None, "titre": None, "mission": None, "correspondance": "referred", "score": 9,
              "postes": [], "cite_par": []}]
        b = [dict(a[0], correspondance="handles", score=1)]
        res = r.candidats_externes([("q1", a), ("q2", b)], None, "outil")
        self.assertEqual(len(res["candidats"]), 1)
        self.assertEqual(res["candidats"][0]["correspondance"], "handles")
        self.assertIn("q2", res["candidats"][0]["raison"])


class TestRegistre(unittest.TestCase):
    def test_defaut_base(self):
        self.assertIs(registre.actif(conf()), base)
        self.assertIs(registre.actif(conf(routeur="")), base)
        self.assertIsNone(registre.repli(conf(), base))               # le repli de base est base : aucun

    def test_un_nom_avec_commande_est_un_routeur_commande_de_ce_nom(self):
        rt = registre.actif(conf(routeur="annuaire", commande="outil qui --json"))
        self.assertIsInstance(rt, commande.Routeur)
        self.assertEqual(rt.NOM, "annuaire")
        self.assertIs(registre.repli(conf(routeur="annuaire", commande="x"), rt), base)
        self.assertIsNone(registre.repli(conf(routeur="annuaire", commande="x", repli=""), rt))

    def test_nom_inconnu_ou_module_incomplet(self):
        with self.assertRaises(ErreurUsage):
            registre.actif(conf(routeur="inconnu"))
        with self.assertRaises(ErreurUsage):
            registre.actif(conf(routeur="assistant.noyau.noms"))     # pas de qui_gere
        with self.assertRaises(ErreurUsage):
            registre.actif(conf(routeur="paquet.qui.n.existe.pas"))

    def test_module_qui_tient_le_contrat(self):
        self.assertIs(registre.actif(conf(routeur="assistant.routeurs.base")).qui_gere, base.qui_gere)


class TestRouteurCommande(unittest.TestCase):
    def env(self, lanceur):
        self.avertissements = []
        return {"con": None, "conf": None, "avertir": self.avertissements.append, "lanceur": lanceur}

    def test_appel_avec_requete_et_projets(self):
        lanceur = Lanceur({"qui": QUI_GERE, "projets": PROJETS})
        rt = commande.Routeur("outil", conf(commande="outil qui --json", commande_projets="outil projets --json",
                                            delai_s="7"))
        res = rt.qui_gere({"texte_libre": "forge"}, self.env(lanceur))
        self.assertEqual(lanceur.appels, [(["outil", "qui", "--json", "forge"], 7), (["outil", "projets", "--json"], 7)])
        self.assertEqual(res["candidats"][0]["agent"]["adresse"], "forge-locale-claude@serveur")
        self.assertEqual(res["requetes"], ["forge"])
        self.assertEqual(self.avertissements, [])

    def test_joker_et_delai_par_defaut(self):
        lanceur = Lanceur({"qui": QUI_GERE})
        rt = commande.Routeur("outil", conf(commande="outil qui {query} --json"))
        rt.qui_gere({"texte_libre": "a b"}, self.env(lanceur))
        self.assertEqual(lanceur.appels, [(["outil", "qui", "a b", "--json"], commande.DELAI_DEFAUT_S)])

    def test_projets_en_echec_avertit_sans_perdre_les_candidats(self):
        lanceur = Lanceur({"qui": QUI_GERE, "projets": (1, "", "boom")})
        rt = commande.Routeur("outil", conf(commande="outil qui", commande_projets="outil projets"))
        res = rt.qui_gere({"texte_libre": "forge"}, self.env(lanceur))
        self.assertEqual(len(res["candidats"]), 3)
        self.assertIsNone(res["candidats"][0]["chemin"])
        self.assertEqual(len(self.avertissements), 1)

    def test_echecs_levent_erreur_externe(self):
        cas = [(1, "", "panne"), (0, "pas du json", ""), ErreurExterne("délai")]
        for sortie in cas:
            rt = commande.Routeur("outil", conf(commande="outil qui"))
            with self.assertRaises(ErreurExterne):
                rt.qui_gere({"texte_libre": "x"}, self.env(Lanceur({"qui": sortie})))
        with self.assertRaises(ErreurExterne):                       # rien à demander
            commande.Routeur("outil", conf(commande="outil qui")).qui_gere({}, self.env(Lanceur({})))
        with self.assertRaises(ErreurExterne):                       # commande non réglée
            commande.Routeur("outil", conf()).qui_gere({"texte_libre": "x"}, self.env(Lanceur({})))
        with self.assertRaises(ErreurUsage):
            commande.delai(conf(delai_s="vite"))
        with self.assertRaises(ErreurUsage):
            commande.argv_de(conf(commande="outil 'non fermé"), "commande")

    def test_inventaire(self):
        rt = commande.Routeur("outil", conf(commande="outil qui", commande_projets="outil projets"))
        postes = rt.inventaire(self.env(Lanceur({"projets": PROJETS})))
        self.assertEqual([p["poste"] for p in postes], ["portable", "serveur"])
        self.assertIsNone(commande.Routeur("outil", conf(commande="outil qui")).inventaire(self.env(Lanceur({}))))


class TestServiceRouter(unittest.TestCase):
    """`router` de bout en bout sur une fausse connexion vide : choix du routeur, repli, lecture seule."""

    def test_routeur_externe_puis_completion_en_base(self):
        ctx = Contexte(conf(routeur="outil", commande="outil qui", commande_projets="outil projets"))
        con = FauxCon()
        out = sv.router(con, {"texte": "forge"}, ctx, lanceur=Lanceur({"qui": QUI_GERE, "projets": PROJETS}))
        self.assertEqual(out["routeur"], "outil")
        self.assertIsNone(out["repli_de"])
        self.assertEqual(out["entree"]["texte"], "forge")
        self.assertEqual(out["candidats"][0]["depot"], "infra/forge-locale")
        self.assertIsNone(out["candidats"][0]["depot_base"])
        self.assertEqual(out["hors_perimetre"][0]["depot"], "equipe/audit")
        self.assertEqual([n["ref"] for n in out["non_qualifie"]], ["equipe/petit", "equipe/projet-demo"])

    def test_repli_sur_base_avec_avertissement(self):
        ctx = Contexte(conf(routeur="outil", commande="outil qui"))
        out = sv.router(FauxCon(), {"texte": "forge"}, ctx, lanceur=Lanceur({"qui": (2, "", "usage")}))
        self.assertEqual((out["routeur"], out["repli_de"]), ("base", "outil"))
        self.assertEqual(len(ctx.avertissements), 1)
        self.assertEqual([n["type"] for n in out["non_qualifie"]], ["aucun_candidat"])

    def test_sans_repli_l_erreur_remonte(self):
        ctx = Contexte(conf(routeur="outil", commande="outil qui", repli=""))
        with self.assertRaises(ErreurExterne):
            sv.router(FauxCon(), {"texte": "forge"}, ctx, lanceur=Lanceur({"qui": (2, "", "usage")}))

    def test_base_par_defaut_sans_aucun_appel_externe(self):
        ctx = Contexte(conf())
        out = sv.router(FauxCon(), {"texte": "forge"}, ctx, lanceur=Lanceur({}))
        self.assertEqual(out["routeur"], "base")
        self.assertEqual(out["candidats"], [])

    def test_demande_vide_refusee(self):
        with self.assertRaises(ErreurUsage):
            sv.router(FauxCon(), {}, Contexte(conf()))


class TestPlan(unittest.TestCase):
    def postes(self):
        return r.postes_depuis_projets(r.analyser_projets(PROJETS))

    def test_vue_par_poste_depuis_les_projets(self):
        postes = {p["poste"]: p for p in self.postes()}
        self.assertEqual(sorted(postes), ["portable", "serveur"])
        self.assertTrue(postes["serveur"]["vivant"])
        self.assertFalse(postes["portable"]["vivant"])
        d = next(x for x in postes["serveur"]["depots"] if x["nom"] == "projet-demo")
        self.assertEqual((d["nom_annuaire"], d["coche"]), ("equipe/projet-demo", True))
        self.assertIn({"handle": "assistant-gemini@serveur", "role": None, "repo": "assistant", "type": "gemini"},
                      postes["serveur"]["sessions"])

    def test_ordre_principal_d_abord(self):
        plan = r.planifier([{"nom": "projet_demo", "chemin": None}], self.postes(), [], principal="portable")
        p = plan["depots"]["projet demo"]
        self.assertEqual(p["nom"], "projet_demo")                     # le nom en base est gardé
        self.assertFalse(p["nouveau"])
        self.assertEqual({k: v["ordre"] for k, v in p["postes"].items()}, {"portable": 1, "serveur": 2})
        self.assertEqual(r.ordonner_postes(["c", "b", "a"], vivants={"c"}), [("c", 1), ("a", 2), ("b", 3)])

    def test_agents_depuis_l_annuaire(self):
        a = r.planifier([], self.postes(), [], principal="serveur")["depots"]["assistant"]["agents"]
        self.assertEqual(sorted(a), ["assistant-claude@serveur", "assistant-gemini@serveur"])
        self.assertEqual((a["assistant-gemini@serveur"]["note"], a["assistant-gemini@serveur"]["source"]),
                         ("gemini", "observe"))

    def test_dossier_git_sur_le_poste_principal_seulement(self):
        dossiers = [{"nom": "lien", "chemin": "/h/projects/equipe/lien"}]
        plan = r.planifier([], [], dossiers, principal="serveur")
        p = plan["depots"]["lien"]["postes"]["serveur"]
        self.assertEqual((p["coche_annuaire"], p["nom_annuaire"], p["chemin"]), (0, None, "/h/projects/equipe/lien"))
        self.assertEqual(plan["depots"]["lien"]["chemin_depot"], "/h/projects/equipe/lien")
        self.assertEqual(r.planifier([], [], dossiers, principal=None)["depots"], {})   # sans poste : rien rattaché

    def test_rien_d_invente(self):
        postes = [{"poste": "serveur", "vivant": True, "sessions": [], "depots": [
            {"nom": "perdu", "chemin": "/p", "coche": True, "manquant": True},
            {"nom": "Desktop", "chemin": "/d", "coche": False}]}]
        plan = r.planifier([], postes, [], principal="serveur")
        self.assertEqual(plan["manquants"], [("serveur", "perdu")])
        self.assertEqual([n for n, _ in plan["ignores"]], ["Desktop"])
        self.assertEqual(plan["depots"], {})


class TestDossiersEtReglages(unittest.TestCase):
    def test_motifs_et_poste_principal(self):
        self.assertEqual(sv.motifs_dossiers(conf(dossiers=" ~/a/*, ,~/b/* ")), ["~/a/*", "~/b/*"])
        self.assertEqual(sv.motifs_dossiers(conf()), [])
        self.assertEqual(sv.poste_principal(conf(poste_principal="serveur")), "serveur")
        self.assertTrue(sv.poste_principal(conf()))                   # défaut : le nom d'hôte

    def test_commande_publique_sans_garde_de_pont(self):
        noms = {c["nom"] for c in sv.COMMANDES}
        self.assertEqual(noms, {"router", "depot lister", "depot voir", "depot qualifier", "depot completer",
                                "routage couverture", "sujet depot"})
        self.assertTrue(all(c["fn"].__module__ == sv.__name__ for c in sv.COMMANDES))


class TestMigration(unittest.TestCase):
    """Les tables du routage viennent de la migration 25 (chaîne unique : tests/test_schema.py)."""

    def test_migrations_du_routage(self):
        from assistant.noyau import depot, schema
        self.assertIn("statut_routage", schema.MIGRATIONS[schema.BASE])
        for t in ("depot_poste", "depot_agent", "sujet_depot", "coche_annuaire", "nom_annuaire"):
            self.assertIn(t, schema.SQL_ROUTAGE)
        for t in ("depot_poste", "depot_agent", "sujet_depot"):
            self.assertIn(t, depot.TABLES_VERSIONNEES)
        self.assertTrue(callable(schema.MIGRATIONS[25]))
        self.assertEqual({n for _, _, n in schema.RENOMMAGES_ROUTAGE},
                         {"coche_annuaire", "nom_annuaire", "adresse", "fil"})

    def test_migration_25_renomme_seulement_ce_qui_existe(self):
        from assistant.noyau import schema

        class Con:
            def __init__(self, cols):
                self.cols, self.faits = cols, []

            def execute(self, sql, params=()):
                if sql.startswith("PRAGMA"):
                    table = sql[sql.index("(") + 1:-1]
                    self.lignes = [(i, c) for i, c in enumerate(self.cols.get(table, []))]
                else:
                    self.faits.append(sql)
                return self

            def fetchall(self):
                return self.lignes

        def renommages(con):
            return [s for s in con.faits if " RENAME COLUMN " in s]

        ancien = Con({"depot_poste": ["id", "coche_ancien", "nom_ancien"],
                      "depot_agent": ["id", "adresse_ancienne", "fil_ancien"]})
        schema.MIGRATIONS[25](ancien)
        self.assertEqual(len(renommages(ancien)), 4)
        neuf = Con({"depot_poste": ["id", "coche_annuaire", "nom_annuaire"], "depot_agent": ["id", "adresse", "fil"]})
        schema.MIGRATIONS[25](neuf)
        self.assertEqual(renommages(neuf), [])
        sans_tables = Con({})                       # base de 0.3.2 : rien à renommer, les tables sont créées
        schema.MIGRATIONS[25](sans_tables)
        self.assertEqual(renommages(sans_tables), [])
        self.assertTrue(any(s.strip().startswith("CREATE TABLE IF NOT EXISTS depot_poste") for s in sans_tables.faits))


class TestLecturesPures(unittest.TestCase):
    def test_pas_d_ecriture_dans_les_lectures(self):
        import inspect
        for f in (sv.router, sv._demande, sv._completer_depuis_base, sv.depot_lister, sv.depot_voir,
                  sv.routage_couverture, base.postes_en_cours, base.agents_en_cours, base.sujets_depots, base.qui_gere):
            src = inspect.getsource(f)
            for motif in ("depot.modifier", "depot.inserer", "depot.versionner", "depot.transaction", "INSERT",
                          "UPDATE", "DELETE"):
                self.assertNotIn(motif, src, "%s contient %r" % (f.__name__, motif))


if __name__ == "__main__":
    unittest.main()
