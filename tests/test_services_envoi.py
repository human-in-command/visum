import configparser
import contextlib
import io
import os
import sqlite3
import tempfile
import unittest
from contextlib import ExitStack
from unittest.mock import MagicMock, patch

from assistant import cli, config, notification, pont, services_chat, services_envoi as se, services_regles as sr, services_style as ss
from assistant.cli import Contexte
from assistant.noyau import depot, regles

def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`)."""
    return __import__("unittest.mock").mock.patch.dict(__import__("os").environ, {"VISUM_LANG": "fr"})(fn)



def mode(envoi="proposition", marque="ninja", mandat_id=None):
    return {"envoi": envoi, "marque": marque, "texte_marque": None, "regle_mode_id": 4, "mandat_id": mandat_id,
            "explication": []}


class TestHtml(unittest.TestCase):
    def test_marquee_gras_ligne_vide_puis_texte(self):
        h = se.html_message("Bonjour\n- un\n- deux", "marquee")
        self.assertTrue(h.startswith("<b>\U0001F916 Assistant</b><br><br>Bonjour<ul>"))     # pas de <br> avant une liste
        self.assertIn("<ul><li>un</li><li>deux</li></ul>", h)

    def test_marque_jamais_deux_fois(self):
        marque = regles.marquer_texte("Salut", "marquee")
        h = se.html_message(marque, "marquee")
        self.assertEqual(h.count("Assistant"), 1)

    def test_ninja_inchange_et_echappe(self):
        h = se.html_message("a <b>x</b> & b", "ninja")
        self.assertNotIn("Assistant", h)
        self.assertIn("&lt;b&gt;x&lt;/b&gt; &amp; b", h)

    def test_texte_marque_personnalise(self):
        self.assertTrue(se.html_message("Hop", "marquee", "[bot]").startswith("<b>[bot]</b><br><br>"))


class TestTexte(unittest.TestCase):
    def test_disclaimer_detecte(self):
        self.assertTrue(se.avertissements_texte("En tant qu'assistant, je ne peux pas."))
        self.assertTrue(se.avertissements_texte("Je suis un assistant IA."))
        self.assertEqual(se.avertissements_texte("Bonjour Gaspard,\n\nJe regarde ça demain."), [])

    def test_bloc_compact_long(self):
        self.assertTrue(se.avertissements_texte("mot " * 120))
        self.assertEqual(se.avertissements_texte("mot " * 60 + "\n\n" + "mot " * 60), [])


class TestCible(unittest.TestCase):
    def test_types(self):
        self.assertEqual(se.type_cible("conversation_mail", False), "mail")
        self.assertEqual(se.type_cible("chat_1a1", False), "chat")
        self.assertEqual(se.type_cible("notes", False), "chat")
        self.assertEqual(se.type_cible("chat_groupe", False), "canal_groupe")
        self.assertEqual(se.type_cible("chat_1a1", True), "canal_groupe")
        self.assertIsNone(se.type_cible("agenda", False))
        self.assertIsNone(se.type_cible("canal_equipe", False))

    def test_pieces(self):
        self.assertEqual(se.nb_pieces_non_lues(0, []), 0)
        self.assertEqual(se.nb_pieces_non_lues(1, []), 1)
        self.assertEqual(se.nb_pieces_non_lues(1, [{"lue_le": "2026-10-16T09:00:00Z"}, {"lue_le": None}]), 1)
        self.assertEqual(se.nb_pieces_non_lues(1, [{"lue_le": "2026-10-16T09:00:00Z"}]), 0)

    def test_membres_sans_adresse_sont_inattendus(self):
        vus = se.membres_vus_depuis_connecteur([{"nom": "A", "mail": "a@x.fr"}, {"nom": "Inconnu", "mail": None}])
        self.assertEqual(vus, ["a@x.fr", "Inconnu (sans adresse)"])


class TestControles(unittest.TestCase):
    canal = {"systeme": "m365", "type": "chat_1a1"}

    def test_marque_manuelle_refusee_en_ninja(self):
        r = se.controles_locaux(self.canal, "\U0001F916 Assistant\nSalut", mode(marque="ninja"))
        self.assertEqual([x["code"] for x in r], ["marque_manuelle"])

    def test_marque_manuelle_tolerée_en_marquee(self):
        self.assertEqual(se.controles_locaux(self.canal, "\U0001F916 Assistant\nSalut", mode(marque="marquee")), [])

    def test_canal_non_envoyable(self):
        r = se.controles_locaux({"systeme": "m365", "type": "agenda"}, "x", mode())
        self.assertEqual(r[0]["code"], "canal_non_gere")


class TestDemandeEtRefus(unittest.TestCase):
    def demande(self, **kw):
        base = dict(mode=mode(), auto_suspendu=False, cible="chat", proposition=None, parole=None, mandat=None,
                    mail_titulaire=False, membres_vus=None, membres_attendus=[], termes=[], texte="Bonjour",
                    pieces_non_lues=0, maintenant="2026-10-16T10:00:00Z")
        base.update(kw)
        return se.assembler_demande(**base)

    def codes(self, d):
        return sorted(r["code"] for r in regles.controler_envoi(d))

    def test_proposition_absente(self):
        self.assertEqual(self.codes(self.demande()), ["proposition_absente"])

    def test_tous_les_refus_ensemble(self):
        d = self.demande(mode=mode("jamais"), cible="canal_groupe", membres_vus=["a@x.fr", "intrus@x.fr"],
                         membres_attendus=["a@x.fr"], termes=["secret"], texte="un secret", pieces_non_lues=2)
        c = self.codes(d)
        for attendu in ("mode_jamais", "membre_inattendu", "terme_interdit", "pieces_non_lues"):
            self.assertIn(attendu, c)

    def test_proposition_validee_sur_parole_verifiee(self):
        d = self.demande(proposition={"etat": "decidee", "parole_id": 3, "reponse": "valide_tel_quel"},
                         parole={"statut_verif": "verifiee"})
        self.assertEqual(self.codes(d), [])

    def test_auto_suspendu_et_mandat_sans_parole(self):
        d = self.demande(mode=mode("auto", "marquee", 2), auto_suspendu=True,
                         mandat={"etat": "actif", "parole_id": None})
        self.assertEqual(self.codes(d), ["auto_suspendu", "mandat_sans_parole"])

    def test_mandat_expire(self):
        d = self.demande(mode=mode("auto", "marquee", 2),
                         mandat={"etat": "actif", "parole_id": 1, "expire_le": "2026-10-01T00:00:00Z",
                                 "parole_statut": "verifiee"})
        self.assertEqual(self.codes(d), ["mandat_inactif"])

    def test_mail_hors_titulaire(self):
        d = self.demande(cible="mail", proposition={"etat": "decidee", "reponse": "valide_tel_quel"},
                         parole={"statut_verif": "verifiee"})
        self.assertEqual(self.codes(d), ["mail_hors_titulaire"])


class TestSurchargeMarque(unittest.TestCase):
    def test_sans_option_ou_identique(self):
        self.assertEqual(se.surcharge_marque(None, None, {}, "marquee"), (None, [], None))
        self.assertEqual(se.surcharge_marque(None, None, {"marque": "ninja"}, "ninja"), (None, [], None))

    def test_vers_marquee_libre(self):
        self.assertEqual(se.surcharge_marque(None, None, {"marque": "marquee"}, "ninja"), ("marquee", [], None))

    @_en_francais
    def test_vers_ninja_exige_la_parole(self):
        conf = configparser.ConfigParser()
        conf.read_dict(config.DEFAUTS)          # accord déclaré (défaut) : vide, il est refusé avant toute écriture
        choisie, refus, pid = se.surcharge_marque(None, Contexte(conf), {"marque": "ninja"}, "marquee")
        self.assertEqual(choisie, "ninja")
        self.assertEqual([r["code"] for r in refus], ["parole_absente"])
        self.assertIn("surcharge", refus[0]["raison"])
        self.assertIsNone(pid)


class TestRedaction(unittest.TestCase):
    def test_ligne_journal_format_ancien_sans_contenu(self):
        l = se.ligne_journal("2026-10-16T09:59:04Z", "teams-chat", "Canal\tx", "fil 10 msg 41", "bonjour")
        self.assertEqual(l, "2026-10-16 09:59:04Z\tteams-chat\tCanal x\tfil 10 msg 41\t7 car.\n")
        self.assertNotIn("bonjour", l)

    @_en_francais
    def test_compte_rendu(self):
        m = {"id": 2, "titre": "Canal auto"}
        t = se.composer_compte_rendu(9, m, "Canal", "Hugo", {"corps_texte": "Coût ?"}, "Réponse", "2026-10-16T10:00:00Z")
        self.assertIn("Envoi automatique #9", t)
        self.assertIn("mandate revoke 2", t)

    def test_apercu_tronque(self):
        self.assertEqual(len(se.apercu("a " * 300, 50)), 50)

    def test_journal_ecriture_reel_dans_dossier_temporaire(self):
        with tempfile.TemporaryDirectory() as d:
            os.environ["ASSISTANT_ECRITURES_LOG"] = os.path.join(d, "x", "log")
            try:
                self.assertTrue(se._chemin_journal().startswith(d))
            finally:
                del os.environ["ASSISTANT_ECRITURES_LOG"]


class TestMarquerCanalChaud(unittest.TestCase):
    NOW = "2026-10-16T09:00:00Z"

    def setUp(self):
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        depot.migrer(self.con)
        self.conf = configparser.ConfigParser()
        self.conf.read_dict(config.DEFAUTS)

    def tearDown(self):
        self.con.close()

    def _creer_canal(self, type_, ref, chaud=None):
        cur = self.con.execute(
            "INSERT INTO canal (systeme, type, ref_externe, titre, chaud_jusqu_a) VALUES ('m365', ?, ?, 'Test', ?)",
            (type_, ref, chaud),
        )
        return cur.lastrowid

    def _chaud(self, cid):
        return depot.un(self.con, "SELECT chaud_jusqu_a FROM canal WHERE id=?", (cid,))["chaud_jusqu_a"]

    def test_chat_1a1_et_groupe_marques_chauds_avec_duree_configuree(self):
        self.conf.set("collecte", "conversation_minutes", "20")
        ctx = Contexte(self.conf)
        c1 = self._creer_canal("chat_1a1", "19:one@unq.gbl.spaces")
        c2 = self._creer_canal("chat_groupe", "19:grp@thread.v2")
        se.marquer_canal_chaud(self.con, ctx, c1, self.NOW)
        se.marquer_canal_chaud(self.con, ctx, c2, self.NOW)
        self.assertEqual(self._chaud(c1), "2026-10-16T09:20:00Z")
        self.assertEqual(self._chaud(c2), "2026-10-16T09:20:00Z")

    def test_ne_raccourcit_pas_une_fenetre_deja_plus_longue(self):
        ctx = Contexte(self.conf)
        cid = self._creer_canal("chat_1a1", "19:long@unq.gbl.spaces", chaud="2026-10-16T09:45:00Z")
        se.marquer_canal_chaud(self.con, ctx, cid, self.NOW)
        self.assertEqual(self._chaud(cid), "2026-10-16T09:45:00Z")

    def test_mail_equipe_notes_non_modifies(self):
        ctx = Contexte(self.conf)
        for i, t in enumerate(("conversation_mail", "canal_equipe", "notes")):
            cid = self._creer_canal(t, "ref-%d" % i)
            se.marquer_canal_chaud(self.con, ctx, cid, self.NOW)
            self.assertIsNone(self._chaud(cid))


class TestProposerSansCarte(unittest.TestCase):
    """Pure unit tests: `propose` and `chat propose` never post a card to the owner (no DB, no network)."""

    def _conf(self, notif_mode):
        c = configparser.ConfigParser()
        c.read_dict(config.DEFAUTS)
        c.set("notification", "mode", notif_mode)
        if notif_mode == "bridge":
            c.set("bridge", "cmd", "/usr/local/bin/my-bridge")
            c.set("bridge", "owner_channel", "10")
            c.set("bridge", "owner_author", "claire@bridge")
        return c

    def test_propose_reply_never_posts_card(self):
        msg = {"id": 42, "canal_id": 7, "auteur_nom": "Nadia", "auteur_personne_id": 2,
               "recu_le": "2026-12-08T10:00:00Z", "corps_texte": "Can you confirm?",
               "a_pieces": 0, "sujet_id": None, "statut": "a_repondre"}
        canal = {"id": 7, "type": "chat_1a1", "titre": "Nadia", "ref_externe": "chat-nadia", "espace_id": 1}

        for notif_mode in ("bridge", "notes"):
            ctx = Contexte(self._conf(notif_mode), par="assistant")
            ctx.maintenant = lambda: "2026-12-08T10:05:00Z"
            stored = {}

            def fake_inserer(_con, table, valeurs, **_kw):
                stored[table] = dict(valeurs)
                return 12

            def fake_un(_con, sql, _params=()):
                if "FROM proposition WHERE id" in sql:
                    return dict(id=12, **stored.get("proposition", {}))
                return None

            with ExitStack() as stack:
                stack.enter_context(patch.object(se, "_message", return_value=(msg, canal)))
                stack.enter_context(patch.object(se, "rafale_de", return_value=(msg, [], None)))
                stack.enter_context(patch.object(se, "_mode", return_value=mode()))
                stack.enter_context(patch.object(se, "reactions_titulaire", return_value=[]))
                stack.enter_context(patch.object(se, "_pieces", return_value=[]))
                stack.enter_context(patch.object(se, "_destinataires", return_value="Nadia"))
                stack.enter_context(patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2, "groupes": []}]))
                stack.enter_context(patch.object(ss, "verifier_ton", return_value=None))
                stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
                stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
                stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
                stack.enter_context(patch.object(depot, "ajouter_etat"))
                stack.enter_context(patch.object(notification, "ecrire_notes", side_effect=AssertionError("must not write notes")))
                stack.enter_context(patch.object(pont, "ask", side_effect=AssertionError("must not call bridge ask")))
                out = se.cmd_proposer(
                    None,
                    {"message": 42, "texte": "Yes, confirmed.", "jugement": "non", "raison": "needs owner review"},
                    ctx,
                )

            self.assertIsNone(out["bridge"], notif_mode)
            self.assertNotIn("notes", out, notif_mode)
            self.assertEqual(out["proposition"]["id"], 12)
            self.assertEqual(out["mode"]["envoi"], "proposition")

    def test_chat_propose_never_posts_card(self):
        personne = {"id": 3, "nom": "Marc"}
        canal = {"id": 9, "type": "chat_1a1", "titre": "Marc", "ref_externe": "chat-marc", "espace_id": 1}

        for notif_mode in ("bridge", "notes"):
            ctx = Contexte(self._conf(notif_mode), par="assistant")
            ctx.maintenant = lambda: "2026-12-08T10:05:00Z"
            stored = {}

            def fake_inserer(_con, table, valeurs, **_kw):
                stored[table] = dict(valeurs)
                return 19

            def fake_un(_con, sql, _params=()):
                if "FROM proposition WHERE id" in sql:
                    return dict(id=19, **stored.get("proposition", {}))
                return None

            with ExitStack() as stack:
                stack.enter_context(patch.object(services_chat, "cible_proposer",
                                                 return_value=([personne], canal, {"pseudo": False, "groupe": False, "canal": canal})))
                stack.enter_context(patch.object(services_chat, "mode_personnes", return_value=mode()))
                stack.enter_context(patch.object(services_chat, "rendu_resolution", return_value={"mode": "reutilise"}))
                stack.enter_context(patch.object(ss, "verifier_ton", return_value=None))
                stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
                stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
                stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
                stack.enter_context(patch.object(notification, "ecrire_notes", side_effect=AssertionError("must not write notes")))
                stack.enter_context(patch.object(pont, "ask", side_effect=AssertionError("must not call bridge ask")))
                out = se.cmd_proposer(
                    None,
                    {"personne": ["Marc"], "texte": "Hello Marc.", "jugement": "non", "raison": "first message"},
                    ctx,
                )

            self.assertIsNone(out["bridge"], notif_mode)
            self.assertNotIn("notes", out, notif_mode)
            self.assertEqual(out["proposition"]["id"], 19)
            self.assertEqual(out["nouveau_chat"], {"mode": "reutilise"})

    def test_propose_cli_rejects_removed_no_bridge_option(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        with contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit) as e:
                parseur.parse_args(["propose", "42", "--text", "ok", "--judgment", "no", "--reason", "r", "--no-bridge"])
        self.assertEqual(e.exception.code, 2)


if __name__ == "__main__":
    unittest.main()
