"""Pure unit tests for messages an owner reply may cover (visum#22, visum#132): the rule (never a closure, never a word),
the wake-ups held back and `message confirm` (no database, no server, no network)."""
import configparser
import contextlib
import unittest
from unittest.mock import patch

from assistant import cli, collecte, config, services_etat as se, services_triage, sortie
from assistant.noyau import depot, regles

NOW = "2026-12-08T12:00:00Z"
NADIA, MARC = 11, 12        # invented people


def _autrui(mid, recu_le, auteur=NADIA, statut="nouveau", **kw):
    return dict({"id": mid, "canal_id": 10, "canal_type": "chat_1a1", "recu_le": recu_le, "emetteur": "autrui",
                 "de_titulaire": 0, "statut": statut, "statut_par": "code", "statut_le": recu_le,
                 "auteur_personne_id": auteur}, **kw)


def _titulaire(mid, recu_le, emetteur="titulaire", **kw):
    return dict({"id": mid, "canal_id": 10, "canal_type": "chat_1a1", "recu_le": recu_le, "emetteur": emetteur,
                 "de_titulaire": 1, "statut": "clos", "statut_par": "code", "statut_le": recu_le,
                 "auteur_personne_id": 1}, **kw)


class TestOldReason(unittest.TestCase):
    def test_closures_written_before_are_still_read(self):
        self.assertEqual(regles.couvrant_de_raison("covered_by_reply #42"), 42)
        self.assertIsNone(regles.couvrant_de_raison("burst_of_send #42"))
        self.assertIsNone(regles.couvrant_de_raison(None))


class TestRule(unittest.TestCase):
    def _c(self, message, reponse, canal_type="chat_1a1", discussion=()):
        return regles.couverture_par_reponse(message, reponse, canal_type, discussion)

    def test_one_to_one_and_mail(self):
        m = _autrui(1, "2026-12-01T10:00:00Z")
        for canal_type in ("chat_1a1", "conversation_mail"):
            self.assertEqual(self._c(m, _titulaire(2, "2026-12-07T09:00:00Z"), canal_type), "owner_reply")
            self.assertEqual(self._c(m, _titulaire(2, "2026-12-08T10:00:00Z"), canal_type), "late_reply")

    def test_group(self):
        m, r = _autrui(1, "2026-12-08T10:00:00Z"), _titulaire(3, "2026-12-08T10:40:00Z")
        autre = _autrui(2, "2026-12-08T10:10:00Z", auteur=MARC)
        for canal_type in ("chat_groupe", "canal_equipe"):
            self.assertEqual(self._c(m, r, canal_type, [m, dict(autre, auteur_personne_id=NADIA), r]), "owner_reply")
            self.assertEqual(self._c(m, r, canal_type, [m, autre, r]), "group_interleaved")
            self.assertEqual(self._c(m, _titulaire(3, "2026-12-08T11:00:00Z"), canal_type), "late_reply")

    def test_agent_messages(self):
        m = _autrui(1, "2026-12-08T10:00:00Z")
        self.assertEqual(self._c(m, _titulaire(2, "2026-12-08T10:05:00Z", emetteur="assistant_presume")),
                         "agent_without_send")
        self.assertIsNone(self._c(m, _titulaire(2, "2026-12-08T10:05:00Z", emetteur="assistant")))
        self.assertEqual(self._c(m, _titulaire(2, "2026-12-08T10:05:00Z", emetteur=None)), "owner_reply")

    def test_not_covered(self):
        r = _titulaire(5, "2026-12-08T10:05:00Z")
        m = _autrui(1, "2026-12-08T10:00:00Z")
        self.assertIsNone(self._c(_autrui(6, "2026-12-08T10:06:00Z"), r))
        self.assertIsNone(self._c(dict(m, statut="clos"), r))
        self.assertIsNone(self._c(_titulaire(1, "2026-12-08T10:00:00Z"), r))
        self.assertIsNone(self._c(m, _autrui(2, "2026-12-08T10:05:00Z")))
        self.assertIsNone(self._c(m, r, "notes"))

    def test_same_time_is_ordered_by_id(self):
        r = _titulaire(2, "2026-12-08T10:00:00Z")
        self.assertEqual(self._c(_autrui(1, "2026-12-08T10:00:00Z"), r), "owner_reply")
        self.assertIsNone(self._c(_autrui(3, "2026-12-08T10:00:00Z"), r))

    def test_a_status_set_after_the_reply_by_the_agent_holds(self):
        r = _titulaire(2, "2026-12-08T10:30:00Z")
        for statut in ("a_repondre", "a_lire", "nouveau"):
            m = _autrui(1, "2026-12-08T10:00:00Z", statut=statut, statut_par="assistant", statut_le="2026-12-08T11:00:00Z")
            self.assertIsNone(self._c(m, r), statut)
            self.assertEqual(self._c(m, _titulaire(3, "2026-12-08T11:30:00Z")), "owner_reply", statut)
            self.assertEqual(self._c(dict(m, statut_par="code"), r), "owner_reply", statut)


class TestWakeups(unittest.TestCase):
    def test_a_message_answered_soon_does_not_wake(self):
        lignes = [_autrui(1, "2026-12-08T10:00:00Z"), _titulaire(2, "2026-12-08T10:05:00Z"),
                  _autrui(3, "2026-12-08T10:06:00Z"),
                  _autrui(4, "2026-12-08T10:00:00Z", canal_id=20)]          # another conversation, not answered
        self.assertEqual(collecte.ids_repondus(lignes, {1, 3, 4}), {1})
        self.assertEqual(collecte.ids_repondus(lignes, {3}), set())

    def test_a_late_reply_holds_nothing_back(self):
        lignes = [_autrui(1, "2026-12-01T10:00:00Z"), _titulaire(2, "2026-12-08T10:05:00Z")]
        self.assertEqual(collecte.ids_repondus(lignes, {1}), set())

    def test_nothing_to_read_without_ids(self):
        with patch.object(depot, "tous") as tous:
            self.assertEqual(collecte.repondus(None, []), set())
        tous.assert_not_called()


class TestConfirm(unittest.TestCase):
    PAIRES = [({"id": 1, "canal_id": 10}, {"state": "to_confirm", "covered_by": 5}),
              ({"id": 2, "canal_id": 10}, {"state": "to_confirm", "covered_by": 6}),
              ({"id": 3, "canal_id": 10}, {"state": "to_handle", "covered_by": None}),       # after the reply
              ({"id": 4, "canal_id": 20}, {"state": "to_confirm", "covered_by": 7})]

    def _run(self, issue):
        conf = configparser.ConfigParser()
        conf.read_dict(config.DEFAUTS)
        ctx, etats = cli.Contexte(conf, par="assistant", maintenant=lambda: NOW), []
        with patch.object(services_triage, "liste", return_value=self.PAIRES), \
             patch.object(depot, "transaction", lambda _con: contextlib.nullcontext()), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: etats.append((a[3], a[4], kw["par"],
                                                                                            kw["raison"]))):
            res = se.message_confirmer(None, {"discussion": 10, "issue": issue}, ctx)
        return sortie.traduire(res), etats

    def test_settled_closes_the_conversation_s_messages(self):
        en, etats = self._run("conclu")
        self.assertEqual(etats, [(1, "clos", "assistant", "settled_by_reply #5"),
                                 (2, "clos", "assistant", "settled_by_reply #6")])
        self.assertEqual((en["conversation"], en["status"], en["total"], en["ids"], en["covered_by"]),
                         (10, "closed", 2, [1, 2], [5, 6]))

    def test_to_reply_keeps_them_to_handle(self):
        en, etats = self._run("a_repondre")
        self.assertEqual(etats, [(1, "a_repondre", "assistant", None), (2, "a_repondre", "assistant", None)])
        self.assertEqual(en["status"], "to_reply")

    def test_cli_names(self):
        ns = cli.construire_parseur(cli.charger_commandes()).parse_args(["message", "confirm", "10", "--outcome", "settled"])
        self.assertEqual((ns._nom, ns.discussion, ns.issue), ("message confirmer", 10, "conclu"))

    def test_the_same_status_is_written_again_only_to_settle(self):
        ctx = cli.Contexte(configparser.ConfigParser(), par="assistant", maintenant=lambda: NOW)
        for etat, attendu in (("to_confirm", True), ("to_handle", False)):
            with patch.object(services_triage, "pourquoi", return_value=[{"state": etat}]), \
                 patch.object(depot, "ajouter_etat") as ecrit:
                r = se._qualifier_statut_message(None, {"id": 1, "statut": "a_repondre"}, "a_repondre", ctx)
            self.assertEqual((r, ecrit.called), (attendu, attendu), etat)


if __name__ == "__main__":
    unittest.main()
