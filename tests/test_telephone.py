"""Pure unit tests for E.164 phone normalization, config `[general] default_country_code`, phone-based person matching,
and `person identity-add --phone`. Offline, in-memory SQLite only, synthetic numbers only."""
import os
import sqlite3
import tempfile
import unittest

from assistant import cli, collecte, config, i18n, services_identites
from assistant.cli import Contexte
from assistant.erreurs import ErreurUsage
from assistant.noyau import depot, membres, telephone


def _base_memoire():
    con = sqlite3.connect(":memory:", isolation_level=None)
    con.row_factory = sqlite3.Row
    con.execute("PRAGMA foreign_keys=ON")
    depot.migrer(con)
    return con


class TestNormalisationE164(unittest.TestCase):
    def setUp(self):
        telephone.configurer("")
        i18n.configurer("en")
        self.addCleanup(telephone.configurer, "")
        self.addCleanup(i18n.reinitialiser)

    def test_table_formats_internationaux(self):
        cas = [
            ("+33 6 39 98 01 02", "+33639980102"),
            ("+33.6.39.98.01.02", "+33639980102"),
            ("+33-6-39-98-01-02", "+33639980102"),
            ("+33 (0) 6 39 98 01 02", "+33639980102"),
            ("+33 (0)6 39 98 01 02", "+33639980102"),
            ("00 33 6 39 98 01 02", "+33639980102"),
            ("00 33 (0) 6 39 98 01 02", "+33639980102"),
            ("+1 (202) 555-0142", "+12025550142"),
            ("001 202 555 0142", "+12025550142"),
            ("+39 02 5550 1234", "+390255501234"),
            ("+351 21 555 0100", "+351215550100"),
        ]
        for brut, attendu in cas:
            with self.subTest(brut=brut):
                self.assertEqual(telephone.normaliser(brut), attendu)
                self.assertEqual(telephone.essayer(brut), attendu)

    def test_table_formats_nationaux_avec_indicatif(self):
        cas = [
            ("06 39 98 01 02", "33", "+33639980102"),
            ("06.39.98.01.02", "+33", "+33639980102"),
            ("01-42-68-53-00", "33", "+33142685300"),
            ("(202) 555-0142", "1", "+12025550142"),
            ("202.555.0199", "+1", "+12025550199"),
            ("02 5550 1234", "39", "+390255501234"),        # Italy keeps leading 0
        ]
        for brut, ind, attendu in cas:
            with self.subTest(brut=brut, indicatif=ind):
                self.assertEqual(telephone.normaliser(brut, indicatif=ind), attendu)
                telephone.configurer(ind)
                self.assertEqual(telephone.normaliser(brut), attendu)
                self.assertEqual(telephone.essayer(brut), attendu)
                telephone.configurer("")

    def test_refus_sans_indicatif_court_et_alphanumerique(self):
        invalides = [
            ("", None),
            ("   ", None),
            (None, None),
            ("06 39 98 01 02", None),            # national without default country code
            ("06 39 98 01 02", ""),              # explicit empty country code
            ("3639", "33"),                      # short code
            ("112", "33"),                       # emergency short code
            ("0800", "33"),                      # short 0-prefixed number (< 8 digits total)
            ("+331234", None),                   # too short after +
            ("+1234567890123456", None),         # 16 digits (> 15)
            ("+033639980102", None),             # leading 0 after +
            ("00033639980102", None),            # 000 -> +0...
            ("BANKALERT", "33"),                 # alphanumeric sender
            ("InfoSMS", None),                   # alphanumeric sender
            ("+3363998010A", None),              # letter inside number
            ("+33 6 39 98 01 02 / 03", None),    # disallowed punctuation
            ("*31#0639980102", "33"),            # service prefix symbols
            ("06+39980102", "33"),               # misplaced +
            ("639980102", "33"),                 # FR national without leading 0
            ("555-0142", "1"),                   # US 7-digit local number (needs 10)
            ("02025550142", "1"),                # US with leading 0
            ("00 1234", "33"),                   # short international
            ("0 0 639980102", "33"),             # double 0 national
        ]
        for brut, ind in invalides:
            with self.subTest(brut=brut, indicatif=ind):
                with self.assertRaises(telephone.NumeroInvalide):
                    telephone.normaliser(brut, indicatif=ind)
                self.assertIsNone(telephone.essayer(brut, indicatif=ind))

    def test_configurer_invalide(self):
        for mauvais in ("0", "033", "1234", "fr", "++33", "+ 33", "3a"):
            with self.subTest(indicatif=mauvais):
                with self.assertRaises(ValueError):
                    telephone.configurer(mauvais)


class TestConfigDefaultCountryCode(unittest.TestCase):
    def setUp(self):
        telephone.configurer("")
        self.addCleanup(telephone.configurer, "")

    def _charger(self, texte):
        with tempfile.TemporaryDirectory() as d:
            chemin = os.path.join(d, "assistant.ini")
            with open(chemin, "w", encoding="utf-8") as f:
                f.write(texte)
            return config.charger(chemin)

    def test_defaut_vide_et_valeur_valide(self):
        self.assertEqual(config.DEFAUTS["general"]["default_country_code"], "")
        self._charger("")
        self.assertEqual(telephone.indicatif_defaut(), "")
        self._charger("[general]\ndefault_country_code = 33\n")
        self.assertEqual(telephone.indicatif_defaut(), "33")
        self.assertEqual(telephone.normaliser("06 39 98 01 02"), "+33639980102")

    def test_valeur_invalide_refusee(self):
        for mauvais in ("abc", "033", "9999"):
            with self.assertRaises(ErreurUsage) as e:
                self._charger("[general]\ndefault_country_code = %s\n" % mauvais)
            self.assertEqual(e.exception.code_erreur, "config_invalide")


class TestRattachementEtIdentityAdd(unittest.TestCase):
    def setUp(self):
        self.con = _base_memoire()
        self.addCleanup(self.con.close)
        telephone.configurer("")
        i18n.configurer("en")
        self.addCleanup(telephone.configurer, "")
        self.addCleanup(i18n.reinitialiser)
        self.now = "2026-12-10T10:00:00Z"

    def _lot(self, systeme="sms_gateway"):
        return {"systeme": systeme, "compte_id": None, "espace_id": None, "now": self.now,
                "passe_id": None, "auteurs": {}, "creees": set(), "groupes": {}, "canaux": {},
                "rattachement": {}, "sans_rattachement": {}, "touches": set(),
                "regles_suivi": [], "matrice": [], "adresses_titulaire": set(),
                "telephones_titulaire": set()}

    def test_ordre_identifiants_et_nature_auteur(self):
        self.assertEqual(
            collecte._identifiants("A@Example.Test", "cid-1", "app-1", "+33 6 39 98 01 02", "sms:+33639980102"),
            [("compte_id", "cid-1"), ("application_id", "app-1"), ("mail", "a@example.test"),
             ("telephone", "+33639980102"), ("messagerie_id", "sms:+33639980102")],
        )
        # Non-normalizable numbers produce no phone identity and stay machine when no other id exists
        self.assertEqual(collecte._identifiants(None, None, telephone="3639"), [])
        self.assertEqual(collecte._identifiants(None, None, telephone="BANKALERT"), [])
        self.assertEqual(collecte.nature_auteur("3639", None, None, telephone="3639"), "machine")
        self.assertEqual(collecte.nature_auteur("BANKALERT", None, None, telephone="BANKALERT"), "machine")
        # Valid phone or messagerie_id -> human (so incoming SMS/WhatsApp wakes up normally)
        self.assertEqual(collecte.nature_auteur("Nadia Essai", None, None, telephone="+33 6 39 98 01 02"), "humain")
        self.assertEqual(collecte.nature_auteur("Nadia Essai", None, None, messagerie_id="wa:998877@lid"), "humain")

    def test_meme_numero_meme_fiche_meme_nom_sans_numero_pas_de_fusion(self):
        lot = self._lot()
        with depot.transaction(self.con):
            pid1, cree1, nat1 = collecte.rattacher_auteur(
                self.con, lot, "Nadia Essai", None, None, self.now,
                telephone="+33 6 39 98 01 02", messagerie_id="sms:+33639980102",
            )
            pid2, cree2, nat2 = collecte.rattacher_auteur(
                self.con, lot, "Nadia E.", None, None, self.now,
                telephone="00 33 (0)6.39.98.01.02",
            )
            # Same display name without a phone/id -> never merged to pid1
            pid_nom_seul, cree3, _ = collecte.rattacher_auteur(
                self.con, lot, "Nadia Essai", None, None, self.now,
                telephone="3639",
            )
            # Same display name with a DIFFERENT phone -> distinct person card
            pid_autre, cree4, _ = collecte.rattacher_auteur(
                self.con, lot, "Nadia Essai", None, None, self.now,
                telephone="+33 6 39 98 01 99", messagerie_id="sms:+33639980199",
            )
        self.assertTrue(cree1)
        self.assertFalse(cree2)
        self.assertEqual((pid1, nat1, nat2), (pid2, "humain", "humain"))
        self.assertIsNone(pid_nom_seul)
        self.assertFalse(cree3)
        self.assertTrue(cree4)
        self.assertNotEqual(pid_autre, pid1)

    def test_rattacher_membres_messagerie_id_jamais_compte_id(self):
        lot = self._lot("whatsapp")
        with depot.transaction(self.con):
            cid = depot.inserer(self.con, "canal", {
                "systeme": "whatsapp", "type": "chat_1a1",
                "ref_externe": "wa:33639980102@s.whatsapp.net", "titre": "Nadia Essai",
            })
            collecte.rattacher_membres(self.con, lot, cid, [{
                "nom": "Nadia Essai", "telephone": "+33 6 39 98 01 02",
                "messagerie_id": "wa:33639980102@s.whatsapp.net",
            }], self.now, canal_type="chat_1a1")
        cm = depot.un(self.con, "SELECT * FROM canal_membre WHERE canal_id=?", (cid,))
        self.assertEqual(cm["ref_compte"], "wa:33639980102@s.whatsapp.net")
        self.assertIsNotNone(cm["personne_id"])
        # messagerie_id MUST NEVER be written as type='compte_id'
        ids = depot.tous(self.con, "SELECT type, valeur FROM identite WHERE personne_id=?", (cm["personne_id"],))
        types = {r["type"]: r["valeur"] for r in ids}
        self.assertNotIn("compte_id", types)
        self.assertEqual(types.get("telephone"), "+33639980102")
        self.assertEqual(types.get("messagerie_id"), "wa:33639980102@s.whatsapp.net")
        # membres.ligne_du_membre matches by messagerie_id
        self.assertEqual(
            membres.ligne_du_membre([cm], {"nom": "Autre Nom", "messagerie_id": "wa:33639980102@s.whatsapp.net"})["id"],
            cm["id"],
        )

    def test_commande_person_identity_add_phone(self):
        with depot.transaction(self.con):
            p1 = depot.inserer(self.con, "personne", {"slug": "nadia-essai", "nom": "Nadia Essai", "nature": "humain"})
            p2 = depot.inserer(self.con, "personne", {"slug": "claire-essai", "nom": "Claire Essai", "nature": "humain"})
        ctx = Contexte(None, par="assistant", maintenant=lambda: self.now)
        r1 = services_identites.identite_ajouter(self.con, {"personne": str(p1), "telephone": "+33 (0)6 39 98 01 02"}, ctx)
        self.assertEqual((r1["systeme"], r1["type"], r1["valeur"], r1["cree"]), ("visum", "telephone", "+33639980102", True))
        # Idempotent on same person
        r2 = services_identites.identite_ajouter(self.con, {"personne": "nadia-essai", "telephone": "0033639980102"}, ctx)
        self.assertEqual((r2["id"], r2["cree"], r2["valeur"]), (r1["id"], False, "+33639980102"))
        # Refused if held by another person
        with self.assertRaises(ErreurUsage) as e:
            services_identites.identite_ajouter(self.con, {"personne": str(p2), "telephone": "+33639980102"}, ctx)
        self.assertEqual(e.exception.code_erreur, "deja_existant")
        # Invalid phone refused
        with self.assertRaises(ErreurUsage):
            services_identites.identite_ajouter(self.con, {"personne": str(p2), "telephone": "3639"}, ctx)
        # CLI parser accepts English surface `person identity-add <person> --phone <n>`
        ns = cli.construire_parseur(cli.charger_commandes()).parse_args(
            ["person", "identity-add", "nadia-essai", "--phone", "+33639980102"]
        )
        self.assertEqual((ns._nom, ns.personne, ns.telephone), ("personne identite-ajouter", "nadia-essai", "+33639980102"))


if __name__ == "__main__":
    unittest.main()
