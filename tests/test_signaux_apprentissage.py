"""Tests: signaux proactifs d'apprentissage (noyau pur)."""
import unittest
from datetime import timedelta

from assistant.noyau import apprentissage as appr, temps


NOW = "2026-11-25T10:00:00Z"


def _iso(now, days=0, hours=0):
    return temps.vers_utc_iso(temps.analyser(now) + timedelta(days=days, hours=hours))


class TestNoyauPur(unittest.TestCase):
    def test_sujets_techniques_et_cles(self):
        self.assertTrue(appr.est_sujet_technique("agenda : repondre"))
        self.assertTrue(appr.est_sujet_technique("  Agenda: creer"))
        self.assertTrue(appr.est_sujet_technique("   "))
        self.assertFalse(appr.est_sujet_technique("lacroix"))
        self.assertEqual(appr.cle_sujet_libre("  Naval Group — Point IA "), "sujet:naval-group-point-ia")
        self.assertEqual(appr.famille_depuis_cle("confiance:personne:12"), "confiance")
        self.assertEqual(appr.famille_depuis_cle("mandat:1:2:3"), "mandat")
        self.assertIsNone(appr.famille_depuis_cle("inconnu:1"))
        self.assertIsNone(appr.famille_depuis_cle("sansdeuxpoints"))

    def test_detecter_personnes_seuils_et_familles(self):
        personnes = [
            # Inactif (4 msgs, 2 pf) -> ignoré
            {"id": 1, "slug": "inactif", "nom": "Inactif", "messages": 4, "preflights": 2, "jours": 2,
             "confiance": "a_qualifier", "nb_faits": 0, "faits_supposes": [], "style_statut": "aucun", "style_ids": []},
            # Actif par messages (5 msgs) : confiance + fiche vide + style aucun
            {"id": 2, "slug": "zelie", "nom": "Zélie", "messages": 5, "preflights": 0, "jours": 3,
             "confiance": "a_qualifier", "nb_faits": 0, "faits_supposes": [], "style_statut": "aucun", "style_ids": []},
            # Actif par preflights (1 msg, 3 pf) : confiance moyenne (ok), faits supposés, style propose
            {"id": 3, "slug": "bob", "nom": "Bob", "messages": 1, "preflights": 3, "jours": 2,
             "confiance": "moyenne", "nb_faits": 2, "faits_supposes": ["style_ton"], "style_statut": "propose", "style_ids": [12]},
            # Actif complet -> aucun signal
            {"id": 4, "slug": "carol", "nom": "Carol", "messages": 20, "preflights": 5, "jours": 8,
             "confiance": "haute", "nb_faits": 3, "faits_supposes": [], "style_statut": "valide", "style_ids": []},
        ]
        sigs = appr.detecter_personnes(personnes)
        cles = {s["cle"] for s in sigs}
        self.assertEqual(cles, {
            "confiance:personne:2", "fiche:personne:2", "style:personne:2",
            "fiche:personne:3", "style:personne:3",
        })
        # Bob a des faits supposés (+10) et style propose (+5)
        par_cle = {s["cle"]: s for s in sigs}
        self.assertEqual(par_cle["fiche:personne:3"]["score"], 1 + 9 + 10)
        self.assertEqual(par_cle["style:personne:3"]["score"], 1 + 9 + 5)

    def test_detecter_sujets(self):
        pfs = [
            # Technique -> exclu
            {"sujet_texte": "agenda : repondre", "jour": "2026-11-20"},
            {"sujet_texte": "agenda : repondre", "jour": "2026-11-21"},
            {"sujet_texte": "agenda : repondre", "jour": "2026-11-22"},
            # 3 fois mais 1 seul jour -> exclu
            {"sujet_texte": "ponctuel", "jour": "2026-11-20"},
            {"sujet_texte": "ponctuel", "jour": "2026-11-20"},
            {"sujet_texte": "ponctuel", "jour": "2026-11-20"},
            # Déjà connu -> exclu
            {"sujet_texte": "Projet Boréal", "jour": "2026-11-20"},
            {"sujet_texte": "projet boréal", "jour": "2026-11-21"},
            {"sujet_texte": "projet boréal", "jour": "2026-11-22"},
            # Valide : 3 fois sur 2 jours
            {"sujet_texte": "Lacroix", "jour": "2026-11-20"},
            {"sujet_texte": "lacroix", "jour": "2026-11-20"},
            {"sujet_texte": "LACROIX", "jour": "2026-11-24"},
        ]
        sigs = appr.detecter_sujets(pfs, sujets_connus_slugs=("projet-boreal",))
        self.assertEqual([s["cle"] for s in sigs], ["sujet:lacroix"])
        self.assertEqual(sigs[0]["metriques"], {"preflights": 3, "jours": 2})

    def test_detecter_dossiers(self):
        dossiers = [
            {"id": 1, "titre": "Échu", "etat": "ouvert", "echeance": _iso(NOW, days=-5), "derniere_activite": _iso(NOW, days=-2)},
            {"id": 2, "titre": "Dormant", "etat": "attente_tiers", "echeance": None, "derniere_activite": _iso(NOW, days=-35)},
            {"id": 3, "titre": "Actif", "etat": "ouvert", "echeance": _iso(NOW, days=10), "derniere_activite": _iso(NOW, days=-3)},
            {"id": 4, "titre": "Clos", "etat": "clos", "echeance": _iso(NOW, days=-20), "derniere_activite": _iso(NOW, days=-50)},
        ]
        sigs = appr.detecter_dossiers(dossiers, NOW)
        self.assertEqual([s["cle"] for s in sigs], ["dossier:1", "dossier:2"])
        self.assertGreater(sigs[0]["score"], sigs[1]["score"])

    def test_detecter_mandats(self):
        candidats = [
            {"canal_id": 10, "canal_titre": "Chat A", "personne_id": 2, "personne_nom": "Zélie",
             "sujet_id": None, "sujet_libelle": None, "propositions": 7, "validees_telles_quelles": 6,
             "corrigees": 1, "refusees": 0, "deja_couvert": False},
            {"canal_id": 11, "canal_titre": "Chat B", "personne_id": 3, "personne_nom": "Bob",
             "sujet_id": None, "sujet_libelle": None, "propositions": 8, "validees_telles_quelles": 7,
             "corrigees": 0, "refusees": 1, "deja_couvert": False},   # 1 refus -> exclu
            {"canal_id": 12, "canal_titre": "Chat C", "personne_id": 4, "personne_nom": "Carol",
             "sujet_id": None, "sujet_libelle": None, "propositions": 10, "validees_telles_quelles": 9,
             "corrigees": 0, "refusees": 0, "deja_couvert": True},    # déjà couvert -> exclu
        ]
        sigs = appr.detecter_mandats(candidats)
        self.assertEqual([s["cle"] for s in sigs], ["mandat:10:2:0"])

    def test_selectionner_masquage_plafond_et_bloc_proactif(self):
        signaux = [
            {"cle": f"confiance:personne:{i}", "famille": "confiance", "score": i * 10,
             "titre": f"P{i}", "raison": "r", "action": "a", "cible": {}, "metriques": {}}
            for i in range(1, 9)
        ]
        suivis = {
            "confiance:personne:8": {"etat": "ignore", "jusqu_a": None, "raison": "non"},
            "confiance:personne:7": {"etat": "emis", "jusqu_a": _iso(NOW, days=5), "emis_le": _iso(NOW, days=-9)},
            "confiance:personne:6": {"etat": "reporte", "jusqu_a": _iso(NOW, days=-1), "raison": "expiré"},
        }
        res = appr.selectionner(signaux, suivis, NOW, limite=5)
        self.assertEqual(len(res["actifs"]), 6)
        self.assertEqual(len(res["masques"]), 2)
        self.assertEqual([s["cle"] for s in res["selection"]],
                         ["confiance:personne:6", "confiance:personne:5", "confiance:personne:4",
                          "confiance:personne:3", "confiance:personne:2"])

        # Jamais entretenu -> du=True
        b1 = appr.bloc_proactif(res, None, NOW, intervalle_jours=3)
        self.assertTrue(b1["echu"])
        self.assertEqual(len(b1["signaux"]), 5)
        self.assertIsNotNone(b1["consigne"])

        # Entretenu il y a 2 jours -> du=False
        b2 = appr.bloc_proactif(res, _iso(NOW, days=-2), NOW, intervalle_jours=3)
        self.assertFalse(b2["echu"])
        self.assertEqual(b2["signaux"], [])
        self.assertIsNone(b2["consigne"])

        # Entretenu il y a 3 jours -> du=True
        b3 = appr.bloc_proactif(res, _iso(NOW, days=-3), NOW, intervalle_jours=3)
        self.assertTrue(b3["echu"])

        # Aucun signal actif -> du=False même si jamais entretenu
        vide = appr.selectionner([], {}, NOW)
        b4 = appr.bloc_proactif(vide, None, NOW, intervalle_jours=3)
        self.assertFalse(b4["echu"])


if __name__ == "__main__":
    unittest.main()
