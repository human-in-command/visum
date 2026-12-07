"""Tests purs de l'accord du titulaire : déclaré par défaut (`[approval] verify = none`), vérifié en option
(`notes`, `bridge`). Ni base, ni pont, ni connecteur : une connexion factice enregistre ce qui serait écrit."""
import configparser
import os
import unittest
from unittest import mock

from assistant import config, paroles, services_accueil, services_envoi as se
from assistant.cli import Contexte
from assistant.erreurs import ErreurUsage, Refus
from assistant.noyau import mail as mp, regles


def conf(verify=None, **reglages):
    c = configparser.ConfigParser()
    c.read_dict(config.DEFAUTS)
    if verify is not None:
        c.set("approval", "verify", verify)
    for cle, val in reglages.items():
        section, nom = cle.split("__")
        c.set(section, nom, val)
    return c


def ctx(verify=None, **reglages):
    return Contexte(conf(verify, **reglages))


class Piege:
    """Connexion qui échoue à tout usage : prouve qu'on n'y touche pas."""

    def __getattr__(self, nom):
        raise AssertionError("usage interdit : %s" % nom)


class ConEnregistree:
    """Connexion factice : garde chaque `execute` et rend un curseur dont `lastrowid` vaut 41."""

    def __init__(self):
        self.appels = []

    def execute(self, sql, params=()):
        self.appels.append((sql, tuple(params)))
        return mock.Mock(lastrowid=41)


def en(langue):
    return mock.patch.dict(os.environ, {"VISUM_LANG": langue})


DECLAREE = {"id": 41, "canal_fil": -1, "canal_msg": 3, "citation": "oral, 07/12", "statut_verif": "non_verifiee",
            "source": "declaree"}
VERIFIEE = {"id": 9, "canal_fil": 0, "canal_msg": 108, "statut_verif": "verifiee", "source": "notes",
            "ref_externe": "108", "dite_le": "2026-12-07T09:00:00Z"}


class TestReglage(unittest.TestCase):
    def test_defaut_none(self):
        self.assertEqual(config.DEFAUTS["approval"]["verify"], "none")
        self.assertEqual(paroles.verification(conf()), "none")
        vide = configparser.ConfigParser()        # section absente : défaut aussi
        self.assertEqual(paroles.verification(vide), "none")

    def test_valeurs(self):
        for v in ("none", "notes", "bridge"):
            self.assertEqual(paroles.verification(conf(v)), v)
        self.assertEqual(paroles.verification(conf(" Bridge ")), "bridge")

    def test_valeur_inconnue_refusee(self):
        with self.assertRaises(ErreurUsage) as e:
            paroles.verification(conf("oui"))
        self.assertEqual(e.exception.code_erreur, "config_invalide")


class TestDeclaree(unittest.TestCase):
    def test_vide_refuse_avant_toute_ecriture(self):
        for ref in (None, "", "   ", "\n\t"):
            with self.assertRaises(Refus) as e:
                paroles.exiger(Piege(), ctx(), ref)
            self.assertEqual(e.exception.code, "parole_absente")

    def test_texte_libre_enregistre_tel_quel(self):
        for ref in ("fil 12 msg 34", "oral, 07/12", "notes 42", "  au téléphone : « vas-y »  "):
            con = ConEnregistree()
            self.assertEqual(paroles.exiger(con, ctx(), ref), 41)
            self.assertEqual(len(con.appels), 1)            # une ligne, rien d'autre : ni lecture, ni pont
            sql, params = con.appels[0]
            self.assertEqual(sql, paroles.SQL_DECLARER)
            self.assertEqual(params, (-1, ref, "declaree", -1))

    def test_ligne_declaree(self):
        sql = paroles.SQL_DECLARER
        self.assertTrue(sql.startswith("INSERT INTO parole (canal_fil, canal_msg, citation, statut_verif, source)"))
        self.assertIn("'non_verifiee'", sql)                # jamais marquée vérifiée
        self.assertIn("MAX(canal_msg)", sql)                # numéro suivant, dans la même instruction

    def test_fil_non_lu_par_le_pont(self):
        """Même avec un pont configuré, `none` ne lit rien : la référence est un texte."""
        c = ctx(None, notification__mode="bridge", bridge__cmd="/bin/false", bridge__owner_channel="10",
                bridge__owner_author="owner@example.com")
        with mock.patch("assistant.pont.read", side_effect=AssertionError("pont lu")):
            self.assertEqual(paroles.exiger(ConEnregistree(), c, "fil 12 msg 7"), 41)

    def test_mode_verifie_inchange(self):
        """`notes` / `bridge` : un texte libre reste illisible, refusé avant toute écriture."""
        for v in ("notes", "bridge"):
            with self.assertRaises(Refus) as e:
                paroles.exiger(Piege(), ctx(v), "oral, 07/12")
            self.assertEqual(e.exception.code, "parole_absente")
            with self.assertRaises(Refus):
                paroles.exiger(Piege(), ctx(v), "")

    def test_verify_notes(self):
        """`notes` : une référence de fil est refusée ; `approval verify` (vérification explicite) ne lit pas ce réglage."""
        with en("en"):
            with self.assertRaises(Refus) as e:
                paroles.exiger(Piege(), ctx("notes", notification__mode="bridge"), "fil 10 msg 45")
            self.assertEqual(e.exception.code, "parole_hors_mode")
            self.assertIn("verify = notes", e.exception.raison)
            with self.assertRaises(Refus) as e:          # sans pont : le refus habituel, pas celui de `verify = notes`
                paroles.exiger_verifiee(Piege(), ctx("notes"), "fil 10 msg 45")
            self.assertEqual(e.exception.code, "parole_hors_mode")
            self.assertNotIn("verify = notes", e.exception.raison)

    def test_libelle_et_trace(self):
        with en("en"):
            self.assertEqual(paroles.libelle(DECLAREE), "declared: oral, 07/12")
            ligne = se.ligne_journal("2026-12-07T10:00:00Z", "mail-envoi", "Camille", paroles.libelle(DECLAREE), "x")
            self.assertEqual(ligne.split("\t")[3], "declared: oral, 07/12")
        with en("fr"):
            self.assertEqual(paroles.libelle(DECLAREE), "déclarée : oral, 07/12")
        self.assertTrue(paroles.est_declaree(DECLAREE))
        self.assertFalse(paroles.est_declaree(VERIFIEE))
        self.assertFalse(paroles.est_declaree(None))

    def test_accueil_sans_mention_non_verifiee(self):
        ligne = {"parole_id": 41, "parole_source": "declaree", "parole_fil": -1, "parole_msg": 3,
                 "parole_citation": "oral, 07/12", "parole_statut": "non_verifiee"}
        with en("en"):
            self.assertEqual(services_accueil.source_parole(ligne), "declared: oral, 07/12")
            pont = {"parole_id": 2, "parole_source": "bridge", "parole_fil": 10, "parole_msg": 4,
                    "parole_statut": "non_verifiee"}
            self.assertEqual(services_accueil.source_parole(pont), "thread 10 msg 4 (not verified)")


class TestAcceptee(unittest.TestCase):
    def test_matrice(self):
        for v in ("none", "notes", "bridge", None):
            self.assertTrue(regles.parole_acceptee(VERIFIEE, v), v)
            self.assertFalse(regles.parole_acceptee(None, v), v)
        self.assertTrue(regles.parole_acceptee(DECLAREE, "none"))
        for v in ("notes", "bridge", None):            # mode vérifié, ou mode non dit : un accord déclaré ne vaut pas
            self.assertFalse(regles.parole_acceptee(DECLAREE, v), v)
        for statut in ("non_verifiee", "introuvable", "auteur_faux"):   # une parole non déclarée reste à vérifier
            self.assertFalse(regles.parole_acceptee({"statut_verif": statut, "source": "bridge"}, "none"))

    def test_mandat(self):
        m = {"parole_statut": "non_verifiee", "parole_source": "declaree"}
        self.assertTrue(regles.mandat_parole_acceptee(m, "none"))
        self.assertFalse(regles.mandat_parole_acceptee(m, "bridge"))
        self.assertTrue(regles.mandat_parole_acceptee({"parole_statut": "verifiee"}, "notes"))


def codes(refus):
    return [r["code"] for r in refus]


def mode(envoi="proposition"):
    return {"envoi": envoi, "marque": "ninja", "regle_mode_id": 4}


class TestControles(unittest.TestCase):
    PROP = {"etat": "decidee", "reponse": "valide_tel_quel"}
    MANDAT = {"etat": "actif", "parole_id": 41, "parole_statut": "non_verifiee", "parole_source": "declaree"}

    def envoi(self, verification, **plus):
        d = {"mode": mode(), "type_cible": "chat", "proposition": self.PROP, "parole": DECLAREE, "texte": "Oui",
             "verification": verification}
        d.update(plus)
        return codes(regles.controler_envoi(d))

    def test_envoi_sur_proposition(self):
        self.assertEqual(self.envoi("none"), [])
        self.assertEqual(self.envoi("bridge"), ["parole_non_verifiee"])
        self.assertEqual(self.envoi(None), ["parole_non_verifiee"])
        self.assertEqual(self.envoi("none", parole=None), ["parole_non_verifiee"])

    def test_envoi_auto_sous_mandat(self):
        auto = {"mode": mode("auto"), "proposition": None, "parole": None, "mandat": self.MANDAT}
        self.assertEqual(self.envoi("none", **auto), [])
        self.assertEqual(self.envoi("notes", **auto), ["mandat_parole_non_verifiee"])

    def test_interrupteur(self):
        """Interrupteur coupé : le titulaire qui a décidé lui-même passe, sur accord déclaré en `none` seulement."""
        self.assertEqual(self.envoi("none", mode=mode("auto"), auto_suspendu=True), [])
        self.assertEqual(self.envoi("bridge", mode=mode("auto"), auto_suspendu=True),
                         ["auto_suspendu", "mandat_inactif", "mandat_sans_parole"])

    def test_reaction_et_agenda(self):
        for controler in (regles.controler_reaction, regles.controler_agenda):
            d = {"mode": mode(), "parole": DECLAREE, "type_cible": "chat", "membres_vus": ["a@example.com"],
                 "membres_attendus": ["a@example.com"]}
            self.assertEqual(codes(controler(dict(d, verification="none"))), [], controler.__name__)
            self.assertEqual(codes(controler(dict(d, verification="bridge"))), ["parole_non_verifiee"])
            auto = dict(d, mode=mode("auto"), parole=None, mandat=self.MANDAT)
            self.assertEqual(codes(controler(dict(auto, verification="none"))), [])
            self.assertEqual(codes(controler(dict(auto, verification="notes"))), ["mandat_parole_non_verifiee"])

    def test_mail(self):
        d = {"operation": "repondre", "mode": mode(), "parole": DECLAREE, "destinataires": {"to": ["a@example.com"]}}
        self.assertEqual(codes(mp.controler_mail(dict(d, verification="none"))), [])
        self.assertIn("parole_non_verifiee", codes(mp.controler_mail(dict(d, verification="bridge"))))
        self.assertEqual(codes(mp.controler_mail(dict(d, verification="none", proposition=self.PROP))), [])

    def test_liaison_sans_fil(self):
        """Un accord déclaré n'a ni fil ni date : seul son usage unique se contrôle (une ligne par déclaration)."""
        self.assertEqual(mp.refus_parole_mail(DECLAREE, "10", False), [])
        self.assertEqual(codes(mp.refus_parole_mail(DECLAREE, "10", True)), ["parole_deja_utilisee"])
        self.assertEqual(paroles.refus_liaison_decision(DECLAREE, "10", 500, False, "2026-12-07T10:00:00Z"), [])
        self.assertEqual(codes(paroles.refus_liaison_decision(DECLAREE, "10", 500, True)), ["parole_deja_utilisee"])
        self.assertEqual(paroles.refus_liaison_surcharge(DECLAREE, "10", False), [])
        self.assertEqual(codes(paroles.refus_liaison_surcharge(DECLAREE, None, True)), ["parole_deja_utilisee"])


if __name__ == "__main__":
    unittest.main()
