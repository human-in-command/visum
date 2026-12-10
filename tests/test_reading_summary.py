"""Reading summary of `to_read` (visum#29): grouping, cap, aging, the weekly review, and the guarantees that the code
never closes a `to_read` on its own. Pure: no database, no server, no network."""
import contextlib
import json
import unittest
from unittest import mock

from assistant import collecte, services_etat as se
from assistant.noyau import lecture, triage

NADIA, MARC, KOFI = 11, 12, 13          # invented people; Nadia and Marc are known


def _m(mid, canal, recu_le, auteur=NADIA, nom="Nadia"):
    return {"id": mid, "canal_id": canal, "recu_le": recu_le, "auteur_personne_id": auteur, "auteur_nom": nom}


def _paires(*messages, state="to_read"):
    return [(m, {"state": state, "cause": "copy"}) for m in messages]


CANAUX = {1: {"titre": "Budget", "type": "conversation_mail", "ref_externe": None},
          2: {"titre": "General", "type": "canal_equipe", "ref_externe": "team-1/19:abc@thread"},
          3: {"titre": "Kofi", "type": "conversation_mail", "ref_externe": None}}


class TestGroups(unittest.TestCase):
    def test_one_group_per_conversation_known_first_then_recent(self):
        paires = _paires(_m(1, 1, "2026-12-07T09:00:00Z"), _m(2, 1, "2026-12-07T10:00:00Z", MARC, "Marc"),
                         _m(3, 2, "2026-12-08T09:00:00Z"), _m(4, 3, "2026-12-08T11:00:00Z", KOFI, "Kofi"))
        paires += [(_m(5, 1, "2026-12-08T12:00:00Z"), {"state": "to_handle", "cause": "known_sender"})]
        g = lecture.grouper(paires, CANAUX, {NADIA, MARC})
        self.assertEqual([x["conversation"] for x in g], [2, 1, 3])         # Kofi is unknown: last
        self.assertEqual(g[1]["ids"], [1, 2])
        self.assertEqual(g[1]["source"], {"senders": ["Nadia", "Marc"]})
        self.assertEqual(g[0]["source"], {"team": "team-1"})


class TestShownAndAging(unittest.TestCase):
    GROUPES = [{"conversation": 1, "ids": [1, 2], "messages": 2}, {"conversation": 2, "ids": [3], "messages": 1}]

    def test_shown_counts_distinct_checkpoints_and_the_least_shown_message(self):
        lignes = [{"id": 1, "apres": json.dumps([1, 2, 3])}, {"id": 2, "apres": json.dumps([1, 3])},
                  {"id": 3, "apres": "not json"}]
        self.assertEqual(lecture.fois_montres(lignes, self.GROUPES), {1: 1, 2: 2})   # message 2 shown once only

    def test_value_is_a_json_array_of_ids(self):
        self.assertEqual(json.loads(lecture.valeur_lecture([3, 1, 3])), [1, 3])

    def test_old_unread_after_two_checkpoints(self):
        s = lecture.synthese(self.GROUPES, {1: 1, 2: 2})
        self.assertEqual([g["conversation"] for g in s["groupes"]], [1])
        self.assertEqual(s["ancien"], {"groupes": 1, "messages": 1})

    def test_at_most_five_groups_then_one_line(self):
        groupes = [{"conversation": i, "ids": [i * 10, i * 10 + 1], "messages": 2} for i in range(1, 8)]
        s = lecture.synthese(groupes, {})
        self.assertEqual(len(s["groupes"]), 5)
        self.assertEqual(s["reste"], {"groupes": 2, "messages": 4})
        self.assertEqual(lecture.ids_montres(s), sorted(i for g in groupes[:5] for i in g["ids"]))


class TestWeeklyReview(unittest.TestCase):
    def test_the_first_checkpoint_of_friday(self):
        self.assertTrue(lecture.est_revue_hebdo("8h", "2026-12-11T07:00:00Z"))     # Friday 8h local
        self.assertFalse(lecture.est_revue_hebdo("13h", "2026-12-11T12:00:00Z"))
        self.assertFalse(lecture.est_revue_hebdo("8h", "2026-12-10T07:00:00Z"))    # Thursday
        self.assertEqual(lecture.prochaine_revue("2026-12-08T09:00:00Z"), "2026-12-11")
        self.assertEqual(lecture.prochaine_revue("2026-12-11T09:00:00Z"), "2026-12-11")

    def test_mute_is_suggested_after_two_earlier_reviews(self):
        anciens = [{"conversation": 1}, {"conversation": 2}]
        self.assertEqual(lecture.suggerer_mute(anciens, {1: 2, 2: 1}), [1])

    def test_seen_per_owner_reads_as_its_own_cause(self):
        m = {"id": 1, "statut": "clos", "statut_par": "agent", "statut_raison": "seen_per_owner", "emetteur": "autrui",
             "de_titulaire": 0}
        e = triage.processing_state(m, (), {"canal_type": "chat_groupe"})
        self.assertEqual((e["state"], e["cause"]), ("closed", "seen_per_owner"))


class _Con:
    """Records the statements `_emettre_plan` runs."""

    def __init__(self):
        self.sql, self.n = [], 100

    def execute(self, sql, params=()):
        self.sql.append((sql, list(params)))
        self.n += 1
        return mock.Mock(lastrowid=self.n, fetchone=lambda: None, fetchall=lambda: [])


class TestNeverClosedByTheCode(unittest.TestCase):
    def test_a_checkpoint_writes_what_it_showed_outside_the_wake_up_links(self):
        con = _Con()
        plan = [{"motif": "point", "message_ids": [], "fusionner_dans": None, "detail": "13h checkpoint"}]
        collecte._emettre_plan(con, plan, None, "2026-12-08T12:00:00Z", "reel", "13h", signer=False,
                               ids_lecture=[7, 5])
        self.assertFalse(any("reveil_message" in s for s, _ in con.sql))
        lecture_rows = [p for s, p in con.sql if s.startswith("INSERT INTO historique") and "lecture" in p]
        self.assertEqual(len(lecture_rows), 1)
        self.assertIn("[5, 7]", lecture_rows[0])

    def test_closing_a_checkpoint_wake_up_without_messages_closes_no_to_read(self):
        reveil = {"id": 9, "motif": "point", "pris_en_compte_le": None, "le": "2026-12-08T12:00:00Z"}
        a_lire = [{"id": 5, "statut": "a_lire"}, {"id": 7, "statut": "nouveau"}]
        ctx = mock.Mock(par="agent", maintenant=lambda: "2026-12-08T13:00:00Z")
        with mock.patch.object(se, "_reveil", return_value=reveil), \
                mock.patch.object(se.depot, "tous", return_value=a_lire), \
                mock.patch.object(se.depot, "modifier"), \
                mock.patch.object(se.depot, "transaction", return_value=contextlib.nullcontext()), \
                mock.patch.object(se, "clore_point", return_value={}), \
                mock.patch.object(se, "_point_du_reveil", return_value="13h"), \
                mock.patch.object(se.services_brief, "regles_du_moment", return_value=([], [])), \
                mock.patch.object(se.services_brief, "reste_a_faire", return_value={}), \
                mock.patch.object(se, "_qualifier_statut_message") as qualifier:
            sortie = se.reveil_clore(object(), {"numero": 9, "suite": "done"}, ctx)
        qualifier.assert_not_called()
        self.assertEqual(sortie["messages_ouverts"], 2)


if __name__ == "__main__":
    unittest.main()
