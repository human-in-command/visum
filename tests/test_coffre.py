"""Connector secrets live in the database (`assistant/coffre.py`). Pure tests: a dict stands for the
database, files are simulated in a temporary folder; no SQLite, no network."""
import configparser
import json
import os
import tempfile
import unittest

from assistant import coffre, connecteurs, plateforme
from assistant.connecteurs.gmail import auth as gauth
from assistant.connecteurs.imap import auth as iauth
from assistant.connecteurs.m365 import auth as mauth
from tests.coffre_essai import coffre_en_memoire, epingler

JETON = {"access_token": "ACCES-SECRET", "refresh_token": "REFRESH-SECRET", "expires_at": 4102444800,
         "scope": "Mail.Read offline_access"}


class FausseBase:
    """Just enough of a connection for `PRAGMA database_list`."""

    def __init__(self, fichier):
        self.fichier = fichier

    def execute(self, sql, *a):
        assert sql == "PRAGMA database_list", sql
        return [(0, "main", self.fichier)]


class Serialisation(unittest.TestCase):
    def test_aller_retour_stable(self):
        texte = coffre.serialiser({"b": 1, "a": "x", "c": None, "d": True})
        self.assertEqual(texte, '{"a": "x", "b": 1, "c": null, "d": true}')
        self.assertEqual(coffre.deserialiser(texte), {"a": "x", "b": 1, "c": None, "d": True})

    def test_refuse_ce_qui_n_est_pas_un_dict_plat(self):
        for mauvais in (["a"], "x", {"a": {"b": 1}}, {"a": [1]}, {1: "x"}):
            with self.assertRaises(TypeError):
                coffre.serialiser(mauvais)

    def test_ligne_abimee_vaut_absente(self):
        for texte in ("", "{", "[1]", "null", None):
            self.assertIsNone(coffre.deserialiser(texte))

    def test_app_env(self):
        texte = "# c\n\nTENANT_ID = 't'\nCLIENT_ID=\"c\"\nsans_egal\nimap_host=h=1\n"
        self.assertEqual(coffre.lire_env_texte(texte), {"TENANT_ID": "t", "CLIENT_ID": "c", "imap_host": "h=1"})
        self.assertEqual(coffre.lire_env_texte(texte, majuscules=True)["IMAP_HOST"], "h=1")

    def test_masquer_ne_rend_que_les_noms(self):
        self.assertEqual(coffre.masquer(JETON), ["access_token", "expires_at", "refresh_token", "scope"])
        self.assertEqual(coffre.masquer(None), [])


class LectureEcriture(unittest.TestCase):
    def test_sans_base_liee(self):
        coffre.delier()
        self.assertIsNone(coffre.lire("m365", "jeton"))
        with self.assertRaises(coffre.CoffreAbsent):
            coffre.ecrire("m365", "jeton", JETON)

    def test_cles_inconnues_refusees(self):
        with coffre_en_memoire():
            for p, n in (("slack", "jeton"), ("m365", "mot_de_passe")):
                with self.assertRaises(ValueError):
                    coffre.lire(p, n)

    def test_comptes_isoles(self):
        with coffre_en_memoire() as store:
            coffre.ecrire("gmail", "jeton", dict(JETON, access_token="DEFAUT"))
            with coffre.pour_compte("perso"):
                self.assertIsNone(coffre.lire("gmail", "jeton"))
                coffre.ecrire("gmail", "jeton", dict(JETON, access_token="PERSO"))
            self.assertEqual(coffre.lire("gmail", "jeton")["access_token"], "DEFAUT")
            self.assertEqual(sorted(store), [("gmail", "", "jeton"), ("gmail", "perso", "jeton")])

    def test_avec_compte_bascule_seulement_un_gmail_a_dossier(self):
        with coffre_en_memoire():
            coffre.ecrire("gmail", "jeton", dict(JETON, access_token="PERSO"), compte="perso")
            with connecteurs.avec_compte({"slug": "perso", "provider": "gmail", "dossier_identifiants": "~/g2"}):
                self.assertEqual(gauth.lire_jeton()["access_token"], "PERSO")
            for cfg in ({"slug": "perso", "provider": "gmail"}, {"slug": "pro", "provider": "m365",
                                                                  "dossier_identifiants": "~/x"}, None):
                with connecteurs.avec_compte(cfg):
                    self.assertEqual(coffre.compte_courant(), "")

    def test_resume_sans_aucune_valeur(self):
        with coffre_en_memoire():
            coffre.ecrire("m365", "jeton", JETON)
            coffre.ecrire("imap", "app", {"IMAP_PASSWORD": "MOT-DE-PASSE", "IMAP_HOST": "h"})
            texte = json.dumps(coffre.resume())
        for secret in ("ACCES-SECRET", "REFRESH-SECRET", "MOT-DE-PASSE"):
            self.assertNotIn(secret, texte)
        self.assertIn("IMAP_PASSWORD", texte)

    def test_fusion_des_reglages(self):
        with coffre_en_memoire():
            coffre.ecrire("gmail", "app", {"CLIENT_ID": "i", "CLIENT_SECRET": "s"})
            self.assertEqual(coffre.fusionner_app("gmail", {"ENVOI": "direct", "CLIENT_SECRET": ""}),
                             ["CLIENT_ID", "ENVOI"])
            self.assertTrue(gauth.envoi_direct())


class SortiesSansSecret(unittest.TestCase):
    def setUp(self):
        epingler(self)

    def test_droits_des_trois_connecteurs(self):
        coffre.ecrire("m365", "jeton", JETON)
        coffre.ecrire("gmail", "jeton", dict(JETON, scope=" ".join(gauth.SCOPES)))
        coffre.ecrire("gmail", "app", {"CLIENT_ID": "i", "CLIENT_SECRET": "CLIENT-SECRET"})
        coffre.ecrire("imap", "app", {"IMAP_HOST": "h", "IMAP_USER": "u@x.test", "IMAP_PASSWORD": "MOT-DE-PASSE"})
        rendu = json.dumps([mauth.droits(), gauth.droits(), iauth.droits()])
        for secret in ("ACCES-SECRET", "REFRESH-SECRET", "CLIENT-SECRET", "MOT-DE-PASSE"):
            self.assertNotIn(secret, rendu)
        self.assertTrue(json.loads(rendu)[0]["valide"])

    def test_erreurs_ne_citent_ni_chemin_ni_valeur(self):
        coffre.ecrire("imap", "app", {"IMAP_HOST": "h", "IMAP_USER": "u", "IMAP_PASSWORD": "MOT-DE-PASSE",
                                      "IMAP_PORT": "pas-un-port"})
        with self.assertRaises(iauth.ErreurAuth) as e:
            iauth.parametres()
        self.assertNotIn("MOT-DE-PASSE", str(e.exception))
        self.assertNotIn(".config", str(e.exception))
        with self.assertRaises(mauth.ErreurAuth) as e:
            mauth.lire_jeton()
        self.assertNotIn(".config", str(e.exception))


class Reprise(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home = tmp.name
        self.env = {}
        self.store = epingler(self)
        d = plateforme.dossiers(env=self.env, home=self.home)
        self.conf_m365 = d["conf_m365"]
        self.conf_gmail = os.path.join(d["conf"], "gmail")
        self.conf_imap = os.path.join(os.path.dirname(d["conf_m365"]), "imap")

    def ecrire(self, cible, texte, mode=0o600):
        chemin = cible if os.path.isabs(cible) else os.path.join(self.home, cible)
        os.makedirs(os.path.dirname(chemin), exist_ok=True)
        with open(chemin, "w", encoding="utf-8") as f:
            f.write(texte)
        os.chmod(chemin, mode)
        return chemin

    def reprendre(self, conf=None):
        return coffre.reprendre(conf, env=self.env, home=self.home)

    def test_fichiers_verses_puis_renommes_migre(self):
        jeton = self.ecrire(os.path.join(self.conf_m365, "token.json"), json.dumps(JETON))
        app = self.ecrire(os.path.join(self.conf_m365, "app.env"), "TENANT_ID=t\nCLIENT_ID=c\n")
        imap = self.ecrire(os.path.join(self.conf_imap, "app.env"), "imap_host=h\nIMAP_USER=u\nIMAP_PASSWORD=p\n")
        faits = self.reprendre()
        self.assertEqual([(f["provider"], f["nature"]) for f in faits], [("m365", "app"), ("m365", "jeton"), ("imap", "app")])
        self.assertEqual(coffre.lire("m365", "jeton"), JETON)
        self.assertEqual(mauth.charger_env(), {"TENANT_ID": "t", "CLIENT_ID": "c"})
        self.assertEqual(iauth.parametres()["imap_host"], "h")
        for ch in (jeton, app, imap):
            self.assertFalse(os.path.exists(ch))
            self.assertTrue(os.path.exists(ch + ".migre"))
            if os.name != "nt":
                self.assertEqual(os.stat(ch + ".migre").st_mode & 0o777, 0o600)     # le renommage garde les droits
        self.assertNotIn("ACCES-SECRET", json.dumps(faits))
        self.assertEqual(self.reprendre(), [])                                     # rien de plus au second passage

    def test_migre_existant_jamais_ecrase(self):
        self.ecrire(os.path.join(self.conf_m365, "token.json.migre"), "ancien")
        jeton = self.ecrire(os.path.join(self.conf_m365, "token.json"), json.dumps(JETON))
        [fait] = self.reprendre()
        self.assertEqual(fait["renomme_en"], jeton + ".migre.2")
        with open(jeton + ".migre", encoding="utf-8") as f:
            self.assertEqual(f.read(), "ancien")

    def test_fichier_illisible_laisse_en_place(self):
        jeton = self.ecrire(os.path.join(self.conf_m365, "token.json"), "{pas du json")
        self.assertEqual(self.reprendre(), [])
        self.assertTrue(os.path.exists(jeton))
        self.assertIsNone(coffre.lire("m365", "jeton"))

    def test_renommage_impossible_dit(self):
        self.ecrire(os.path.join(self.conf_m365, "token.json"), json.dumps(JETON))

        def refuse(a, b):
            raise PermissionError(a)
        [fait] = coffre.reprendre(env=self.env, home=self.home, renommer=refuse)
        self.assertIsNone(fait["renomme_en"])
        self.assertEqual(coffre.lire("m365", "jeton"), JETON)
        self.assertIn("token.json", coffre.texte_reprise(fait))

    def test_compte_gmail_a_dossier(self):
        self.ecrire("g2/token.json", json.dumps(dict(JETON, access_token="PERSO")))
        self.ecrire(os.path.join(self.conf_gmail, "app.env"), "CLIENT_ID=i\nCLIENT_SECRET=s\n")
        conf = configparser.ConfigParser()
        conf.read_dict({"compte.perso": {"provider": "gmail", "dossier": os.path.join(self.home, "g2")}})
        faits = self.reprendre(conf)
        self.assertEqual(sorted((f["compte"], f["nature"]) for f in faits), [("", "app"), ("perso", "jeton")])
        self.assertEqual(coffre.lire("gmail", "jeton", compte="perso")["access_token"], "PERSO")

    def test_variables_d_environnement_anciennes(self):
        g = self.ecrire("ailleurs/gmail/token.json", json.dumps(JETON))
        i = self.ecrire("ailleurs/imap.env", "IMAP_HOST=h\n")
        self.env = {"ASSISTANT_GMAIL_DIR": os.path.dirname(g), "VISUM_IMAP_ENV": i}
        self.assertEqual(len(self.reprendre()), 2)

    def test_rien_sans_base_liee(self):
        jeton = self.ecrire(os.path.join(self.conf_m365, "token.json"), json.dumps(JETON))
        coffre._source["con"] = None
        self.assertEqual(self.reprendre(), [])
        self.assertTrue(os.path.exists(jeton))


class BaseParDefaut(unittest.TestCase):
    def test_seule_la_base_par_defaut_reprend(self):
        with tempfile.TemporaryDirectory() as d:
            defaut = os.path.join(d, "assistant.db")
            self.assertTrue(coffre.base_par_defaut(FausseBase(defaut), defaut=defaut))
            self.assertFalse(coffre.base_par_defaut(FausseBase(os.path.join(d, "copie.db")), defaut=defaut))
            self.assertFalse(coffre.base_par_defaut(FausseBase(""), defaut=defaut))      # base en mémoire
        self.assertFalse(coffre.base_par_defaut({}))
        self.assertFalse(coffre.base_par_defaut(None))

    def test_verrou_a_cote_de_la_base(self):
        with coffre_en_memoire():
            self.assertEqual(coffre.chemin_verrou("m365"), "")                           # dict : aucun verrou


if __name__ == "__main__":
    unittest.main()
