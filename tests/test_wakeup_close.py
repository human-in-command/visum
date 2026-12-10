"""Pure unit tests for `wakeup close --messages` and `--dry-run` (no database, no server, no network)."""
import contextlib
import io
import unittest
from unittest.mock import patch

from assistant import cli, i18n, services_etat as se, sortie
from assistant.noyau import depot


class _Ctx:
    par = "assistant"

    def maintenant(self):
        return "2026-12-08T12:00:00Z"


class TestSelectionMessagesReveil(unittest.TestCase):
    def test_selects_only_open_messages_of_the_wakeup(self):
        msgs = [
            {"id": 1, "statut": "nouveau"},
            {"id": 2, "statut": "a_lire"},
            {"id": 3, "statut": "a_repondre"},
            {"id": 4, "statut": "propose"},
            {"id": 5, "statut": "envoye"},
            {"id": 6, "statut": "clos"},
            {"id": 7, "statut": "ignore"},
            {"id": 8, "statut": None},
            {"id": 9, "statut": "nouveau"},     # open, but not part of this wake-up
            {"id": 10, "statut": "a_repondre"},  # open, but not part of this wake-up
        ]
        sel = se.selectionner_messages_reveil_ouverts(msgs, ids_reveil=[1, 2, 3, 4, 5, 6, 7, 8])
        self.assertEqual([m["id"] for m in sel], [1, 2, 3, 4])

    def test_skips_messages_already_at_target_status(self):
        msgs = [
            {"id": 11, "statut": "nouveau"},
            {"id": 12, "statut": "a_lire"},
            {"id": 13, "statut": "a_repondre"},
            {"id": 14, "statut": "clos"},
        ]
        sel = se.selectionner_messages_reveil_ouverts(msgs, ids_reveil=[11, 12, 13, 14], statut_cible="a_lire")
        self.assertEqual([m["id"] for m in sel], [11, 13])

    def test_deduplicates_and_handles_empty(self):
        msgs = [
            {"id": None, "statut": "nouveau"},
            {"id": 21, "statut": "nouveau"},
            {"id": 21, "statut": "nouveau"},
            {"id": 22, "statut": "a_lire"},
        ]
        self.assertEqual([m["id"] for m in se.selectionner_messages_reveil_ouverts(msgs)], [21, 22])
        self.assertEqual(se.selectionner_messages_reveil_ouverts([], ids_reveil=[21]), [])
        self.assertEqual(se.selectionner_messages_reveil_ouverts(msgs, ids_reveil=[]), [])


class TestWakeupCloseCli(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.parseur = cli.construire_parseur(cli.charger_commandes())

    def test_parses_messages_and_dry_run(self):
        ns = self.parseur.parse_args(
            ["wakeup", "close", "12", "--follow-up", "nothing", "--messages", "ignored", "--dry-run"]
        )
        self.assertEqual(ns.numero, "12")
        self.assertEqual(ns.suite, "rien")
        self.assertEqual(ns.messages, "ignore")
        self.assertTrue(ns.a_sec)

    def test_accepts_every_message_qualify_status(self):
        for statut_fr in se.STATUTS_MESSAGE:
            statut_en = i18n.nom_en("values", statut_fr)
            ns = self.parseur.parse_args(
                ["wakeup", "close", "7", "--follow-up", "acted", "--messages", statut_en]
            )
            self.assertEqual(ns.messages, statut_fr)

    def test_refuses_unknown_or_french_status(self):
        for bad in ("informational", "handled_by_owner", "ignore", "clos"):
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as cm:
                self.parseur.parse_args(
                    ["wakeup", "close", "7", "--follow-up", "nothing", "--messages", bad]
                )
            self.assertEqual(cm.exception.code, 2)


class TestReveilClore(unittest.TestCase):
    def _run(self, reveil, lignes, args):
        modifies, etats, points = [], [], []

        @contextlib.contextmanager
        def fake_tx(_con):
            yield

        with patch.object(se, "_reveil", return_value=reveil), \
             patch.object(depot, "tous", return_value=lignes), \
             patch.object(se, "_a_confirmer", return_value=False), \
             patch.object(se.services_brief, "regles_du_moment", return_value=([], [])), \
             patch.object(se.services_brief, "reste_a_faire", return_value={}), \
             patch.object(depot, "transaction", fake_tx), \
             patch.object(depot, "modifier", side_effect=lambda *a, **kw: modifies.append((a, kw))), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: etats.append((a, kw))), \
             patch.object(se, "clore_point", side_effect=lambda *a, **kw: points.append((a, kw)) or {"ok": True}):
            res = se.reveil_clore(None, args, _Ctx())
        return res, modifies, etats, points

    def test_without_messages_reports_open_count(self):
        reveil = {"id": 42, "motif": "message_entrant", "pris_en_compte_le": None, "le": "2026-12-08T11:00:00Z"}
        lignes = [
            {"id": 101, "statut": "nouveau"},
            {"id": 102, "statut": "a_lire"},
            {"id": 103, "statut": "ignore"},
            {"id": 104, "statut": "clos"},
        ]
        res, modifies, etats, _ = self._run(reveil, lignes, {"numero": "42", "suite": "rien"})
        self.assertEqual(len(modifies), 1)
        self.assertEqual(etats, [])
        en = sortie.traduire(res)
        self.assertEqual(en, {"wakeup": 42, "follow_up": "nothing", "open_messages": 2})

    def test_with_messages_qualifies_only_open_messages_with_reason(self):
        reveil = {"id": 43, "motif": "message_entrant", "pris_en_compte_le": "2026-12-08T11:05:00Z",
                  "le": "2026-12-08T11:00:00Z"}
        lignes = [
            {"id": 201, "statut": "nouveau"},
            {"id": 202, "statut": "a_repondre"},
            {"id": 203, "statut": "clos"},
            {"id": 204, "statut": "envoye"},
            {"id": 205, "statut": "ignore"},
        ]
        res, modifies, etats, _ = self._run(
            reveil, lignes, {"numero": "43", "suite": "rien", "messages": "ignore"}
        )
        self.assertEqual(len(modifies), 1)
        self.assertEqual([(a[3], a[4], kw["raison"]) for a, kw in etats], [
            (201, "ignore", "wakeup_closed"),
            (202, "ignore", "wakeup_closed"),
        ])
        en = sortie.traduire(res)
        self.assertEqual(en, {
            "wakeup": 43,
            "follow_up": "nothing",
            "open_messages": 0,
            "message_status": "ignored",
            "reason": "wakeup_closed",
            "qualified_messages": 2,
        })

    def test_with_open_target_status_keeps_open_count_and_skips_same_status(self):
        reveil = {"id": 44, "motif": "message_entrant", "pris_en_compte_le": "2026-12-08T11:05:00Z",
                  "le": "2026-12-08T11:00:00Z"}
        lignes = [
            {"id": 301, "statut": "nouveau"},
            {"id": 302, "statut": "a_lire"},
            {"id": 303, "statut": "clos"},
        ]
        res, _, etats, _ = self._run(
            reveil, lignes, {"numero": "44", "suite": "agi", "messages": "a_lire"}
        )
        self.assertEqual([(a[3], a[4], kw["raison"]) for a, kw in etats], [
            (301, "a_lire", "wakeup_closed"),
        ])
        en = sortie.traduire(res)
        self.assertEqual(en["qualified_messages"], 1)
        self.assertEqual(en["open_messages"], 2)
        self.assertEqual(en["message_status"], "to_read")

    def test_dry_run_writes_nothing_and_returns_counts(self):
        reveil = {"id": 45, "motif": "point", "pris_en_compte_le": None, "le": "2026-12-08T11:00:00Z"}
        lignes = [
            {"id": 401, "statut": "nouveau"},
            {"id": 402, "statut": "a_repondre"},
            {"id": 403, "statut": "ignore"},
        ]
        res, modifies, etats, points = self._run(
            reveil, lignes, {"numero": "45", "suite": "rien", "messages": "ignore", "a_sec": True}
        )
        self.assertEqual(modifies, [])
        self.assertEqual(etats, [])
        self.assertEqual(points, [])
        en = sortie.traduire(res)
        self.assertEqual(en, {
            "wakeup": 45,
            "follow_up": "nothing",
            "dry_run": True,
            "open_messages": 0,
            "message_status": "ignored",
            "reason": "wakeup_closed",
            "qualified_messages": 2,
        })


if __name__ == "__main__":
    unittest.main()
