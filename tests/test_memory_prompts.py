"""Deterministic `memory_prompts` reminders (visum#323): pure construction, the read-only service over an
in-memory migrated database, `wakeup close`, and the real `send` / `mail reply` / `mail create` paths (connector
and writes faked). Offline, synthetic fixtures only (invented names, `@example.com` addresses)."""
import configparser
import contextlib
import io
import json
import re
import shlex
import sqlite3
import unittest
from pathlib import Path
from unittest import mock
from unittest.mock import patch

from assistant import cli, config, connecteurs, i18n, paroles, services_envoi as se, services_etat as st
from assistant import services_mail as sm, services_memory_prompts as smp, services_preflight as sp
from assistant import services_qualification, services_regles as sr, sortie
from assistant.cli import Contexte
from assistant.connecteurs import registre
from assistant.noyau import depot, mail as mp, memory_prompts as pur, temps

NOW = "2026-12-08T12:00:00Z"
DEBUT = "2026-12-08T09:55:00Z"
RECENT = "2026-12-08T10:30:00Z"
ANCIEN = "2026-12-01T09:00:00Z"
RACINE = Path(__file__).resolve().parent.parent


def setUpModule():
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


def _ctx():
    conf = configparser.ConfigParser()
    conf.read_dict(config.DEFAUTS)
    return Contexte(conf, par="assistant", maintenant=lambda: NOW)


# ---------------------------------------------------------------- pure construction
class TestPure(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    def test_assembler_orders_omits_and_never_returns_empty(self):
        self.assertEqual(pur.CLES, ("unqualified_people", "durable_facts", "unlinked_topic", "dated_follow_up"))
        bloc = pur.assembler(dated_follow_up=["d"], unqualified_people=["u"], durable_facts=())
        self.assertEqual(list(bloc), ["unqualified_people", "dated_follow_up"])
        self.assertIsNone(pur.assembler())

    def test_lines_carry_person_and_the_exact_commands(self):
        ligne = pur.ligne_non_qualifiee(5, "Nadia Essai", "nadia")
        self.assertIn("person:5", ligne)
        self.assertIn("person trust nadia --level medium --reason", ligne)
        self.assertIn("person fact nadia --attribute owner_link", ligne)
        self.assertIn("--source observed", ligne)
        ligne = pur.ligne_fait_durable(5, "Nadia Essai", "nadia")
        self.assertIn("person:5", ligne)
        self.assertIn("person fact nadia", ligne)
        self.assertIn('note add person:5 "…"', ligne)
        ligne = pur.ligne_sujet_manquant(9)
        self.assertIn("message qualify 9 --topic SLUG", ligne)
        self.assertIn("topic set SLUG", ligne)
        ligne = pur.ligne_sujet_manquant(9, ("budget-test",))
        self.assertIn("budget-test", ligne)
        ligne = pur.ligne_relance(9, "to_reply")
        self.assertIn("message qualify 9 --status to_reply --retry YYYY-MM-DD --todo", ligne)
        ligne = pur.ligne_non_qualifiee_brute("inconnu@example.com")
        self.assertIn("inconnu@example.com", ligne)
        self.assertIn('person add "inconnu@example.com"', ligne)
        self.assertIn("person trust inconnu@example.com", ligne)

    def test_every_suggested_command_parses_with_the_real_parser(self):
        lignes = [pur.ligne_non_qualifiee(5, "Nadia Essai", "nadia"),
                  pur.ligne_non_qualifiee_brute("inconnu@example.com"),
                  pur.ligne_fait_durable(5, "Nadia Essai", "nadia"),
                  pur.ligne_sujet_manquant(9),
                  pur.ligne_sujet_manquant(9, ("budget-test",)),
                  pur.ligne_sujet_preflight(),
                  pur.ligne_relance(9, "to_reply")]
        parseur = cli.construire_parseur(cli.charger_commandes())
        vues = set()
        for ligne in lignes:
            for span in re.findall(r"`([^`]+)`", ligne):
                self.assertTrue(span.startswith(i18n.prog() + " "), span)
                mots = shlex.split(span)[1:]
                with contextlib.redirect_stderr(io.StringIO()):
                    parseur.parse_args(mots)
                vues.add(" ".join(mots[:2]))
        self.assertTrue({"person add", "person trust", "person fact", "note add",
                         "message qualify", "topic set"} <= vues)

    def test_locales_are_symmetric(self):
        en = json.loads((RACINE / "assistant" / "locales" / "en.json").read_text(encoding="utf-8"))
        fr = json.loads((RACINE / "assistant" / "locales" / "fr.json").read_text(encoding="utf-8"))
        self.assertEqual(set(en), set(fr))
        for cle in en:
            if cle.startswith("msg.memory_prompts."):
                self.assertIn(cle, fr)


# ---------------------------------------------------------------- database fixtures
class BaseDB(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        self.addCleanup(self.con.close)
        depot.migrer(self.con)
        self.espace = depot.inserer(self.con, "espace", {"slug": "espace-test", "nom": "Espace test"})
        self.compte = depot.inserer(self.con, "compte",
                                    {"slug": "compte-test", "espace_id": self.espace, "provider": "demo",
                                     "identifiant": "titulaire@example.com"})
        self.titulaire = self._personne("titulaire", "Titulaire", est_titulaire=1)
        self.nadia = self._personne("nadia", "Nadia Essai")
        self.canal_1a1 = self._canal("chat_1a1", "canal-1a1-1", "Echange direct")
        self.canal_mail = self._canal("conversation_mail", "canal-mail-1", "Mails test")
        self.canal_notes = self._canal("notes", "canal-notes-1", "Notes")
        self.ctx = Contexte(configparser.ConfigParser(), maintenant=lambda: NOW)

    def _personne(self, slug, nom, **kw):
        return depot.inserer(self.con, "personne", dict({"slug": slug, "nom": nom}, **kw))

    def _canal(self, type_, ref, titre):
        return depot.inserer(self.con, "canal",
                             {"systeme": "demo", "type": type_, "ref_externe": ref, "titre": titre,
                              "compte_id": self.compte, "espace_id": self.espace})

    def _message(self, canal, ref, auteur=None, sujet=None, **kw):
        valeurs = {"canal_id": canal, "ref_message": ref,
                   "auteur_personne_id": self.nadia if auteur is None else auteur,
                   "auteur_nom": "Nadia Essai", "auteur_mail": "nadia@example.com", "emetteur": "autrui",
                   "recu_le": DEBUT, "corps_texte": "Bonjour, merci de relire.", "statut": "a_repondre"}
        valeurs.update(kw)
        if sujet is not None:
            valeurs["sujet_id"] = sujet
        return depot.inserer(self.con, "message", valeurs)

    def _sujet(self, slug="budget-test"):
        return depot.inserer(self.con, "sujet", {"slug": slug, "libelle": "Budget test"})

    def _qualifier(self, pid, cree_le=RECENT):
        depot.inserer(self.con, "confiance", {"personne_id": pid, "niveau": "moyenne", "valide_du": NOW})
        depot.inserer(self.con, "fait_personne",
                      {"personne_id": pid, "attribut": "fonction", "valeur": "Comptable",
                       "source": "dit_titulaire", "valide_du": NOW, "cree_le": cree_le})

    def _note(self, pid, cree_le):
        return depot.inserer(self.con, "note",
                             {"objet_table": "personne", "objet_id": pid, "texte": "Note test",
                              "valide_du": NOW, "cree_le": cree_le})

    def _reveil(self, messages):
        rid = depot.inserer(self.con, "reveil", {"le": NOW, "agent": "assistant", "motif": "message_entrant"})
        for mid in messages:
            depot.inserer(self.con, "reveil_message", {"reveil_id": rid, "message_id": mid})
        return rid

    def _ligne(self, mid):
        return depot.un(self.con, "SELECT * FROM message WHERE id=?", (mid,))

    def _canal_ligne(self, cid):
        return depot.un(self.con, "SELECT * FROM canal WHERE id=?", (cid,))


class TestPourReveil(BaseDB):
    def test_all_four_categories_in_order(self):
        mid = self._message(self.canal_1a1, "ref-mp-1")
        rid = self._reveil([mid])
        bloc = smp.pour_reveil(self.con, self.ctx, rid, suite="agi")["memory_prompts"]
        self.assertEqual(list(bloc), list(pur.CLES))
        self.assertIn("person:%d" % self.nadia, bloc["unqualified_people"][0])
        self.assertIn("person trust nadia", bloc["unqualified_people"][0])
        self.assertIn("person:%d" % self.nadia, bloc["durable_facts"][0])
        self.assertIn("note add person:%d" % self.nadia, bloc["durable_facts"][0])
        self.assertIn("message qualify %d --topic SLUG" % mid, bloc["unlinked_topic"][0])
        self.assertIn("message qualify %d --status to_reply --retry YYYY-MM-DD --todo" % mid,
                      bloc["dated_follow_up"][0])

    def test_nothing_and_dry_run_and_ignored_prompt_nothing(self):
        mid = self._message(self.canal_1a1, "ref-mp-rien")
        rid = self._reveil([mid])
        self.assertEqual(smp.pour_reveil(self.con, self.ctx, rid, suite="rien"), {})
        self.assertEqual(smp.pour_reveil(self.con, self.ctx, rid, suite="agi", a_sec=True), {})
        self.assertEqual(smp.pour_reveil(self.con, self.ctx, rid, suite="agi", statut_messages="ignore"), {})
        self.assertEqual(smp.pour_reveil(None, self.ctx, rid, suite="agi"), {})

    def test_complete_exchange_prompts_nothing(self):
        sujet = self._sujet()
        self._qualifier(self.nadia)
        mid = self._message(self.canal_1a1, "ref-mp-complet", sujet=sujet,
                            echeance_relance="2026-12-17T09:00:00Z")
        self.assertEqual(smp.pour_reveil(self.con, self.ctx, self._reveil([mid]), suite="agi"), {})

    def test_a_recent_note_alone_settles_the_durable_fact(self):
        self._note(self.nadia, RECENT)
        mid = self._message(self.canal_1a1, "ref-mp-note")
        bloc = smp.pour_reveil(self.con, self.ctx, self._reveil([mid]), suite="agi")["memory_prompts"]
        self.assertIn("unqualified_people", bloc)
        self.assertNotIn("durable_facts", bloc)

    def test_an_old_fact_still_prompts_the_durable_one(self):
        depot.inserer(self.con, "fait_personne",
                      {"personne_id": self.nadia, "attribut": "fonction", "valeur": "Comptable",
                       "source": "dit_titulaire", "valide_du": ANCIEN, "cree_le": ANCIEN})
        mid = self._message(self.canal_1a1, "ref-mp-vieux")
        bloc = smp.pour_reveil(self.con, self.ctx, self._reveil([mid]), suite="agi")["memory_prompts"]
        self.assertIn("durable_facts", bloc)

    def test_an_open_case_with_a_deadline_settles_the_follow_up(self):
        did = depot.inserer(self.con, "dossier",
                            {"titre": "Dossier test", "etat": "ouvert", "echeance": "2026-12-20T09:00:00Z"})
        mid = self._message(self.canal_1a1, "ref-mp-dossier", dossier_id=did)
        bloc = smp.pour_reveil(self.con, self.ctx, self._reveil([mid]), suite="agi")["memory_prompts"]
        self.assertNotIn("dated_follow_up", bloc)


class TestPourEnvoi(BaseDB):
    def test_reply_exchange_has_every_category(self):
        mid = self._message(self.canal_mail, "ref-mp-envoi", statut="envoye")
        sortie_ = smp.pour_envoi(self.con, self.ctx, canal=self._canal_ligne(self.canal_mail),
                                 message=self._ligne(mid), destinataires_ids=[self.nadia])
        bloc = sortie_["memory_prompts"]
        self.assertEqual(list(bloc), list(pur.CLES))
        self.assertIn("--status sent --retry", bloc["dated_follow_up"][0])

    def test_excluding_the_unqualified_avoids_the_deferred_reminder(self):
        mid = self._message(self.canal_1a1, "ref-mp-dedoublonne", statut="envoye")
        sortie_ = smp.pour_envoi(self.con, self.ctx, canal=self._canal_ligne(self.canal_1a1),
                                 message=self._ligne(mid), exclure_non_qualifies=True)
        self.assertNotIn("unqualified_people", sortie_["memory_prompts"])
        self.assertIn("durable_facts", sortie_["memory_prompts"])

    def test_first_message_prompts_the_preflight_topic_but_no_follow_up(self):
        pf = {"id": 1, "sujet_id": None, "cree_le": DEBUT}
        sortie_ = smp.pour_envoi(self.con, self.ctx, canal=self._canal_ligne(self.canal_1a1),
                                 preflight=pf, destinataires_ids=[self.nadia])
        bloc = sortie_["memory_prompts"]
        self.assertIn("unqualified_people", bloc)
        self.assertIn("durable_facts", bloc)
        self.assertIn("topic set SLUG", bloc["unlinked_topic"][0])
        self.assertNotIn("dated_follow_up", bloc)

    def test_raw_address_prompts_its_qualification(self):
        sortie_ = smp.pour_envoi(self.con, self.ctx, canal=self._canal_ligne(self.canal_mail),
                                 destinataires_bruts=["inconnu@example.com"])
        ligne = sortie_["memory_prompts"]["unqualified_people"][0]
        self.assertIn("inconnu@example.com", ligne)
        self.assertIn("person trust inconnu@example.com", ligne)

    def test_simulate_notes_and_missing_pieces_prompt_nothing(self):
        mid = self._message(self.canal_1a1, "ref-mp-simule", statut="envoye")
        canal = self._canal_ligne(self.canal_1a1)
        self.assertEqual(smp.pour_envoi(self.con, self.ctx, canal=canal, message=self._ligne(mid),
                                        simule=True), {})
        self.assertEqual(smp.pour_envoi(self.con, self.ctx, canal=self._canal_ligne(self.canal_notes),
                                        message=self._ligne(mid)), {})
        self.assertEqual(smp.pour_envoi(self.con, self.ctx, canal=None, message=self._ligne(mid)), {})
        self.assertEqual(smp.pour_envoi(None, self.ctx, canal=canal, message=self._ligne(mid)), {})

    def test_complete_exchange_prompts_nothing(self):
        sujet = self._sujet()
        self._qualifier(self.nadia)
        mid = self._message(self.canal_mail, "ref-mp-envoi-complet", sujet=sujet, statut="envoye",
                            echeance_relance="2026-12-17T09:00:00Z")
        self.assertEqual(smp.pour_envoi(self.con, self.ctx, canal=self._canal_ligne(self.canal_mail),
                                        message=self._ligne(mid), destinataires_ids=[self.nadia]), {})


class TestReveilCloreReel(BaseDB):
    def test_acted_close_ends_with_memory_prompts(self):
        mid = self._message(self.canal_1a1, "ref-mp-clore-agi")
        rid = self._reveil([mid])
        sortie_ = st.reveil_clore(self.con, {"numero": rid, "suite": "agi"}, self.ctx)
        self.assertEqual(list(sortie_)[-1], "memory_prompts")
        self.assertEqual(list(sortie.traduire(sortie_))[-1], "memory_prompts")
        self.assertEqual(list(sortie_["memory_prompts"]), list(pur.CLES))

    def test_nothing_ignored_and_dry_run_omit_the_block(self):
        mid = self._message(self.canal_1a1, "ref-mp-clore-rien")
        rid = self._reveil([mid])
        self.assertNotIn("memory_prompts", st.reveil_clore(
            self.con, {"numero": rid, "suite": "rien"}, self.ctx))
        mid2 = self._message(self.canal_1a1, "ref-mp-clore-ignore")
        rid2 = self._reveil([mid2])
        self.assertNotIn("memory_prompts", st.reveil_clore(
            self.con, {"numero": rid2, "suite": "agi", "messages": "ignore"}, self.ctx))
        mid3 = self._message(self.canal_1a1, "ref-mp-clore-sec")
        rid3 = self._reveil([mid3])
        self.assertNotIn("memory_prompts", st.reveil_clore(
            self.con, {"numero": rid3, "suite": "agi", "a_sec": True}, self.ctx))

    def test_a_database_error_only_warns(self):
        mid = self._message(self.canal_1a1, "ref-mp-clore-erreur")
        rid = self._reveil([mid])
        with patch.object(smp, "pour_reveil", side_effect=RuntimeError("boom")):
            sortie_ = st.reveil_clore(self.con, {"numero": rid, "suite": "agi"}, self.ctx)
        self.assertNotIn("memory_prompts", sortie_)
        self.assertTrue(any("memory_prompts" in w for w in self.ctx.avertissements))


# ---------------------------------------------------------------- real send paths (connector faked)
class _FakeCon:
    def __init__(self):
        self.executed = []

    def execute(self, sql, params=()):
        self.executed.append((sql, params))


@contextlib.contextmanager
def _fake_tx(_con):
    yield


@contextlib.contextmanager
def _fake_compte(_cfg):
    yield


def _capture_pour_envoi(capture):
    def faux(_con, _ctx, **kwargs):
        capture.update(kwargs)
        return {"memory_prompts": {"unqualified_people": ["person:2 still to qualify"]}}
    return faux


class TestSendReel(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    def _run_send(self, simuler, owed):
        prop = {"id": 7, "message_id": 103, "canal_id": 10, "texte": "Hello Daniel",
                "etat": "decidee", "action": "propose", "cree_le": "2026-12-08T10:00:00Z"}
        msg = {"id": 103, "canal_id": 10, "recu_le": DEBUT, "emetteur": "autrui", "statut": "propose",
               "auteur_personne_id": 2, "de_titulaire": 0, "a_pieces": 0, "objet": None, "corps_texte": "ping"}
        canal = {"id": 10, "systeme": "m365", "type": "chat_1a1", "ref_externe": "chat-10", "titre": "Daniel"}
        mode = {"envoi": "proposition", "marque": "ninja", "texte_marque": None,
                "regle_mode_id": None, "mandat_id": None, "explication": []}
        pf = {"id": 1, "etat": "confirme", "cree_le": "2026-12-08T11:55:00Z", "expire_le": "2026-12-08T12:15:00Z",
              "sujet_id": None}

        class _Conn:
            def moi(self):
                return {"mail": "owner@example.com"}

            def membres_chat(self, _ref):
                return [{"mail": "daniel@example.com"}, {"mail": "owner@example.com"}]

            def envoyer_chat(self, _ref, _html, html=True, autorisation=None):
                return {"ref_message": "g-sent", "http": 201}

        def fake_un(_con, sql, _params=()):
            if "reponse_titulaire" in sql:
                return {"id": 1, "proposition_id": 7, "reponse": "valide_tel_quel",
                        "texte_final": "Hello Daniel", "parole_id": 5}
            if "FROM parole" in sql:
                return {"id": 5, "statut_verif": "verifiee", "source": "declaree", "citation": "ok",
                        "canal_fil": 0, "canal_msg": 0}
            if "FROM personne" in sql:
                return {"est_titulaire": 0}
            return None

        capture = {}
        con = _FakeCon()
        with contextlib.ExitStack() as patches:
            patches.enter_context(patch.object(smp, "pour_envoi", side_effect=_capture_pour_envoi(capture)))
            patches.enter_context(patch.object(services_qualification, "attacher_envoi",
                                               return_value=owed or None))
            for cm in (
                patch.object(se, "_connecteur", return_value=_Conn()),
                patch.object(se, "_proposition", return_value=prop),
                patch.object(se, "_message", return_value=(msg, canal)),
                patch.object(se, "_mode", return_value=mode),
                patch.object(se, "_types_garde", return_value=set()),
                patch.object(se, "_garde", return_value=(["daniel@example.com"], [])),
                patch.object(se, "_pieces", return_value=[]),
                patch.object(se, "_destinataires", return_value="Daniel"),
                patch.object(se, "_reserver", return_value=(7, 55, False)),
                patch.object(se, "_journaliser"),
                patch.object(se, "_chemin_journal", return_value="/tmp/fake-writes.log"),
                patch.object(se, "marquer_canal_chaud"),
                patch.object(se, "clore_rafale_envoi", return_value=[]),
                patch.object(depot, "un", side_effect=fake_un),
                patch.object(depot, "tous", return_value=[{"id": 1}]),
                patch.object(depot, "reglage", return_value="0"),
                patch.object(depot, "transaction", _fake_tx),
                patch.object(depot, "modifier"),
                patch.object(depot, "ajouter_etat"),
                patch.object(depot, "lier"),
                patch.object(paroles, "verification", return_value="none"),
                patch.object(registre, "systeme", return_value="m365"),
                patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2}]),
                patch.object(sp, "verifier", return_value=(pf, [])),
                patch.object(sp, "charger", return_value=pf),
                patch.object(sp, "engagement_du_mandat", return_value=False),
                patch.object(sp, "controle_bouge", return_value={"refus": [], "nouveaux": []}),
                patch.object(sp, "autorisation_envoi", return_value="AUTH"),
            ):
                patches.enter_context(cm)
            res = se.cmd_envoyer(con, {"proposition": 7, "preflight": "PF-1", "simuler": simuler}, _ctx())
        return res, capture

    def test_real_send_ends_with_memory_prompts(self):
        res, capture = self._run_send(False, owed=None)
        self.assertEqual(list(res)[-1], "memory_prompts")
        self.assertEqual(list(sortie.traduire(res))[-1], "memory_prompts")
        self.assertFalse(capture["exclure_non_qualifies"])

    def test_deferred_contact_excludes_the_unqualified(self):
        res, capture = self._run_send(False, owed={"rappel": "owed", "contacts": [{"personne_id": 2}]})
        self.assertIn("qualification_differee", res)
        self.assertTrue(capture["exclure_non_qualifies"])
        self.assertEqual(list(res)[-1], "memory_prompts")

    def test_deferred_topic_alone_does_not_exclude_the_unqualified(self):
        res, capture = self._run_send(False, owed={"rappel": "owed", "sujets": [{"nom": "New plan"}]})
        self.assertIn("qualification_differee", res)
        self.assertFalse(capture["exclure_non_qualifies"])
        self.assertEqual(list(res)[-1], "memory_prompts")

    def test_simulated_send_prompts_nothing(self):
        res, _capture = self._run_send(True, owed=None)
        self.assertNotIn("memory_prompts", res)


class TestMailReel(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    def test_mail_reply_ends_with_memory_prompts(self):
        prop = {"id": 9, "message_id": 203, "canal_id": 20, "etat": "decidee", "action": "propose",
                "texte": "Got it."}
        msg = {"id": 203, "canal_id": 20, "recu_le": DEBUT, "emetteur": "autrui", "statut": "propose",
               "auteur_personne_id": 2, "de_titulaire": 0, "ref_message": "m-203",
               "auteur_mail": "daniel@example.com", "a_pieces": 0, "objet": "Update"}
        canal = {"id": 20, "systeme": "m365", "type": "conversation_mail", "ref_externe": "conv-20",
                 "compte_id": None, "espace_id": None}
        mode = {"envoi": "proposition", "marque": "ninja", "texte_marque": None,
                "regle_mode_id": None, "mandat_id": None, "explication": []}
        pf = {"id": 2, "etat": "confirme", "cree_le": "2026-12-08T11:55:00Z", "expire_le": "2026-12-08T12:15:00Z",
              "mail_operation": "repondre", "destinataires_mail": '{"to": ["daniel@example.com"], "cc": [], "bcc": []}',
              "objet_confirme": "Re: Update", "pieces_jointes": "[]", "sujet_id": None}

        class _MailConn:
            BROUILLONS = False

            def repondre_mail(self, *_a, **_kw):
                return {"http": 202, "ref_message": "m-sent"}

        def fake_un(_con, sql, _params=()):
            if "FROM personne" in sql:
                return {"est_titulaire": 0}
            if "reponse_titulaire" in sql:
                return {"id": 2, "proposition_id": 9, "reponse": "valide_tel_quel", "parole_id": 6}
            if "FROM parole" in sql:
                return {"id": 6, "statut_verif": "verifiee", "source": "declaree", "citation": "ok",
                        "canal_fil": 0, "canal_msg": 0}
            return None

        detail = {"daniel@example.com": {"adresse": "daniel@example.com", "personne_id": 2, "nom": "Daniel"}}
        capture = {}
        con = _FakeCon()
        with contextlib.ExitStack() as patches:
            patches.enter_context(patch.object(smp, "pour_envoi", side_effect=_capture_pour_envoi(capture)))
            patches.enter_context(patch.object(services_qualification, "attacher_envoi", return_value=None))
            for cm in (
                patch.object(sm, "_message_mail", return_value=(msg, canal)),
                patch.object(sm, "_connecteur_pour", return_value=(_MailConn(), "m365", None)),
                patch.object(sm, "resoudre_listes", return_value=(["daniel@example.com"], [], detail)),
                patch.object(sm, "adresses_de_titulaire", return_value=(["owner@example.com"], "example.com")),
                patch.object(sm, "reglages", return_value=([], [])),
                patch.object(sm, "inspecter_tout", return_value=([], {}, [])),
                patch.object(sm, "mode_mail", return_value=mode),
                patch.object(sm, "_incertain", return_value=None),
                patch.object(sm, "_appels_prevus", return_value=[]),
                patch.object(se, "_proposition", return_value=prop),
                patch.object(se, "_pieces", return_value=[]),
                patch.object(se, "_journaliser"),
                patch.object(se, "_chemin_journal", return_value="/tmp/fake-writes.log"),
                patch.object(se, "clore_rafale_envoi", return_value=[]),
                patch.object(depot, "un", side_effect=fake_un),
                patch.object(depot, "reglage", return_value="0"),
                patch.object(depot, "transaction", _fake_tx),
                patch.object(depot, "inserer", return_value=77),
                patch.object(depot, "modifier"),
                patch.object(depot, "ajouter_etat"),
                patch.object(depot, "lier"),
                patch.object(paroles, "verification", return_value="none"),
                patch.object(registre, "systeme", return_value="m365"),
                patch.object(mp, "verifier_liaison", return_value=[]),
                patch.object(sp, "verifier", return_value=(pf, [])),
                patch.object(sp, "engagement_du_mandat", return_value=False),
                patch.object(sp, "controle_bouge", return_value={"refus": [], "nouveaux": []}),
                patch.object(sp, "autorisation_envoi", return_value="AUTH"),
                patch.object(sp, "consommer"),
                patch.object(connecteurs, "avec_compte", _fake_compte),
            ):
                patches.enter_context(cm)
            res = sm.cmd_mail(con, {"message": 203, "proposition": 9, "to": ["daniel@example.com"],
                                    "texte": "Got it.", "preflight": "PF-2"}, _ctx(), "repondre")
        self.assertEqual(list(res)[-1], "memory_prompts")
        self.assertEqual(capture["destinataires_ids"], [2])
        self.assertFalse(capture["exclure_non_qualifies"])

    def test_mail_create_ends_with_memory_prompts(self):
        canal = {"id": 30, "systeme": "m365", "type": "conversation_mail", "ref_externe": "mail-nouveau",
                 "compte_id": None, "espace_id": None}
        mode = {"envoi": "proposition", "marque": "ninja", "texte_marque": None,
                "regle_mode_id": None, "mandat_id": None, "explication": []}
        pf = {"id": 9, "etat": "confirme", "cree_le": "2026-12-08T11:55:00Z", "expire_le": "2026-12-08T12:15:00Z",
              "mail_operation": "creer",
              "destinataires_mail": '{"to": ["nadia@example.com"], "cc": [], "bcc": []}',
              "objet_confirme": "Hello", "pieces_jointes": "[]", "sujet_id": None}
        parole = {"id": 5, "statut_verif": "declaree", "source": "declaree", "citation": "ok",
                  "canal_fil": 0, "canal_msg": 0}

        class _MailConn:
            BROUILLONS = False

            def creer_mail(self, *_a, **_kw):
                return {"http": 202, "ref_message": "m-new", "verification": None}

        def fake_un(_con, sql, _params=()):
            if "FROM personne" in sql:
                return {"est_titulaire": 0}
            return None

        detail = {"nadia@example.com": {"adresse": "nadia@example.com", "personne_id": 2, "nom": "Nadia Essai"}}
        capture = {}
        con = _FakeCon()
        with contextlib.ExitStack() as patches:
            patches.enter_context(patch.object(smp, "pour_envoi", side_effect=_capture_pour_envoi(capture)))
            patches.enter_context(patch.object(services_qualification, "attacher_envoi", return_value=None))
            for cm in (
                patch.object(sm, "_connecteur_pour", return_value=(_MailConn(), "m365", None)),
                patch.object(sm, "canal_nouveau", return_value=canal),
                patch.object(sm, "resoudre_listes", return_value=(["nadia@example.com"], [], detail)),
                patch.object(sm, "adresses_de_titulaire", return_value=(["owner@example.com"], "example.com")),
                patch.object(sm, "reglages", return_value=([], [])),
                patch.object(sm, "inspecter_tout", return_value=([], {}, [])),
                patch.object(sm, "mode_mail", return_value=mode),
                patch.object(sm, "_incertain", return_value=None),
                patch.object(sm, "_appels_prevus", return_value=[]),
                patch.object(mp, "controler_mail", return_value=[]),
                patch.object(mp, "refus_parole_mail", return_value=[]),
                patch.object(mp, "verifier_liaison", return_value=[]),
                patch.object(paroles, "exiger_ligne", return_value=parole),
                patch.object(paroles, "verification", return_value="none"),
                patch.object(se, "_journaliser"),
                patch.object(se, "_chemin_journal", return_value="/tmp/fake-writes.log"),
                patch.object(depot, "un", side_effect=fake_un),
                patch.object(depot, "reglage", return_value="0"),
                patch.object(depot, "transaction", _fake_tx),
                patch.object(depot, "inserer", return_value=88),
                patch.object(depot, "modifier"),
                patch.object(depot, "ajouter_etat"),
                patch.object(depot, "lier"),
                patch.object(registre, "systeme", return_value="m365"),
                patch.object(sp, "verifier", return_value=(pf, [])),
                patch.object(sp, "engagement_du_mandat", return_value=False),
                patch.object(sp, "autorisation_envoi", return_value="AUTH"),
                patch.object(sp, "consommer"),
                patch.object(connecteurs, "avec_compte", _fake_compte),
            ):
                patches.enter_context(cm)
            res = sm.cmd_mail(con, {"objet": "Hello", "to": ["nadia@example.com"], "texte": "Hi Nadia.",
                                    "preflight": "PF-9", "parole": "notes 1"}, _ctx(), "creer")
        self.assertEqual(list(res)[-1], "memory_prompts")
        self.assertIsNone(capture["message"])
        self.assertEqual(capture["destinataires_ids"], [2])


if __name__ == "__main__":
    unittest.main()
