"""Pure unit tests for showing closures by owner replies in the checkpoint and in `welcome` (visum#80): the selection
since the previous checkpoint, the line in both languages, and the read helpers with `depot` patched (no database, no
server, no network)."""
import os
import unittest
from unittest.mock import patch

from assistant import i18n, services_accueil as sa, services_etat as se
from assistant.noyau import depot, regles

BORNE = "2026-12-08T07:00:00Z"


def _ligne(mid, le, statut="clos", raison=None, **kw):
    return dict({"message_id": mid, "canal_id": 10, "statut": statut, "raison": raison or "covered_by_reply #%d" % (mid + 100),
                 "le": le, "recu_le": "2026-12-08T06:00:00Z", "auteur_nom": "Nadia", "auteur_mail": None,
                 "emetteur": "autrui", "de_titulaire": 0, "canal_titre": "Project review", "canal_type": "chat_1a1"}, **kw)


class _Langue(unittest.TestCase):
    def setUp(self):
        self._env = {k: os.environ.get(k) for k in ("VISUM_LANG", "ASSISTANT_LANG")}
        os.environ.pop("VISUM_LANG", None)
        os.environ.pop("ASSISTANT_LANG", None)
        i18n.reinitialiser()

    def tearDown(self):
        for k, v in self._env.items():
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v
        i18n.reinitialiser()


class TestSelection(unittest.TestCase):
    def test_only_covered_closures_after_the_checkpoint_still_closed(self):
        lignes = [
            _ligne(1, "2026-12-08T09:00:00Z"),
            _ligne(2, "2026-12-08T06:59:00Z"),                                   # before the checkpoint
            _ligne(3, BORNE),                                                    # exactly at it: not since
            _ligne(4, "2026-12-08T08:00:00Z", raison="burst_of_send #9"),        # another closure
            _ligne(5, "2026-12-08T08:30:00Z", statut="a_repondre"),              # reopened
            _ligne(6, "2026-12-08T08:00:00Z"),
            _ligne(7, None),
        ]
        sortie = regles.couverts_depuis(lignes, BORNE)
        self.assertEqual([(r["message_id"], r["couvert_par"]) for r in sortie], [(6, 106), (1, 101)])

    def test_no_bound_keeps_every_covered_closure(self):
        self.assertEqual([r["message_id"] for r in regles.couverts_depuis([_ligne(2, "2026-01-01T00:00:00Z")], None)], [2])

    def test_empty(self):
        self.assertEqual(regles.couverts_depuis(None, BORNE), [])


class TestLine(_Langue):
    def test_nothing_when_zero(self):
        self.assertIsNone(regles.ligne_couverts(0, "2026-12-08T08:00:00+01:00"))

    def test_english(self):
        self.assertEqual(regles.ligne_couverts(3, "2026-12-08T08:00:00+01:00"),
                         "3 message(s) closed by your replies since 2026-12-08T08:00:00+01:00")

    def test_french(self):
        with patch.dict(os.environ, {"VISUM_LANG": "fr"}):
            self.assertEqual(regles.ligne_couverts(2, "2026-12-08T08:00:00+01:00"),
                             "2 message(s) clos par vos réponses depuis 2026-12-08T08:00:00+01:00")


class TestReadHelpers(_Langue):
    def _run(self, lignes, detail=True):
        with patch.object(se, "borne_point", return_value=BORNE), \
             patch.object(depot, "tous", return_value=lignes) as tous:
            r = se.couverts_depuis_point(None, "2026-12-08T12:00:00Z", detail=detail)
        self.tous = tous
        return r

    def test_none_when_nothing_closed(self):
        self.assertIsNone(self._run([]))

    def test_detail_with_conversation_sender_covering_reply_and_reopen_command(self):
        r = self._run([_ligne(1, "2026-12-08T09:00:00Z")])
        self.assertEqual(self.tous.call_args.args[2], ("covered_by_reply #%", BORNE))
        self.assertEqual(r["total"], 1)
        self.assertTrue(r["ligne"].startswith("1 message(s) closed by your replies since "))
        (m,) = r["messages"]
        self.assertEqual((m["id"], m["canal"]["id"], m["canal"]["titre"], m["auteur"], m["couvert_par"], m["raison"]),
                         (1, 10, "Project review", "Nadia", 101, "covered_by_reply #101"))
        self.assertTrue(m["rouvrir"].endswith("message qualify 1 --status to_reply"))

    def test_without_detail(self):
        r = self._run([_ligne(1, "2026-12-08T09:00:00Z")], detail=False)
        self.assertNotIn("messages", r)

    def test_checkpoint_bound_reads_the_previous_checkpoint_cursor(self):
        with patch.object(se, "_curseur", return_value="2026-12-08T07:00:00Z") as curseur, \
             patch.object(depot, "un", return_value={"d": "2026-01-01T00:00:00Z"}):
            self.assertEqual(se.borne_point(None, "2026-12-08T12:00:00Z"), BORNE)
        curseur.assert_called_once_with(None, "assistant", "point_precedent")


class TestWelcome(_Langue):
    def test_line_only_when_something_was_closed(self):
        with patch.object(se, "couverts_depuis_point", return_value=None):
            self.assertEqual(sa._clos_par_reponses(None, "2026-12-08T12:00:00Z"), {})
        with patch.object(se, "couverts_depuis_point", return_value={"ligne": "2 message(s) closed by your replies since X",
                                                                     "total": 2, "depuis_paris": "X"}) as f:
            r = sa._clos_par_reponses(None, "2026-12-08T12:00:00Z")
        self.assertEqual(f.call_args.kwargs, {"detail": False})
        self.assertTrue(r["clos_par_reponses"].startswith("2 message(s) closed by your replies since X"))
        self.assertIn("to-handle --checkpoint", r["clos_par_reponses"])


if __name__ == "__main__":
    unittest.main()
