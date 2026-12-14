"""Pure unit tests for closing proposed burst messages on send and backfill (no database, no server, no network)."""
import configparser
import contextlib
import io
import unittest
from unittest.mock import ANY, patch

from assistant import (
    cli,
    config,
    connecteurs,
    paroles,
    services_envoi as se,
    services_envoi_reprise as ser,
    services_mail as sm,
    services_preflight as sp,
    services_qualification,
    services_regles as sr,
    sortie,
)
from assistant.connecteurs import registre
from assistant.erreurs import ErreurUsage
from assistant.noyau import depot, mail as mp, regles


NOW = "2026-12-08T12:00:00Z"


class _FakeCon:
    def __init__(self):
        self.executed = []

    def execute(self, sql, params=()):
        self.executed.append((sql, params))


def _ctx():
    conf = configparser.ConfigParser()
    conf.read_dict(config.DEFAUTS)
    return cli.Contexte(conf, par="assistant", maintenant=lambda: NOW)


def _msg(mid, recu_le, statut="propose", emetteur="autrui", auteur=5, de_titulaire=0, canal_id=10):
    return {
        "id": mid,
        "canal_id": canal_id,
        "recu_le": recu_le,
        "emetteur": emetteur,
        "statut": statut,
        "auteur_personne_id": auteur,
        "de_titulaire": de_titulaire,
    }


def _envoi(eid, *, proposition_id=None, message_id=None, canal_id=10, type_="message",
           simule=0, http=201, ref_message="g-1", le="2026-12-08T10:10:00Z"):
    return {
        "id": eid,
        "proposition_id": proposition_id,
        "message_id": message_id,
        "canal_id": canal_id,
        "type": type_,
        "simule": simule,
        "http": http,
        "ref_message": ref_message,
        "le": le,
    }


class TestRaisonEtExtraction(unittest.TestCase):
    def test_raison_rafale_envoi_format(self):
        self.assertEqual(regles.raison_rafale_envoi(42), "burst_of_send #42")

    def test_proposition_id_de_raison_handles_en_and_fr(self):
        self.assertEqual(regles.proposition_id_de_raison("proposal #7"), 7)
        self.assertEqual(regles.proposition_id_de_raison("proposal #7 (burst)"), 7)
        self.assertEqual(regles.proposition_id_de_raison("proposition #12"), 12)
        self.assertEqual(regles.proposition_id_de_raison("proposition #12 (rafale)"), 12)
        self.assertIsNone(regles.proposition_id_de_raison("envoi #5"))
        self.assertIsNone(regles.proposition_id_de_raison("wakeup_closed"))
        self.assertIsNone(regles.proposition_id_de_raison(""))
        self.assertIsNone(regles.proposition_id_de_raison(None))


class TestMessagesRafaleEnvoi(unittest.TestCase):
    def test_selects_earlier_proposed_messages_covered_by_proposal_en_and_fr(self):
        msgs = [
            _msg(103, "2026-12-08T10:02:00Z", statut="envoye"),
            _msg(101, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose"),
        ]
        for r1, r2 in (
            ("proposal #7 (burst)", "proposal #7 (burst)"),
            ("proposition #7 (rafale)", "proposition #7 (rafale)"),
        ):
            statuts = [
                {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": r1},
                {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": r2},
            ]
            self.assertEqual(
                regles.messages_rafale_envoi(103, msgs, proposition_ids=[7], statuts_proposes=statuts),
                [101, 102],
            )

    def test_works_even_after_later_owner_or_assistant_replies(self):
        msgs = [
            _msg(101, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose"),
            _msg(103, "2026-12-08T10:02:00Z", statut="envoye"),
            _msg(104, "2026-12-08T10:05:00Z", statut="clos", emetteur="assistant", auteur=None),
            _msg(105, "2026-12-08T11:00:00Z", statut="clos"),
            _msg(106, "2026-12-08T11:05:00Z", statut="clos", emetteur="titulaire", auteur=None, de_titulaire=1),
        ]
        statuts = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": "proposition #7 (rafale)"},
            {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": "proposition #7 (rafale)"},
        ]
        self.assertEqual(
            regles.messages_rafale_envoi(103, msgs, proposition_ids=[7], statuts_proposes=statuts),
            [101, 102],
        )

    def test_group_chat_ignores_other_authors_proposed_messages(self):
        msgs = [
            _msg(101, "2026-12-08T10:00:00Z", statut="propose", auteur=5),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose", auteur=6),
            _msg(103, "2026-12-08T10:02:00Z", statut="envoye", auteur=5),
        ]
        statuts = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
            {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": "proposal #8"},
        ]
        self.assertEqual(
            regles.messages_rafale_envoi(103, msgs, proposition_ids=[7], statuts_proposes=statuts),
            [101],
        )

    def test_never_touches_non_proposed_statuses(self):
        msgs = [
            _msg(101, "2026-12-08T10:00:00Z", statut="clos"),
            _msg(102, "2026-12-08T10:01:00Z", statut="a_repondre"),
            _msg(103, "2026-12-08T10:02:00Z", statut="nouveau"),
            _msg(104, "2026-12-08T10:03:00Z", statut="ignore"),
            _msg(105, "2026-12-08T10:04:00Z", statut="envoye"),
            _msg(106, "2026-12-08T10:05:00Z", statut="propose"),
            _msg(107, "2026-12-08T10:06:00Z", statut="envoye"),
        ]
        statuts = [
            {"id": i, "message_id": mid, "le": "2026-12-08T10:07:00Z", "raison": "proposal #7 (burst)"}
            for i, mid in enumerate((101, 102, 103, 104, 105, 106), 1)
        ]
        self.assertEqual(
            regles.messages_rafale_envoi(107, msgs, proposition_ids=[7], statuts_proposes=statuts),
            [106],
        )

    def test_respects_exact_and_other_proposal_ownership(self):
        msgs = [
            _msg(101, "2026-12-08T10:00:00Z", statut="nouveau"),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose"),
            _msg(103, "2026-12-08T10:02:00Z", statut="envoye"),
        ]
        statuts = [
            {"id": 1, "message_id": 102, "le": "2026-12-08T10:01:30Z", "raison": "proposal #6"},
        ]
        self.assertEqual(
            regles.messages_rafale_envoi(103, msgs, proposition_ids=[7], statuts_proposes=statuts),
            [],
        )

    def test_latest_proposal_on_message_wins(self):
        msgs = [
            _msg(101, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(102, "2026-12-08T10:01:00Z", statut="envoye"),
        ]
        statuts = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:02:00Z", "raison": "proposal #7 (burst)"},
            {"id": 2, "message_id": 101, "le": "2026-12-08T10:05:00Z", "raison": "proposal #9"},
        ]
        self.assertEqual(
            regles.messages_rafale_envoi(102, msgs, proposition_ids=[7], statuts_proposes=statuts),
            [],
        )

    def test_untagged_proposed_fallback_stops_at_previous_reply(self):
        msgs = [
            _msg(100, "2026-12-08T09:50:00Z", statut="propose"),
            _msg(101, "2026-12-08T09:55:00Z", statut="clos", emetteur="titulaire", auteur=None, de_titulaire=1),
            _msg(102, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(103, "2026-12-08T10:01:00Z", statut="envoye"),
        ]
        self.assertEqual(regles.messages_rafale_envoi(103, msgs, proposition_ids=[7], statuts_proposes=[]), [102])

    def test_inclure_cible_option(self):
        msgs = [
            _msg(101, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose"),
        ]
        statuts = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:02:00Z", "raison": "proposal #7 (burst)"},
            {"id": 2, "message_id": 102, "le": "2026-12-08T10:02:00Z", "raison": "proposal #7"},
        ]
        self.assertEqual(
            regles.messages_rafale_envoi(102, msgs, proposition_ids=[7], statuts_proposes=statuts, inclure_cible=False),
            [101],
        )
        self.assertEqual(
            regles.messages_rafale_envoi(102, msgs, proposition_ids=[7], statuts_proposes=statuts, inclure_cible=True),
            [101, 102],
        )

    def test_never_closes_message_reproposed_after_send_open_or_decided(self):
        msgs = [
            _msg(101, "2026-10-29T09:00:00Z", statut="propose"),
            _msg(102, "2026-10-29T09:01:00Z", statut="propose"),
            _msg(103, "2026-10-29T09:02:00Z", statut="propose"),
        ]
        for etat_nouveau in ("ouverte", "decidee"):
            propositions = [
                {"id": 15, "message_id": 103, "canal_id": 10, "etat": "envoyee", "cree_le": "2026-10-29T09:50:00Z"},
                {"id": 47, "message_id": 103, "canal_id": 10, "etat": etat_nouveau, "cree_le": "2026-11-20T09:00:00Z"},
                {"id": 48, "message_id": 102, "canal_id": 10, "etat": etat_nouveau, "cree_le": "2026-11-20T09:05:00Z"},
            ]
            statuts = [
                {"id": 1, "message_id": 101, "le": "2026-10-29T09:50:00Z", "raison": "proposal #15 (burst)"},
                {"id": 2, "message_id": 102, "le": "2026-10-29T09:50:00Z", "raison": "proposal #15 (burst)"},
                {"id": 3, "message_id": 103, "le": "2026-10-29T09:50:00Z", "raison": "proposal #15"},
                {"id": 4, "message_id": 103, "le": "2026-11-20T09:00:00Z", "raison": "proposal #47"},
                {"id": 5, "message_id": 102, "le": "2026-11-20T09:05:00Z", "raison": "proposal #48"},
            ]
            self.assertEqual(
                regles.messages_rafale_envoi(
                    103,
                    msgs,
                    proposition_ids=[15, 47, 48],
                    statuts_proposes=statuts,
                    inclure_cible=True,
                    propositions=propositions,
                    envoi_le="2026-10-29T10:00:00Z",
                ),
                [101],
            )


class TestPlanRattrapageRafales(unittest.TestCase):
    def test_plans_chat_and_mail_bursts_and_ignores_unsent_or_invalid_sends(self):
        envois = [
            _envoi(40, proposition_id=7, message_id=103, canal_id=10, type_="message", http=201),
            _envoi(41, proposition_id=None, message_id=203, canal_id=20, type_="mail", http=202),
            _envoi(42, proposition_id=10, message_id=302, canal_id=30, type_="message", simule=1, http=200),
            _envoi(43, proposition_id=11, message_id=304, canal_id=30, type_="message", http=None, ref_message=None),
            _envoi(44, proposition_id=12, message_id=306, canal_id=30, type_="reaction", http=200),
            _envoi(45, proposition_id=13, message_id=308, canal_id=30, type_="message", http=400),
        ]
        propositions = [
            {"id": 7, "message_id": 103, "canal_id": 10, "etat": "envoyee"},
            {"id": 8, "message_id": 110, "canal_id": 10, "etat": "decidee"},    # decided but not sent yet
            {"id": 9, "message_id": 203, "canal_id": 20, "etat": "decidee"},    # sent via mail reply without --proposal
            {"id": 10, "message_id": 302, "canal_id": 30, "etat": "ouverte"},
            {"id": 11, "message_id": 304, "canal_id": 30, "etat": "decidee"},
            {"id": 12, "message_id": 306, "canal_id": 30, "etat": "envoyee"},
            {"id": 13, "message_id": 308, "canal_id": 30, "etat": "decidee"},
        ]
        messages_par_canal = {
            10: [
                _msg(101, "2026-12-08T10:00:00Z", statut="propose", canal_id=10),
                _msg(102, "2026-12-08T10:01:00Z", statut="propose", canal_id=10),
                _msg(103, "2026-12-08T10:02:00Z", statut="envoye", canal_id=10),
                _msg(109, "2026-12-08T10:20:00Z", statut="propose", canal_id=10),
                _msg(110, "2026-12-08T10:21:00Z", statut="propose", canal_id=10),
            ],
            20: [
                _msg(201, "2026-12-08T10:00:00Z", statut="propose", canal_id=20),
                _msg(202, "2026-12-08T10:01:00Z", statut="propose", canal_id=20),
                _msg(203, "2026-12-08T10:02:00Z", statut="envoye", canal_id=20),
            ],
            30: [
                _msg(301, "2026-12-08T10:00:00Z", statut="propose", canal_id=30),
                _msg(302, "2026-12-08T10:01:00Z", statut="propose", canal_id=30),
                _msg(303, "2026-12-08T10:02:00Z", statut="propose", canal_id=30),
                _msg(304, "2026-12-08T10:03:00Z", statut="propose", canal_id=30),
                _msg(305, "2026-12-08T10:04:00Z", statut="propose", canal_id=30),
                _msg(306, "2026-12-08T10:05:00Z", statut="propose", canal_id=30),
                _msg(307, "2026-12-08T10:06:00Z", statut="propose", canal_id=30),
                _msg(308, "2026-12-08T10:07:00Z", statut="propose", canal_id=30),
            ],
        }
        statuts_proposes = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
            {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
            {"id": 3, "message_id": 109, "le": "2026-12-08T10:22:00Z", "raison": "proposal #8 (burst)"},
            {"id": 4, "message_id": 110, "le": "2026-12-08T10:22:00Z", "raison": "proposal #8"},
            {"id": 5, "message_id": 201, "le": "2026-12-08T10:03:00Z", "raison": "proposition #9 (rafale)"},
            {"id": 6, "message_id": 202, "le": "2026-12-08T10:03:00Z", "raison": "proposition #9 (rafale)"},
            {"id": 7, "message_id": 301, "le": "2026-12-08T10:03:00Z", "raison": "proposal #10 (burst)"},
            {"id": 8, "message_id": 303, "le": "2026-12-08T10:04:00Z", "raison": "proposal #11 (burst)"},
            {"id": 9, "message_id": 305, "le": "2026-12-08T10:05:00Z", "raison": "proposal #12 (burst)"},
            {"id": 10, "message_id": 307, "le": "2026-12-08T10:06:00Z", "raison": "proposal #13 (burst)"},
        ]
        plan = regles.plan_rattrapage_rafales(envois, propositions, messages_par_canal, statuts_proposes)
        self.assertEqual(plan, [
            {"message_id": 101, "canal_id": 10, "envoi_id": 40, "proposition_id": 7, "raison": "burst_of_send #40"},
            {"message_id": 102, "canal_id": 10, "envoi_id": 40, "proposition_id": 7, "raison": "burst_of_send #40"},
            {"message_id": 201, "canal_id": 20, "envoi_id": 41, "proposition_id": 9, "raison": "burst_of_send #41"},
            {"message_id": 202, "canal_id": 20, "envoi_id": 41, "proposition_id": 9, "raison": "burst_of_send #41"},
        ])

    def test_idempotent_when_already_closed_and_deduplicates_across_sends(self):
        envois = [
            _envoi(50, proposition_id=7, message_id=102, canal_id=10, le="2026-12-08T10:05:00Z"),
            _envoi(51, proposition_id=8, message_id=103, canal_id=10, le="2026-12-08T10:10:00Z"),
        ]
        propositions = [
            {"id": 7, "message_id": 102, "canal_id": 10, "etat": "envoyee"},
            {"id": 8, "message_id": 103, "canal_id": 10, "etat": "envoyee"},
        ]
        msgs = {
            10: [
                _msg(101, "2026-12-08T10:00:00Z", statut="propose", canal_id=10),
                _msg(102, "2026-12-08T10:01:00Z", statut="envoye", canal_id=10),
                _msg(103, "2026-12-08T10:02:00Z", statut="envoye", canal_id=10),
            ]
        }
        plan = regles.plan_rattrapage_rafales(envois, propositions, msgs, [])
        self.assertEqual(len(plan), 1)
        self.assertEqual(plan[0]["message_id"], 101)
        self.assertEqual(plan[0]["envoi_id"], 51)

        msgs_closed = {10: [dict(m, statut="envoye") for m in msgs[10]]}
        self.assertEqual(regles.plan_rattrapage_rafales(envois, propositions, msgs_closed, []), [])

    def test_reproposed_after_earlier_send_stays_open_while_true_burst_closes(self):
        envois = [
            _envoi(10, proposition_id=11, message_id=401, canal_id=10, le="2026-10-29T10:00:00Z"),
            _envoi(20, proposition_id=21, message_id=502, canal_id=20, le="2026-11-12T11:00:00Z"),
            _envoi(30, proposition_id=31, message_id=601, canal_id=30, le="2026-11-26T10:03:00Z"),
            _envoi(40, proposition_id=41, message_id=701, canal_id=40, le="2026-11-26T10:03:00Z"),
        ]
        propositions = [
            # Channel 10: sent earlier (prop 11), re-proposed weeks later (prop 12 decided, then 13 open)
            {"id": 11, "message_id": 401, "canal_id": 10, "etat": "envoyee", "cree_le": "2026-10-29T09:50:00Z"},
            {"id": 12, "message_id": 401, "canal_id": 10, "etat": "decidee", "cree_le": "2026-11-20T09:00:00Z"},
            {"id": 13, "message_id": 401, "canal_id": 10, "etat": "ouverte", "cree_le": "2026-11-20T09:10:00Z"},
            # Channel 20: true burst of send 20 (earlier message 501 left proposed)
            {"id": 21, "message_id": 502, "canal_id": 20, "etat": "envoyee", "cree_le": "2026-11-12T10:55:00Z"},
            # Channel 30: sent in the morning (prop 31), re-proposed in the afternoon (32 decided, 33 open)
            {"id": 31, "message_id": 601, "canal_id": 30, "etat": "envoyee", "cree_le": "2026-11-26T09:55:00Z"},
            {"id": 32, "message_id": 601, "canal_id": 30, "etat": "decidee", "cree_le": "2026-11-26T14:27:00Z"},
            {"id": 33, "message_id": 601, "canal_id": 30, "etat": "ouverte", "cree_le": "2026-11-26T14:35:00Z"},
            # Channel 40: sent in the morning (prop 41), re-proposed in the afternoon (42 decided, awaiting send)
            {"id": 41, "message_id": 701, "canal_id": 40, "etat": "envoyee", "cree_le": "2026-11-26T09:55:00Z"},
            {"id": 42, "message_id": 701, "canal_id": 40, "etat": "decidee", "cree_le": "2026-11-26T14:27:00Z"},
        ]
        messages_par_canal = {
            10: [_msg(401, "2026-10-29T09:40:00Z", statut="propose", canal_id=10)],
            20: [
                _msg(501, "2026-11-12T10:50:00Z", statut="propose", canal_id=20),
                _msg(502, "2026-11-12T10:51:00Z", statut="envoye", canal_id=20),
            ],
            30: [_msg(601, "2026-11-26T09:40:00Z", statut="propose", canal_id=30)],
            40: [_msg(701, "2026-11-26T09:40:00Z", statut="propose", canal_id=40)],
        }
        statuts_proposes = [
            {"id": 1, "message_id": 401, "le": "2026-10-29T09:50:00Z", "raison": "proposition #11"},
            {"id": 2, "message_id": 401, "le": "2026-11-20T09:00:00Z", "raison": "proposition #12"},
            {"id": 3, "message_id": 401, "le": "2026-11-20T09:10:00Z", "raison": "proposition #13"},
            {"id": 4, "message_id": 501, "le": "2026-11-12T10:55:00Z", "raison": "proposition #21 (rafale)"},
            {"id": 5, "message_id": 502, "le": "2026-11-12T10:55:00Z", "raison": "proposition #21"},
            {"id": 6, "message_id": 601, "le": "2026-11-26T09:55:00Z", "raison": "proposal #31"},
            {"id": 7, "message_id": 601, "le": "2026-11-26T14:27:00Z", "raison": "proposal #32"},
            {"id": 8, "message_id": 601, "le": "2026-11-26T14:35:00Z", "raison": "proposal #33"},
            {"id": 9, "message_id": 701, "le": "2026-11-26T09:55:00Z", "raison": "proposal #41"},
            {"id": 10, "message_id": 701, "le": "2026-11-26T14:27:00Z", "raison": "proposal #42"},
        ]
        plan = regles.plan_rattrapage_rafales(envois, propositions, messages_par_canal, statuts_proposes)
        self.assertEqual(plan, [
            {"message_id": 501, "canal_id": 20, "envoi_id": 20, "proposition_id": 21, "raison": "burst_of_send #20"},
        ])


class TestRafaleDe(unittest.TestCase):
    def test_proposing_on_last_message_still_covers_open_precedents(self):
        metas = [
            _msg(100, "2026-12-08T09:00:00Z", statut="clos"),
            _msg(101, "2026-12-08T10:00:00Z", statut="nouveau"),
            _msg(102, "2026-12-08T10:01:00Z", statut="a_repondre"),
            _msg(103, "2026-12-08T10:02:00Z", statut="nouveau"),
        ]
        par_id = {m["id"]: m for m in metas}
        canal = {"id": 10, "type": "chat_1a1"}
        with patch.object(depot, "tous", return_value=metas), \
             patch.object(se, "_message", side_effect=lambda _con, mid: (par_id[mid], canal)):
            cible, precedents, note = se.rafale_de(None, par_id[103], canal, exact=False)
            self.assertEqual(cible["id"], 103)
            self.assertEqual([m["id"] for m in precedents], [101, 102])
            self.assertIsNone(note)

            cible_ex, precedents_ex, note_ex = se.rafale_de(None, par_id[103], canal, exact=True)
            self.assertEqual(cible_ex["id"], 103)
            self.assertEqual(precedents_ex, [])
            self.assertIsNone(note_ex)

            cible_early, precedents_early, note_early = se.rafale_de(None, par_id[101], canal, exact=False)
            self.assertEqual(cible_early["id"], 103)
            self.assertIn(101, [m["id"] for m in precedents_early])
            self.assertIn(102, [m["id"] for m in precedents_early])
            self.assertIsNotNone(note_early)


class TestCloreRafaleEnvoi(unittest.TestCase):
    def test_writes_sent_with_burst_of_send_reason(self):
        msgs_canal = [
            _msg(101, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose"),
            _msg(103, "2026-12-08T10:02:00Z", statut="envoye"),
        ]
        statuts = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
            {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
        ]
        propositions = [
            {"id": 7, "message_id": 103, "canal_id": 10, "etat": "envoyee", "cree_le": "2026-12-08T10:03:00Z"},
        ]
        etats = []
        with patch.object(depot, "tous", side_effect=[propositions, msgs_canal, statuts]), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: etats.append((a, kw))):
            ids = se.clore_rafale_envoi(None, _ctx(), 10, 103, 55, proposition_id=7, maintenant=NOW)
        self.assertEqual(ids, [101, 102])
        self.assertEqual(
            [(a[3], a[4], kw["par"], kw["raison"], kw["le"]) for a, kw in etats],
            [
                (101, "envoye", "assistant", "burst_of_send #55", NOW),
                (102, "envoye", "assistant", "burst_of_send #55", NOW),
            ],
        )

    def test_skips_burst_message_reproposed_after_send_timestamp(self):
        propositions = [
            {"id": 7, "message_id": 103, "canal_id": 10, "etat": "envoyee", "cree_le": "2026-12-08T10:03:00Z"},
            {"id": 9, "message_id": 102, "canal_id": 10, "etat": "ouverte", "cree_le": "2026-12-08T11:30:00Z"},
        ]
        msgs_canal = [
            _msg(101, "2026-12-08T10:00:00Z", statut="propose"),
            _msg(102, "2026-12-08T10:01:00Z", statut="propose"),
            _msg(103, "2026-12-08T10:02:00Z", statut="envoye"),
        ]
        statuts = [
            {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
            {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
            {"id": 3, "message_id": 102, "le": "2026-12-08T11:30:00Z", "raison": "proposal #9"},
        ]
        etats = []
        with patch.object(depot, "tous", side_effect=[propositions, msgs_canal, statuts]), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: etats.append((a, kw))):
            ids = se.clore_rafale_envoi(
                None, _ctx(), 10, 103, 55, proposition_id=7, maintenant=NOW, envoi_le="2026-12-08T10:05:00Z"
            )
        self.assertEqual(ids, [101])
        self.assertEqual([(a[3], a[4], kw["raison"]) for a, kw in etats], [(101, "envoye", "burst_of_send #55")])


class TestCmdRafaleReprendre(unittest.TestCase):
    def _run(self, args, *, has_proposed=True):
        etats = []

        @contextlib.contextmanager
        def fake_tx(_con):
            yield

        if has_proposed:
            tous_ret = [
                [{"canal_id": 10}],
                [_envoi(40, proposition_id=7, message_id=103, canal_id=10)],
                [{"id": 7, "message_id": 103, "canal_id": 10, "etat": "envoyee", "cree_le": "2026-12-08T10:03:00Z"}],
                [
                    _msg(101, "2026-12-08T10:00:00Z", statut="propose", canal_id=10),
                    _msg(102, "2026-12-08T10:01:00Z", statut="propose", canal_id=10),
                    _msg(103, "2026-12-08T10:02:00Z", statut="envoye", canal_id=10),
                ],
                [
                    {"id": 1, "message_id": 101, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
                    {"id": 2, "message_id": 102, "le": "2026-12-08T10:03:00Z", "raison": "proposal #7 (burst)"},
                ],
            ]
        else:
            tous_ret = [[]]

        with patch.object(depot, "tous", side_effect=tous_ret), \
             patch.object(depot, "transaction", fake_tx), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: etats.append((a, kw))):
            res = se.cmd_rafale_reprendre(None, args, _ctx())
        return res, etats

    def test_dry_run_by_default_and_explicit_flag_write_nothing(self):
        for args in ({}, {"a_sec": True}):
            res, etats = self._run(args)
            self.assertEqual(etats, [])
            en = sortie.traduire(res)
            self.assertTrue(en["dry_run"])
            self.assertEqual(en["total"], 2)
            self.assertEqual(en["closed_messages"], [])
            self.assertEqual([m["message_id"] for m in en["messages"]], [101, 102])
            self.assertEqual(en["messages"][0]["send_id"], 40)
            self.assertEqual(en["messages"][0]["proposal_id"], 7)
            self.assertEqual(en["messages"][0]["reason"], "burst_of_send #40")

    def test_apply_writes_sent_with_burst_of_send_reason(self):
        res, etats = self._run({"appliquer": True})
        self.assertEqual(
            [(a[3], a[4], kw["raison"]) for a, kw in etats],
            [(101, "envoye", "burst_of_send #40"), (102, "envoye", "burst_of_send #40")],
        )
        en = sortie.traduire(res)
        self.assertFalse(en["dry_run"])
        self.assertEqual(en["total"], 2)
        self.assertEqual(en["closed_messages"], [101, 102])

    def test_rejects_dry_run_and_apply_together(self):
        with self.assertRaises(ErreurUsage):
            se.cmd_rafale_reprendre(None, {"a_sec": True, "appliquer": True}, _ctx())

    def test_empty_when_no_proposed_messages(self):
        res, etats = self._run({}, has_proposed=False)
        self.assertEqual(etats, [])
        en = sortie.traduire(res)
        self.assertTrue(en["dry_run"])
        self.assertEqual(en["total"], 0)
        self.assertEqual(en["messages"], [])
        self.assertEqual(en["closed_messages"], [])


class TestBackfillBurstsCli(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.parseur = cli.construire_parseur(cli.charger_commandes())

    def test_parses_default_dry_run_and_apply(self):
        ns0 = self.parseur.parse_args(["message", "backfill-bursts"])
        self.assertEqual(ns0._nom, "message rafale-reprendre")
        self.assertFalse(ns0.a_sec)
        self.assertFalse(ns0.appliquer)

        ns1 = self.parseur.parse_args(["message", "backfill-bursts", "--dry-run"])
        self.assertTrue(ns1.a_sec)
        self.assertFalse(ns1.appliquer)

        ns2 = self.parseur.parse_args(["message", "backfill-bursts", "--apply"])
        self.assertFalse(ns2.a_sec)
        self.assertTrue(ns2.appliquer)

    def test_refuses_french_command_and_options(self):
        for argv in (
            ["message", "rafale-reprendre"],  # old-name
            ["message", "backfill-bursts", "--appliquer"],
            ["message", "backfill-bursts", "--a-sec"],
        ):
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as cm:
                self.parseur.parse_args(argv)
            self.assertEqual(cm.exception.code, 2)


class TestSendPathsCloseBurst(unittest.TestCase):
    def test_delivery_resolve_sent_closes_burst_not_sent_does_not(self):
        envoi = {
            "id": 60, "simule": 0, "ref_message": None, "http": None, "le": "2026-12-08T11:00:00Z",
            "proposition_id": 7, "message_id": 103, "canal_id": 10, "type": "message",
        }

        @contextlib.contextmanager
        def fake_tx(_con):
            yield

        con = _FakeCon()
        with patch.object(depot, "un", side_effect=lambda _c, sql, _p=(): {"id": 3} if "FROM preflight" in sql else envoi), \
             patch.object(services_qualification, "attacher_envoi", return_value={"rappel": "owed"}) as mock_owed, \
             patch.object(depot, "transaction", fake_tx), \
             patch.object(depot, "modifier"), \
             patch.object(depot, "ajouter_etat"), \
             patch.object(se, "clore_rafale_envoi", return_value=[101, 102]) as mock_close:
            res = ser.envoi_resoudre(con, {"id": 60, "issue": "envoye"}, _ctx())
        mock_close.assert_called_once_with(
            con, ANY, 10, 103, 60, 7, NOW, envoi_le="2026-12-08T11:00:00Z"
        )
        self.assertEqual(sortie.traduire(res)["closed_burst_messages"], [101, 102])
        mock_owed.assert_called_once_with(con, ANY, 3, 60, NOW)
        self.assertEqual(sortie.traduire(res)["deferred_qualification"], {"reminder": "owed"})

        con2 = _FakeCon()
        with patch.object(depot, "un", return_value=envoi), \
             patch.object(depot, "transaction", fake_tx), \
             patch.object(depot, "historiser"), \
             patch.object(se, "clore_rafale_envoi") as mock_close2:
            res2 = ser.envoi_resoudre(con2, {"id": 60, "issue": "non_envoye"}, _ctx())
        mock_close2.assert_not_called()
        self.assertNotIn("closed_burst_messages", sortie.traduire(res2))

    def test_cmd_envoyer_closes_burst_on_success_not_on_dry_run(self):
        prop = {"id": 7, "message_id": 103, "canal_id": 10, "texte": "Hello Daniel",
                "etat": "decidee", "action": "propose", "cree_le": "2026-12-08T10:00:00Z"}
        msg = _msg(103, "2026-12-08T09:55:00Z", statut="propose", auteur=2)
        msg.update({"a_pieces": 0, "objet": None, "corps_texte": "ping"})
        canal = {"id": 10, "systeme": "m365", "type": "chat_1a1", "ref_externe": "chat-10", "titre": "Daniel"}
        mode = {"envoi": "proposition", "marque": "ninja", "texte_marque": None,
                "regle_mode_id": None, "mandat_id": None, "explication": []}
        pf = {"id": 1, "etat": "confirme", "cree_le": "2026-12-08T11:55:00Z", "expire_le": "2026-12-08T12:15:00Z"}

        class _Conn:
            def moi(self):
                return {"mail": "owner@example.com"}

            def membres_chat(self, _ref):
                return [{"mail": "daniel@example.com"}, {"mail": "owner@example.com"}]

            def envoyer_chat(self, _ref, _html, html=True, autorisation=None):
                return {"ref_message": "g-sent", "http": 201}

        @contextlib.contextmanager
        def fake_tx(_con):
            yield

        def fake_un(_con, sql, _params=()):
            if "reponse_titulaire" in sql:
                return {"id": 1, "proposition_id": 7, "reponse": "valide_tel_quel", "texte_final": "Hello Daniel", "parole_id": 5}
            if "FROM parole" in sql:
                return {"id": 5, "statut_verif": "verifiee", "source": "declaree", "citation": "ok", "canal_fil": 0, "canal_msg": 0}
            if "FROM personne" in sql:
                return {"est_titulaire": 0}
            return None

        for simuler in (True, False):
            con = _FakeCon()
            with contextlib.ExitStack() as patches:
                mock_close = patches.enter_context(patch.object(se, "clore_rafale_envoi", return_value=[101, 102]))
                mock_owed = patches.enter_context(patch.object(
                    services_qualification, "attacher_envoi", return_value={"rappel": "owed"}))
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
                    patch.object(depot, "un", side_effect=fake_un),
                    patch.object(depot, "tous", return_value=[{"id": 1}]),
                    patch.object(depot, "reglage", return_value="0"),
                    patch.object(depot, "transaction", fake_tx),
                    patch.object(depot, "modifier"),
                    patch.object(depot, "ajouter_etat"),
                    patch.object(depot, "lier"),
                    patch.object(paroles, "verification", return_value="none"),
                    patch.object(registre, "systeme", return_value="m365"),
                    patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2}]),
                    patch.object(sp, "verifier", return_value=(pf, [])),
                    patch.object(sp, "engagement_du_mandat", return_value=False),
                    patch.object(sp, "controle_bouge", return_value={"refus": [], "nouveaux": []}),
                    patch.object(sp, "autorisation_envoi", return_value="AUTH"),
                ):
                    patches.enter_context(cm)
                res = se.cmd_envoyer(con, {"proposition": 7, "preflight": "PF-1", "simuler": simuler}, _ctx())
            if simuler:
                mock_close.assert_not_called()
                mock_owed.assert_not_called()
            else:
                mock_close.assert_called_once_with(con, ANY, 10, 103, 55, 7, NOW)
                mock_owed.assert_called_once()
                self.assertEqual(sortie.traduire(res)["deferred_qualification"], {"reminder": "owed"})
                self.assertEqual(sortie.traduire(res)["closed_burst_messages"], [101, 102])

    def test_mail_reply_closes_burst_on_success_not_on_dry_run(self):
        prop = {"id": 9, "message_id": 203, "canal_id": 20, "etat": "decidee", "action": "propose",
                "texte": "Got it."}
        msg = _msg(203, "2026-12-08T09:55:00Z", statut="propose", auteur=2, canal_id=20)
        msg.update({"ref_message": "m-203", "auteur_mail": "daniel@example.com", "a_pieces": 0, "objet": "Update"})
        canal = {"id": 20, "systeme": "m365", "type": "conversation_mail", "ref_externe": "conv-20",
                 "compte_id": None, "espace_id": None}
        mode = {"envoi": "proposition", "marque": "ninja", "texte_marque": None,
                "regle_mode_id": None, "mandat_id": None, "explication": []}
        pf = {"id": 2, "etat": "confirme", "cree_le": "2026-12-08T11:55:00Z", "expire_le": "2026-12-08T12:15:00Z",
              "mail_operation": "repondre", "destinataires_mail": '{"to": ["daniel@example.com"], "cc": [], "bcc": []}',
              "objet_confirme": "Re: Update", "pieces_jointes": "[]"}

        class _MailConn:
            BROUILLONS = False

            def repondre_mail(self, *_a, **_kw):
                return {"http": 202, "ref_message": "m-sent"}

        @contextlib.contextmanager
        def fake_tx(_con):
            yield

        @contextlib.contextmanager
        def fake_compte(_cfg):
            yield

        def fake_un(_con, sql, _params=()):
            if "FROM personne" in sql:
                return {"est_titulaire": 0}
            if "reponse_titulaire" in sql:
                return {"id": 2, "proposition_id": 9, "reponse": "valide_tel_quel", "parole_id": 6}
            if "FROM parole" in sql:
                return {"id": 6, "statut_verif": "verifiee", "source": "declaree", "citation": "ok", "canal_fil": 0, "canal_msg": 0}
            return None

        detail = {"daniel@example.com": {"adresse": "daniel@example.com", "personne_id": 2, "nom": "Daniel"}}
        for simuler in (True, False):
            con = _FakeCon()
            with contextlib.ExitStack() as patches:
                mock_close = patches.enter_context(patch.object(se, "clore_rafale_envoi", return_value=[201, 202]))
                mock_owed = patches.enter_context(patch.object(
                    services_qualification, "attacher_envoi", return_value={"rappel": "owed"}))
                for cm in (
                    patch.object(sm, "_message_mail", return_value=(msg, canal)),
                    patch.object(sm, "_connecteur_pour", return_value=(_MailConn(), "m365", None)),
                    patch.object(sm, "resoudre_listes", return_value=(["daniel@example.com"], [], detail)),
                    patch.object(sm, "adresses_de_titulaire", return_value=(["owner@example.com"], "example.com")),
                    patch.object(sm, "reglages", return_value=([], [])),
                    patch.object(sm, "inspecter_pieces", return_value=([], {}, [])),
                    patch.object(sm, "mode_mail", return_value=mode),
                    patch.object(sm, "_incertain", return_value=None),
                    patch.object(sm, "_appels_prevus", return_value=[]),
                    patch.object(se, "_proposition", return_value=prop),
                    patch.object(se, "_pieces", return_value=[]),
                    patch.object(se, "_journaliser"),
                    patch.object(se, "_chemin_journal", return_value="/tmp/fake-writes.log"),
                    patch.object(depot, "un", side_effect=fake_un),
                    patch.object(depot, "reglage", return_value="0"),
                    patch.object(depot, "transaction", fake_tx),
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
                    patch.object(connecteurs, "avec_compte", fake_compte),
                ):
                    patches.enter_context(cm)
                args = {
                    "message": 203, "proposition": 9, "to": ["daniel@example.com"],
                    "texte": "Got it.", "preflight": "PF-2", "simuler": simuler,
                }
                res = sm.cmd_mail(con, args, _ctx(), "repondre")
            if simuler:
                mock_close.assert_not_called()
                mock_owed.assert_not_called()
            else:
                mock_close.assert_called_once_with(con, ANY, 20, 203, 77, 9, NOW)
                mock_owed.assert_called_once()
                self.assertEqual(sortie.traduire(res)["deferred_qualification"], {"reminder": "owed"})
                self.assertEqual(sortie.traduire(res)["closed_burst_messages"], [201, 202])


if __name__ == "__main__":
    unittest.main()
