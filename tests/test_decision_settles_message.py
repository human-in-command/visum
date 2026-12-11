"""Pure unit tests: a negative decision on a proposal settles the messages it held (visum#133). No database."""
import types
import unittest
from unittest.mock import patch

from assistant import services_envoi as se
from assistant.noyau import depot, regles

NOW = "2026-12-10T08:00:00Z"


def _s(sid, mid, raison):
    return {"id": sid, "message_id": mid, "le": "2026-12-09T08:00:%02dZ" % sid, "raison": raison}


class TestMessagesOfAProposal(unittest.TestCase):
    def test_target_and_burst_unless_proposed_again(self):
        statuts = [_s(1, 10, "proposal #7"), _s(2, 11, "proposition #7 (rafale)"), _s(3, 12, "proposal #7"),
                   _s(4, 12, "proposal #8"), _s(5, 13, "proposal #6")]
        self.assertEqual(regles.messages_de_proposition(7, 10, statuts), [10, 11])

    def test_target_whose_status_names_no_proposal(self):
        self.assertEqual(regles.messages_de_proposition(7, 10, [_s(1, 10, None)]), [10])
        self.assertEqual(regles.messages_de_proposition(7, 10, [_s(1, 11, None)]), [])

    def test_nothing_waiting(self):
        self.assertEqual(regles.messages_de_proposition(7, None, []), [])


class TestSettle(unittest.TestCase):
    def _run(self, reponse):
        ecrits, ctx = [], types.SimpleNamespace(par="assistant", maintenant=lambda: NOW)
        with patch.object(depot, "tous", return_value=[_s(1, 10, "proposal #7")]), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: ecrits.append((a[3], a[4], kw["raison"],
                                                                                             kw["parole_id"]))):
            ids = se.regler_messages(None, ctx, {"id": 7, "message_id": 10, "canal_id": 1},
                                     *se.STATUT_APRES_DECISION[reponse], 3)
        return ids, ecrits

    def test_no_follow_up_closes(self):
        self.assertEqual(self._run("sans_suite"), ([10], [(10, "clos", "proposal_no_follow_up #7", 3)]))

    def test_refused_goes_back_to_handle(self):
        self.assertEqual(self._run("refuse"), ([10], [(10, "a_repondre", "proposal_refused #7", 3)]))


if __name__ == "__main__":
    unittest.main()
