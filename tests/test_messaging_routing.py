"""Pure unit tests for messaging targeting (`cible_messagerie`, `choisir_compte`), multi-account routing,
`ENVOI_PAR_CANAL`, `TEXTE_BRUT`/`TEXTE_MAX`, `refus_envoi`, `ErreurEnvoiIncertain` reservation lock,
and `sms_gateway` / `whatsapp` stubs. Offline, in-memory SQLite, zero network."""
import configparser
import os
import sqlite3
import tempfile
import types
import unittest
from unittest.mock import patch

from assistant import cli, coffre, config, connecteurs, erreurs, i18n
from assistant import services_chat, services_envoi as se, services_preflight as sp
from assistant.cli import Contexte
from assistant.connecteurs import base, gmessages as stub_gm, registre, sms_gateway as stub_sms, whatsapp as stub_wa
from assistant.erreurs import ErreurExterne, Refus
from assistant.noyau import chat, depot, telephone


def _base_memoire():
    con = sqlite3.connect(":memory:", isolation_level=None)
    con.row_factory = sqlite3.Row
    con.execute("PRAGMA foreign_keys=ON")
    depot.migrer(con)
    return con


def _faux_connecteur(nom, prefixe, *, texte_max=1600, envoi_ferme=None, envoyer_fn=None,
                     nouveau_fn=None, membres=None, lire_chat_fn=None):
    m = types.ModuleType("faux_" + nom)
    m.NOM = nom
    m.LIBELLE = nom.upper()
    m.PREFIXE = prefixe
    m.ENVOI_PAR_CANAL = True
    m.TEXTE_BRUT = True
    m.TEXTE_MAX = texte_max
    for fn in base.FONCTIONS_CONTRAT:
        setattr(m, fn, lambda *a, **k: {})
    m.moi = lambda: {"mail": None, "adresses": [], "compte_id": None, "telephone": "+33639980000", "nom": "Owner"}
    m.lire_chat = lire_chat_fn or (lambda ref, apres=None, top=20: [])
    m.membres_chat = lambda ref: list(membres if membres is not None else [
        {"nom": "Nadia Essai", "telephone": "+33639980102", "messagerie_id": "%s:+33639980102" % prefixe}
    ])
    m.refus_envoi = lambda: envoi_ferme
    m.appels_prevus = lambda cible: [{"methode": "POST", "chemin": "/%s/send" % prefixe, "cible": cible["utilisateur"]}]
    m.envoyer_chat = envoyer_fn or (lambda ref, texte, html=True, *, autorisation=None: {
        "ref_message": "%s-msg-1" % prefixe, "http": 200, "html": html, "texte": texte,
    })
    m.envoyer_nouveau_chat = nouveau_fn or (lambda ref_p, cible, texte, *, autorisation=None: {
        "chat_id": cible["ref_externe"], "ref_message": "%s-new-1" % prefixe, "http": 200,
        "membres": [{"nom": "Nadia Essai", "telephone": "+33639980102", "messagerie_id": cible["ref_externe"]}],
    })
    return m


class TestCibleMessagerieEtChoixCompte(unittest.TestCase):
    def setUp(self):
        telephone.configurer("")
        i18n.configurer("en")
        self.addCleanup(telephone.configurer, "")
        self.addCleanup(i18n.reinitialiser)

    def test_cible_messagerie_sms(self):
        c = chat.cible_messagerie([{"type": "telephone", "valeur": "+33639980102"}], "sms")
        self.assertEqual((c["utilisateur"], c["par"], c["ref_externe"], c["refus"]),
                         ("+33639980102", "telephone", "sms:+33639980102", None))
        # Missing phone (even with mail or wa id) -> refusal
        c_vide = chat.cible_messagerie([
            {"type": "mail", "valeur": "nadia@example.test"},
            {"type": "messagerie_id", "valeur": "wa:33639980102@s.whatsapp.net"},
        ], "sms")
        self.assertIsNone(c_vide["utilisateur"])
        self.assertIsNotNone(c_vide["refus"])
        # Multiple phones -> refusal
        c_dup = chat.cible_messagerie([
            {"type": "telephone", "valeur": "+33639980102"},
            {"type": "telephone", "valeur": "+33639980103"},
        ], "sms")
        self.assertIsNone(c_dup["utilisateur"])
        self.assertIsNotNone(c_dup["refus"])

    def test_cible_messagerie_whatsapp(self):
        # Unique wa: messagerie_id wins over phone
        c_wa = chat.cible_messagerie([
            {"type": "telephone", "valeur": "+33639980102"},
            {"type": "messagerie_id", "valeur": "wa:99887766@lid"},
        ], "wa")
        self.assertEqual((c_wa["utilisateur"], c_wa["par"], c_wa["ref_externe"], c_wa["refus"]),
                         ("99887766@lid", "messagerie_id", "wa:99887766@lid", None))
        # Derived from unique phone when no wa: id exists
        c_tel = chat.cible_messagerie([{"type": "telephone", "valeur": "+33639980102"}], "wa")
        self.assertEqual((c_tel["utilisateur"], c_tel["par"], c_tel["ref_externe"], c_tel["refus"]),
                         ("33639980102@s.whatsapp.net", "telephone", "wa:33639980102@s.whatsapp.net", None))
        # Multiple wa: ids -> refusal
        c_dup_wa = chat.cible_messagerie([
            {"type": "messagerie_id", "valeur": "wa:111@s.whatsapp.net"},
            {"type": "messagerie_id", "valeur": "wa:222@s.whatsapp.net"},
        ], "wa")
        self.assertIsNone(c_dup_wa["utilisateur"])
        self.assertIsNotNone(c_dup_wa["refus"])
        # Multiple phones and no wa: -> refusal
        c_dup_tel = chat.cible_messagerie([
            {"type": "telephone", "valeur": "+33639980102"},
            {"type": "telephone", "valeur": "+33639980103"},
        ], "wa")
        self.assertIsNone(c_dup_tel["utilisateur"])
        self.assertIsNotNone(c_dup_tel["refus"])
        # Nothing -> refusal
        self.assertIsNotNone(chat.cible_messagerie([], "wa")["refus"])

    def test_cible_messagerie_gmessages(self):
        c = chat.cible_messagerie([{"type": "telephone", "valeur": "+33639980102"}], "gm")
        self.assertEqual((c["utilisateur"], c["par"], c["ref_externe"], c["refus"]),
                         ("+33639980102", "telephone", "gm:+33639980102", None))
        # Missing phone -> refusal (even with gm: or mail)
        c_vide = chat.cible_messagerie([{"type": "mail", "valeur": "nadia@example.test"}], "gm")
        self.assertIsNone(c_vide["utilisateur"])
        self.assertIsNotNone(c_vide["refus"])
        # Multiple phones -> refusal
        c_dup = chat.cible_messagerie([
            {"type": "telephone", "valeur": "+33639980102"},
            {"type": "telephone", "valeur": "+33639980103"},
        ], "gm")
        self.assertIsNone(c_dup["utilisateur"])
        self.assertIsNotNone(c_dup["refus"])

    def test_wa_ne_rentre_jamais_dans_cible_connecteur(self):
        c = chat.cible_connecteur([
            {"type": "messagerie_id", "valeur": "wa:33639980102@s.whatsapp.net"},
            {"type": "messagerie_id", "valeur": "sms:+33639980102"},
            {"type": "telephone", "valeur": "+33639980102"},
        ])
        self.assertIsNone(c["utilisateur"])
        self.assertIsNotNone(c["refus"])

    def test_choisir_compte_tous_les_cas(self):
        # --account wins when it can reach
        self.assertEqual(chat.choisir_compte("sms-perso", "m365-pro", ["sms-perso", "wa-perso"]),
                         {"compte": "sms-perso", "refus": None})
        # --account refused when it cannot reach
        r_imp = chat.choisir_compte("wa-perso", "m365-pro", ["sms-perso"])
        self.assertIsNone(r_imp["compte"])
        self.assertIn("wa-perso", r_imp["refus"])
        # Default wins when no --account and default reaches (existing behavior unchanged)
        self.assertEqual(chat.choisir_compte(None, "m365-pro", ["sms-perso", "wa-perso"]),
                         {"compte": "m365-pro", "refus": None})
        # Unique other wins when default cannot reach
        self.assertEqual(chat.choisir_compte(None, None, ["sms-perso"]),
                         {"compte": "sms-perso", "refus": None})
        # Multiple others without default -> refusal listing them (never arbitrary)
        r_mult = chat.choisir_compte(None, None, ["sms-perso", "wa-perso"])
        self.assertIsNone(r_mult["compte"])
        self.assertIn("sms-perso", r_mult["refus"])
        self.assertIn("wa-perso", r_mult["refus"])
        # None reaches without --account -> None/None (caller reports identity refusal)
        self.assertEqual(chat.choisir_compte(None, None, []), {"compte": None, "refus": None})


class TestStubsEtCoffre(unittest.TestCase):
    def test_stubs_tiennent_le_contrat_et_levent_erreur_connecteur(self):
        for nom, mod, pref, tmax in (
            ("sms_gateway", stub_sms, "sms", 1600),
            ("whatsapp", stub_wa, "wa", 4096),
            ("gmessages", stub_gm, "gm", 4096),
        ):
            self.assertIn(nom, registre.INTEGRES)
            self.assertIn(nom, coffre.PROVIDERS)
            self.assertIn(nom, coffre.CLES_APP)
            self.assertEqual(base.manque_au_contrat(mod), [])
            self.assertEqual((mod.NOM, mod.PREFIXE, mod.ENVOI_PAR_CANAL, mod.TEXTE_BRUT, mod.TEXTE_MAX),
                             (nom, pref, True, True, tmax))
        # sms_gateway (#325), whatsapp (#326) et gmessages (#345) sont des connecteurs réels :
        # contrat tenu, droits sans réglages = invalide (plus de boucle bouchon).
        self.assertTrue(stub_sms.CHATS)
        self.assertTrue(stub_wa.CHATS)
        self.assertTrue(stub_gm.CHATS)
        ancien = coffre._source["con"]
        coffre.lier({})
        self.addCleanup(coffre.lier, ancien)
        self.assertIs(stub_sms.droits()["valide"], False)
        self.assertIs(stub_wa.droits()["valide"], False)
        self.assertIs(stub_gm.droits()["valide"], False)
        self.assertEqual(coffre.CLES_APP["sms_gateway"],
                         ("SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD", "SMS_GATEWAY_PHONE", "ENVOI"))
        self.assertEqual(coffre.CLES_APP["whatsapp"],
                         ("WHATSAPP_URL", "WHATSAPP_USER", "WHATSAPP_PASSWORD", "WHATSAPP_DEVICE", "WHATSAPP_PHONE", "ENVOI"))
        self.assertEqual(coffre.CLES_APP["gmessages"],
                         ("GMESSAGES_URL", "GMESSAGES_TOKEN", "GMESSAGES_PHONE", "ENVOI"))


class TestRoutageEtEnvoiMultiComptes(unittest.TestCase):
    def setUp(self):
        self.con = _base_memoire()
        self.addCleanup(self.con.close)
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.now = "2026-12-10T10:00:00Z"
        i18n.configurer("en")
        telephone.configurer("")
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(telephone.configurer, "")
        self.addCleanup(registre.configurer, registre.systeme())
        self.addCleanup(registre.retirer, "sms_gateway")
        self.addCleanup(registre.retirer, "whatsapp")
        ancien_conn = se.CONNECTEUR
        self.addCleanup(setattr, se, "CONNECTEUR", ancien_conn)
        se.CONNECTEUR = None
        self.patch_journal = patch.object(se, "JOURNAL_ECRITURES", os.path.join(self.tmp.name, "ecritures.log"))
        self.patch_journal.start()
        self.addCleanup(self.patch_journal.stop)

        self.conf = configparser.ConfigParser()
        self.conf.read_dict(config.DEFAUTS)
        self.conf.read_string("""
[espace.pro]
nom = Work
categorie = pro
actif = 1

[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.m365-pro]
espace = pro
provider = m365
envoi_mode = direct

[compte.sms-perso]
espace = perso
provider = sms_gateway
envoi_mode = brouillon

[compte.wa-perso]
espace = perso
provider = whatsapp
envoi_mode = brouillon
""")
        with depot.transaction(self.con):
            self.sync = connecteurs.synchroniser_base(self.con, self.conf)
            self.owner_id = depot.inserer(self.con, "personne", {
                "slug": "owner", "nom": "Alex Morgan", "nature": "humain", "est_titulaire": 1,
            })
            self.nadia_id = depot.inserer(self.con, "personne", {
                "slug": "nadia-essai", "nom": "Nadia Essai", "nature": "humain", "est_titulaire": 0,
            })
            self.claire_id = depot.inserer(self.con, "personne", {
                "slug": "claire-essai", "nom": "Claire Essai", "nature": "humain", "est_titulaire": 0,
            })
            depot.versionner(self.con, "identite", {
                "personne_id": self.nadia_id, "systeme": "visum", "type": "telephone", "valeur": "+33639980102",
            }, {}, le=self.now, par="code")
            depot.versionner(self.con, "identite", {
                "personne_id": self.claire_id, "systeme": "visum", "type": "telephone", "valeur": "+33639980103",
            }, {}, le=self.now, par="code")
            depot.versionner(self.con, "confiance", {"personne_id": self.nadia_id},
                             {"niveau": "moyenne", "raison": "known", "source": "dit_titulaire"}, le=self.now, par="code")
            depot.inserer(self.con, "sujet", {"slug": "general", "libelle": "General", "perimetre": "assistant"})
        registre.configurer("m365")
        self.ctx = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)

    def _preparer_canal_et_message_sms(self):
        cpt_sms = self.sync["comptes"]["sms-perso"]
        with depot.transaction(self.con):
            cid = depot.inserer(self.con, "canal", {
                "systeme": "sms_gateway", "type": "chat_1a1", "ref_externe": "sms:+33639980102",
                "titre": "Nadia Essai", "compte_id": cpt_sms["id"], "espace_id": cpt_sms["espace_id"],
                "outil": "sms_gateway",
            })
            depot.inserer(self.con, "canal_membre", {
                "canal_id": cid, "personne_id": self.nadia_id, "nom": "Nadia Essai",
                "attendu": 0, "vu_le": self.now, "ref_compte": "sms:+33639980102",
            })
            mid = depot.inserer(self.con, "message", {
                "canal_id": cid, "ref_message": "sms:in-1", "auteur_personne_id": self.nadia_id,
                "auteur_nom": "Nadia Essai", "de_titulaire": 0, "recu_le": "2026-12-10T09:50:00Z",
                "corps_texte": "Hello?", "a_pieces": 0, "urgence": "aucune", "statut": "nouveau",
            })
        return cid, mid

    def _proposer_et_valider(self, mid, texte):
        prop_res = se.cmd_proposer(self.con, {
            "message": mid, "texte": texte, "jugement": "non", "raison": "ask owner",
        }, self.ctx)
        prop_id = prop_res["proposition"]["id"]
        se.cmd_proposition_decider(self.con, {
            "id": prop_id, "reponse": "valide_tel_quel", "parole": "phone call, 12/10",
        }, self.ctx)
        return prop_id

    def _ouvrir_et_confirmer_pf(self, mid, texte):
        pf_open = sp.cmd_ouvrir(self.con, {
            "message": mid, "destinataire": [str(self.nadia_id)], "sujet": "general",
            "engagement": "non", "action": "message",
        }, self.ctx)
        ref = pf_open["reference"]
        sp.cmd_confirmer(self.con, {"reference": ref, "texte": texte}, self.ctx)
        return ref

    def test_routage_premier_message_refus_ambigu_et_groupe(self):
        registre.enregistrer("sms_gateway", _faux_connecteur("sms_gateway", "sms"))
        registre.enregistrer("whatsapp", _faux_connecteur("whatsapp", "wa"))
        # Both sms-perso and wa-perso reach Nadia (m365-pro does not): ambiguous without --account -> exit 3
        with self.assertRaises(Refus) as e:
            sp.cmd_ouvrir(self.con, {
                "action": "message", "destinataire": [str(self.nadia_id)],
                "sujet": "general", "engagement": "non",
            }, self.ctx)
        self.assertEqual(erreurs.sortie(e.exception.code), 3)
        self.assertIn("sms-perso", e.exception.raison)
        self.assertIn("wa-perso", e.exception.raison)
        # Explicit --account sms-perso succeeds and creates pseudo channel on sms_gateway
        pf = sp.cmd_ouvrir(self.con, {
            "action": "message", "destinataire": [str(self.nadia_id)], "compte": "sms-perso",
            "sujet": "general", "engagement": "non",
        }, self.ctx)
        canal_id = pf["nouveau_chat"]["canal_id"]
        canal = depot.un(self.con, "SELECT * FROM canal WHERE id=?", (canal_id,))
        self.assertEqual(canal["systeme"], "sms_gateway")
        self.assertEqual(canal["compte_id"], self.sync["comptes"]["sms-perso"]["id"])
        # --dry-run uses connector.appels_prevus(cible)
        sp.cmd_confirmer(self.con, {"reference": pf["reference"], "texte": "On my way"}, self.ctx)
        prop_res = se.cmd_proposer(self.con, {
            "personne": [str(self.nadia_id)], "compte": "sms-perso", "texte": "On my way",
            "jugement": "non", "raison": "ask owner",
        }, self.ctx)
        se.cmd_proposition_decider(self.con, {
            "id": prop_res["proposition"]["id"], "reponse": "valide_tel_quel", "parole": "notes 1",
        }, self.ctx)
        sim = se.cmd_envoyer(self.con, {
            "proposition": prop_res["proposition"]["id"], "preflight": pf["reference"], "simuler": True,
        }, self.ctx)
        self.assertEqual(sim["creation_du_chat"]["appels_graph_prevus"][0]["chemin"], "/sms/send")
        # Group creation refused on sms_gateway
        with self.assertRaises(Refus) as eg:
            sp.cmd_ouvrir(self.con, {
                "action": "message", "destinataire": [str(self.nadia_id), str(self.claire_id)],
                "compte": "sms-perso", "sujet": "general", "engagement": "non",
            }, self.ctx)
        self.assertEqual(eg.exception.code, "nouveau_chat_impossible")
        self.assertEqual(erreurs.sortie(eg.exception.code), 3)

    def test_garde_fous_envoi_sans_preflight_texte_different_et_envoi_ferme(self):
        appels = []
        sms_ouvert = _faux_connecteur("sms_gateway", "sms", texte_max=50, envoyer_fn=lambda ref, txt, html=True, *, autorisation=None: (
            appels.append((ref, txt, html)) or {"ref_message": "sms-ok-1", "http": 200}
        ))
        registre.enregistrer("sms_gateway", sms_ouvert)
        _, mid = self._preparer_canal_et_message_sms()
        prop_id = self._proposer_et_valider(mid, "See you at 5")
        ref_pf = self._ouvrir_et_confirmer_pf(mid, "See you at 5")

        # 1. Missing pre-flight -> exit 3
        with self.assertRaises(Refus) as e_pf:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "sans_pont": True}, self.ctx)
        self.assertEqual(erreurs.sortie(e_pf.exception.code), 3)

        # 2. Different text than confirmed pre-flight -> exit 3
        ref_autre = self._ouvrir_et_confirmer_pf(mid, "Different text")
        with self.assertRaises(Refus) as e_txt:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_autre, "sans_pont": True}, self.ctx)
        self.assertEqual(e_txt.exception.code, "preflight_texte_different")
        self.assertEqual(erreurs.sortie(e_txt.exception.code), 3)

        # 3. ENVOI absent (refus_envoi returns reason) -> exit 3
        registre.enregistrer("sms_gateway", _faux_connecteur("sms_gateway", "sms", envoi_ferme="ENVOI=direct required"))
        with self.assertRaises(Refus) as e_ferme:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf, "sans_pont": True}, self.ctx)
        self.assertEqual(erreurs.sortie(e_ferme.exception.code), 3)
        self.assertEqual(appels, [])

        # 4. Plain text send succeeds (html=False) while default connector stays m365
        registre.enregistrer("sms_gateway", sms_ouvert)
        res = se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf, "sans_pont": True}, self.ctx)
        self.assertTrue(res["envoye"])
        self.assertEqual(len(appels), 1)
        self.assertEqual((appels[0][0], appels[0][2]), ("sms:+33639980102", False))
        self.assertIn("See you at 5", appels[0][1])

    def test_canal_autre_systeme_refuse_meme_si_connecteur_par_canal(self):
        # An ENVOI_PAR_CANAL default connector must not open channels belonging to another system.
        sms = _faux_connecteur("sms_gateway", "sms")
        mode = {"marque": "aucune"}
        autre = {"systeme": "m365", "type": "chat_1a1"}
        registre.enregistrer("sms_gateway", sms)
        registre.configurer("sms_gateway")
        refus = se.controles_locaux(autre, "Hello", mode, conn=sms)
        self.assertIn("canal_non_gere", [r["code"] for r in refus])
        propre = {"systeme": "sms_gateway", "type": "chat_1a1"}
        registre.configurer("m365")
        refus = se.controles_locaux(propre, "Hello", mode, conn=sms)
        self.assertNotIn("canal_non_gere", [r["code"] for r in refus])

    def test_texte_brut_refuse_images_et_depassement_texte_max(self):
        registre.enregistrer("sms_gateway", _faux_connecteur("sms_gateway", "sms", texte_max=40))
        _, mid = self._preparer_canal_et_message_sms()
        pf_open = sp.cmd_ouvrir(self.con, {
            "message": mid, "destinataire": [str(self.nadia_id)], "sujet": "general",
            "engagement": "non", "action": "message",
        }, self.ctx)
        # Exceeding TEXTE_MAX -> Refus message_trop_long (exit 3)
        with self.assertRaises(Refus) as e_long:
            sp.cmd_confirmer(self.con, {"reference": pf_open["reference"], "texte": "x" * 60}, self.ctx)
        self.assertEqual(e_long.exception.code, "message_trop_long")
        self.assertEqual(erreurs.sortie(e_long.exception.code), 3)
        # Inline image on TEXTE_BRUT -> Refus image_refusee (exit 3)
        img_path = os.path.join(self.tmp.name, "pic.png")
        with open(img_path, "wb") as f:
            f.write(b"\x89PNG\r\n\x1a\n" + b"\x00" * 32)
        with self.assertRaises(Refus) as e_img:
            sp.cmd_confirmer(self.con, {
                "reference": pf_open["reference"],
                "texte": "Look [image: pic]",
                "inline": ["pic=%s" % img_path],
            }, self.ctx)
        self.assertEqual(e_img.exception.code, "image_refusee")
        self.assertEqual(erreurs.sortie(e_img.exception.code), 3)

    def test_timeout_garde_reservation_et_refuse_second_envoi(self):
        def timeout_send(ref, txt, html=True, *, autorisation=None):
            raise base.ErreurEnvoiIncertain("timed out")
        registre.enregistrer("sms_gateway", _faux_connecteur("sms_gateway", "sms", envoyer_fn=timeout_send))
        _, mid = self._preparer_canal_et_message_sms()
        prop_id = self._proposer_et_valider(mid, "Ping")
        ref_pf = self._ouvrir_et_confirmer_pf(mid, "Ping")

        with self.assertRaises(ErreurExterne) as e:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf, "sans_pont": True}, self.ctx)
        self.assertEqual(e.exception.code_erreur, "ecriture_incertaine")
        # Reservation stays locked in DB (http IS NULL and ref_message IS NULL)
        env = depot.un(self.con, "SELECT * FROM envoi WHERE proposition_id=?", (prop_id,))
        self.assertIsNotNone(env)
        self.assertIsNone(env["http"])
        self.assertIsNone(env["ref_message"])
        # Second send attempt with a fresh preflight is refused (no blind retry)
        ref_pf2 = self._ouvrir_et_confirmer_pf(mid, "Ping")
        with self.assertRaises(Refus) as e2:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf2, "sans_pont": True}, self.ctx)
        self.assertEqual(e2.exception.code, "envoi_deja_reserve")
        self.assertEqual(erreurs.sortie(e2.exception.code), 3)

    def test_connexion_refusee_libere_reservation(self):
        def refused_send(ref, txt, html=True, *, autorisation=None):
            raise base.ErreurConnecteur("connection refused")
        registre.enregistrer("sms_gateway", _faux_connecteur("sms_gateway", "sms", envoyer_fn=refused_send))
        _, mid = self._preparer_canal_et_message_sms()
        prop_id = self._proposer_et_valider(mid, "Ping")
        ref_pf = self._ouvrir_et_confirmer_pf(mid, "Ping")

        with self.assertRaises(base.ErreurConnecteur):
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf, "sans_pont": True}, self.ctx)
        # Reservation freed and pre-flight back to confirmed
        self.assertIsNone(depot.un(self.con, "SELECT id FROM envoi WHERE proposition_id=?", (prop_id,)))
        self.assertEqual(sp.charger(self.con, ref_pf)["etat"], "confirme")

    def test_lire_membres_groupe_par_canal(self):
        wa_conn = _faux_connecteur("whatsapp", "wa", membres=[
            {"nom": "Nadia Essai", "messagerie_id": "wa:33639980102@s.whatsapp.net"},
            {"nom": "Claire Essai", "messagerie_id": "wa:33639980103@s.whatsapp.net"},
        ])
        registre.enregistrer("whatsapp", wa_conn)
        cpt_wa = self.sync["comptes"]["wa-perso"]
        with depot.transaction(self.con):
            cid = depot.inserer(self.con, "canal", {
                "systeme": "whatsapp", "type": "chat_groupe", "ref_externe": "wa:120363000@g.us",
                "titre": "Family", "compte_id": cpt_wa["id"], "espace_id": cpt_wa["espace_id"],
            })
        canal = depot.un(self.con, "SELECT * FROM canal WHERE id=?", (cid,))
        vus, warn = sp.lire_membres_groupe(self.ctx, canal, con=self.con)
        self.assertIsNone(warn)
        self.assertEqual(len(vus), 2)
        self.assertTrue(any("wa:33639980102@s.whatsapp.net" in x for x in vus))


class TestOwnerSelfSend(unittest.TestCase):
    """Owner's own conversation behaves like any other contact: preflight, propose, send (even when empty)."""

    def setUp(self):
        self.con = _base_memoire()
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(telephone.configurer, "")
        self.addCleanup(registre.configurer, registre.systeme())
        self.addCleanup(registre.retirer, "sms_gateway")
        ancien_conn = se.CONNECTEUR
        self.addCleanup(setattr, se, "CONNECTEUR", ancien_conn)
        se.CONNECTEUR = None
        self.patch_journal = patch.object(se, "JOURNAL_ECRITURES", os.path.join(self.tmp.name, "ecritures.log"))
        self.patch_journal.start()
        self.addCleanup(self.patch_journal.stop)

        conf = configparser.ConfigParser()
        conf.read_dict(config.DEFAUTS)
        conf["general"]["data_dir"] = self.tmp.name
        conf["approbation"]["verifier"] = "rien"
        conf["espace.perso"] = {"nom": "Personal", "categorie": "perso", "actif": "1"}
        conf["compte.sms-perso"] = {
            "provider": "sms_gateway", "espace": "perso", "envoi_mode": "brouillon",
            "identifiant": "+33639980000", "device_id": "dev-1",
        }
        now = "2026-11-02T10:00:00Z"
        self.ctx = Contexte(conf, par="assistant", maintenant=lambda: now)
        with depot.transaction(self.con):
            self.sync = connecteurs.synchroniser_base(self.con, conf)
            self.owner_id = depot.inserer(self.con, "personne", {
                "slug": "owner", "nom": "Owner", "nature": "humain", "est_titulaire": 1,
            })
            depot.versionner(self.con, "identite", {
                "personne_id": self.owner_id, "systeme": "visum", "type": "telephone", "valeur": "+33639980000",
            }, {}, le=now, par="code")
            self.other_id = depot.inserer(self.con, "personne", {
                "slug": "nadia", "nom": "Nadia Essai", "nature": "humain", "est_titulaire": 0,
            })
            depot.versionner(self.con, "identite", {
                "personne_id": self.other_id, "systeme": "visum", "type": "telephone", "valeur": "+33639980102",
            }, {}, le=now, par="code")
            depot.inserer(self.con, "sujet", {"slug": "test-self", "libelle": "Test self", "perimetre": "assistant"})
        self.sent = []
        sms_conn = _faux_connecteur(
            "sms_gateway", "sms",
            envoyer_fn=lambda ref, txt, html=True, *, autorisation=None: (
                self.sent.append(("existing", ref, txt)) or {"ref_message": "sms-self-1", "http": 200}
            ),
            nouveau_fn=lambda ref_p, cible, txt, *, autorisation=None: (
                self.sent.append(("new", cible["ref_externe"], txt))
                or {"chat_id": cible["ref_externe"], "ref_message": "sms-self-new-1", "http": 200}
            ),
        )
        registre.enregistrer("sms_gateway", sms_conn)
        registre.configurer("sms_gateway")

    def _open_and_confirm_pf(self, person_id, text):
        opened = sp.cmd_ouvrir(self.con, {
            "destinataire": [str(person_id)], "sujet": "test-self",
            "engagement": "non", "action": "message", "compte": "sms-perso",
        }, self.ctx)
        ref = opened["reference"]
        sp.cmd_confirmer(self.con, {"reference": ref, "texte": text}, self.ctx)
        return ref

    def _propose_and_validate(self, person_id, text):
        prop = se.cmd_proposer(self.con, {
            "personne": str(person_id), "texte": text,
            "jugement": "non", "raison": "owner self-test", "compte": "sms-perso",
        }, self.ctx)
        pid = prop["proposition"]["id"]
        se.cmd_proposition_decider(self.con, {
            "id": pid, "reponse": "valide_tel_quel", "parole": "phone call, 12/10",
        }, self.ctx)
        return pid

    def test_propose_and_send_to_empty_new_self_conversation(self):
        ref_pf = self._open_and_confirm_pf(self.owner_id, "Self test")
        prop_id = self._propose_and_validate(self.owner_id, "Self test")
        res = se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf, "sans_pont": True}, self.ctx)
        self.assertTrue(res["envoye"])
        self.assertEqual(len(self.sent), 1)
        self.assertEqual((self.sent[0][0], self.sent[0][1]), ("new", "sms:+33639980000"))
        self.assertIn("Self test", self.sent[0][2])

    def test_propose_and_send_to_existing_empty_self_conversation(self):
        cpt = self.sync["comptes"]["sms-perso"]
        with depot.transaction(self.con):
            cid = depot.inserer(self.con, "canal", {
                "systeme": "sms_gateway", "type": "chat_1a1", "ref_externe": "sms:+33639980000",
                "titre": "Owner", "compte_id": cpt["id"], "espace_id": cpt["espace_id"],
                "outil": "sms_gateway",
            })
            depot.inserer(self.con, "canal_membre", {
                "canal_id": cid, "personne_id": self.owner_id, "nom": "Owner",
            })
        ref_pf = self._open_and_confirm_pf(self.owner_id, "Ping self")
        prop_id = self._propose_and_validate(self.owner_id, "Ping self")
        res = se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref_pf, "sans_pont": True}, self.ctx)
        self.assertTrue(res["envoye"])
        self.assertEqual(res["canal_id"], cid)
        self.assertEqual(len(self.sent), 1)
        self.assertEqual((self.sent[0][0], self.sent[0][1]), ("existing", "sms:+33639980000"))
        self.assertIn("Ping self", self.sent[0][2])

    def test_guardrails_refuse_missing_or_mismatched_preflight_and_unvalidated_send(self):
        # 1. Preflight opened for another recipient is refused when sending to owner
        other_pf = self._open_and_confirm_pf(self.other_id, "Self test")
        prop_id = self._propose_and_validate(self.owner_id, "Self test")
        with self.assertRaises(Refus) as e:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": other_pf, "sans_pont": True}, self.ctx)
        self.assertEqual(e.exception.code, "preflight_destinataires_differents")
        self.assertEqual(erreurs.sortie(e.exception.code), 3)

        # 2. Direct send without validated proposal is refused
        self_pf = self._open_and_confirm_pf(self.owner_id, "Self test")
        with self.assertRaises(Refus) as e2:
            se.cmd_envoyer(self.con, {
                "personne": str(self.owner_id), "texte": "Self test",
                "preflight": self_pf, "compte": "sms-perso", "sans_pont": True,
            }, self.ctx)
        self.assertEqual(e2.exception.code, "proposition_absente")
        self.assertEqual(erreurs.sortie(e2.exception.code), 3)


if __name__ == "__main__":
    unittest.main()
