"""Cases in triage (visum#28): the burst a case opened from a message attaches, the closure cascade, the deadline of a
case waiting for the owner, and the cases section of to-handle. Pure: no database, no server, no network."""
import unittest

from assistant import services_etat as se
from assistant.noyau import dossiers, triage

NADIA, MARC = 11, 12                    # invented people


def _m(mid, recu_le, statut="nouveau", emetteur="autrui", dossier_id=None, de_titulaire=0):
    return {"id": mid, "recu_le": recu_le, "statut": statut, "emetteur": emetteur, "de_titulaire": de_titulaire,
            "dossier_id": dossier_id}


class TestBurst(unittest.TestCase):
    CONVERSATION = [
        _m(1, "2026-12-01T09:00:00Z", statut="clos"),                       # handled long ago
        _m(2, "2026-12-07T09:00:00Z"),
        _m(3, "2026-12-07T09:05:00Z", statut="a_lire"),
        _m(4, "2026-12-07T09:06:00Z", statut="clos", emetteur="titulaire"),   # the owner's reply
        _m(5, "2026-12-07T10:00:00Z", dossier_id=9),                        # already in another active case
        _m(6, "2026-12-08T08:00:00Z", dossier_id=3),                        # in a closed case: joins the new one
        _m(7, "2026-12-08T08:30:00Z", statut="propose"),
    ]

    def test_the_message_and_the_open_burst(self):
        self.assertEqual(dossiers.rafale(self.CONVERSATION, 7, actifs=(9,)), [2, 3, 6, 7])

    def test_the_message_itself_even_when_closed(self):
        self.assertEqual(dossiers.rafale(self.CONVERSATION, 1, actifs=(9,)), [1, 2, 3, 6, 7])

    def test_replies_never_join(self):
        conv = [_m(1, "2026-12-08T09:00:00Z"), _m(2, "2026-12-08T09:01:00Z", emetteur="assistant"),
                _m(3, "2026-12-08T09:02:00Z", emetteur=None, de_titulaire=1)]
        self.assertEqual(dossiers.rafale(conv, 1), [1])


class TestClosureCascade(unittest.TestCase):
    def test_only_open_messages_close(self):
        msgs = [_m(1, "2026-12-08T09:00:00Z", statut="clos"), _m(2, "2026-12-08T09:01:00Z", statut="a_repondre"),
                _m(3, "2026-12-08T08:00:00Z"), _m(4, "2026-12-08T09:03:00Z", statut="envoye")]
        self.assertEqual(dossiers.a_clore(msgs), [3, 2])

    def test_reason_round_trip(self):
        self.assertEqual(dossiers.raison_dossier_clos(12), "case_closed #12")
        self.assertEqual(dossiers.dossier_de_raison("case_closed #12"), 12)
        self.assertIsNone(dossiers.dossier_de_raison("covered_by_reply #12"))
        self.assertIsNone(dossiers.dossier_de_raison(None))

    def test_a_message_closed_with_its_case_reads_case_closed(self):
        m = {"id": 1, "statut": "clos", "statut_par": "agent", "statut_raison": "case_closed #12",
             "emetteur": "autrui", "de_titulaire": 0}
        e = triage.processing_state(m, (), {"canal_type": "chat_1a1"})
        self.assertEqual((e["state"], e["cause"], e["case"]), ("closed", "case_closed", 12))


class TestWaitingOwner(unittest.TestCase):
    def test_due_in_five_working_days_by_default(self):
        # Friday 10:00 local -> the next Friday, same wall time
        self.assertEqual(dossiers.echeance_attente_titulaire("2026-12-04T09:00:00Z"), "2026-12-11T09:00:00Z")
        self.assertEqual(dossiers.echeance_attente_titulaire("2026-12-04T09:00:00Z", 1), "2026-12-07T09:00:00Z")

    def test_due_cases_for_the_checkpoint(self):
        ds = [{"id": 1, "etat": "attente_titulaire", "echeance": "2026-12-07T09:00:00Z"},
              {"id": 2, "etat": "attente_titulaire", "echeance": "2026-12-10T09:00:00Z"},
              {"id": 3, "etat": "ouvert", "echeance": "2026-12-01T09:00:00Z"},
              {"id": 4, "etat": "clos", "echeance": "2026-12-01T09:00:00Z"}]
        self.assertEqual([d["id"] for d in dossiers.dus(ds, "2026-12-08T09:00:00Z")], [1])


class TestCasesSection(unittest.TestCase):
    MAINTENANT = "2026-12-08T09:00:00Z"
    DOSSIERS = [
        {"id": 1, "titre": "Budget", "etat": "attente_titulaire", "echeance": "2026-12-11T09:00:00Z"},
        {"id": 2, "titre": "Offsite", "etat": "ouvert", "echeance": "2026-12-01T09:00:00Z"},
        {"id": 3, "titre": "Renewal", "etat": "attente_tiers", "echeance": None},
        {"id": 4, "titre": "Quiet", "etat": "ouvert", "echeance": None},
        {"id": 5, "titre": "Done", "etat": "clos", "echeance": "2026-12-01T09:00:00Z"},
    ]

    def test_one_line_per_case_that_needs_a_look(self):
        s = dossiers.section(self.DOSSIERS, {3: 2}, self.MAINTENANT)
        self.assertEqual([(x["dossier"], x["raisons"], x["nouveaux"]) for x in s],
                         [(2, ["due"], 0), (1, ["waiting_owner"], 0), (3, ["new_messages"], 2)])
        self.assertEqual(s[1]["jours_ouvres"], 3)

    def test_new_messages_come_from_the_shared_list(self):
        paires = [({"id": 1, "dossier_id": 3}, {"state": "to_handle", "cause": "case"}),
                  ({"id": 2, "dossier_id": 3}, {"state": "to_handle", "cause": "case"}),
                  ({"id": 3, "dossier_id": 4}, {"state": "closed", "cause": "case_closed"}),
                  ({"id": 4, "dossier_id": None}, {"state": "to_handle", "cause": "known_sender"})]
        self.assertEqual(se.nouveaux_par_dossier(paires), {3: 2})

    def test_the_public_entry_keeps_its_reasons(self):
        s = dossiers.section(self.DOSSIERS, {}, self.MAINTENANT)
        publique = se._dossier_public(s[0])
        self.assertEqual((publique["dossier"], publique["raisons"], publique["nouveaux"]), (2, ["due"], 0))


if __name__ == "__main__":
    unittest.main()
