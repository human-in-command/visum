"""Pure unit tests for closing messages covered by an owner reply (visum#22): the coverage rule, the holding phrases in
English and French, the backfill plan, the collection hook and `message backfill-covered` (no database, no server, no
network)."""
import configparser
import contextlib
import io
import unittest
from unittest.mock import patch

from assistant import cli, collecte, config, i18n, services_collecte as sc, sortie
from assistant.erreurs import ErreurUsage
from assistant.noyau import depot, regles


NOW = "2026-12-08T12:00:00Z"
PHRASES = regles.phrases_attente([i18n.charger_catalogue(code) for code in i18n.LANGUES])
NADIA, MARC = 11, 12        # invented people


def _autrui(mid, recu_le, auteur=NADIA, statut="nouveau", **kw):
    return dict({"id": mid, "recu_le": recu_le, "emetteur": "autrui", "de_titulaire": 0, "statut": statut,
                 "auteur_personne_id": auteur}, **kw)


def _titulaire(mid, recu_le, texte="Done, thanks.", emetteur="titulaire"):
    return {"id": mid, "recu_le": recu_le, "emetteur": emetteur, "de_titulaire": 1, "statut": "clos",
            "auteur_personne_id": 1, "corps_texte": texte}


def _ctx():
    conf = configparser.ConfigParser()
    conf.read_dict(config.DEFAUTS)
    return cli.Contexte(conf, par="assistant", maintenant=lambda: NOW)


class TestReason(unittest.TestCase):
    def test_stable_code_with_covering_id(self):
        self.assertEqual(regles.raison_couverture(42), "covered_by_reply #42")
        self.assertEqual(regles.couvrant_de_raison("covered_by_reply #42"), 42)
        self.assertIsNone(regles.couvrant_de_raison("burst_of_send #42"))
        self.assertIsNone(regles.couvrant_de_raison(None))


class TestHoldingPhrases(unittest.TestCase):
    def test_both_locales_hold_a_list(self):
        for code in i18n.LANGUES:
            liste = regles.phrases_attente([i18n.charger_catalogue(code)])
            self.assertGreater(len(liste), 5, code)

    def test_english_phrases(self):
        for texte in ("I'll look into it and come back", "Let me check with the team.", "I’ll get back to you tomorrow",
                      "Sure, I'll keep you posted"):
            self.assertIsNotNone(regles.phrase_attente(texte, PHRASES), texte)

    def test_french_phrases(self):
        for texte in ("Je regarde ça demain", "OK, je reviens vers toi", "Je vérifie et je te dis",
                      "JE VOUS TIENS AU COURANT", "je verifie"):
            self.assertIsNotNone(regles.phrase_attente(texte, PHRASES), texte)

    def test_a_real_answer_has_no_holding_phrase(self):
        for texte in ("Done, the file is attached.", "Oui, c'est validé pour jeudi.", "", None,
                      "the checklist is ready"):
            self.assertIsNone(regles.phrase_attente(texte, PHRASES), texte)

    def test_whole_words_only(self):
        self.assertIsNone(regles.phrase_attente("let me checkout the branch", ["let me check"]))
        self.assertEqual(regles.phrase_attente("ok, let me check.", ["let me check"]), "let me check")


class TestCoverageOneToOne(unittest.TestCase):
    def _d(self, message, reponse, canal_type="chat_1a1", discussion=()):
        return regles.couverture_par_reponse(message, reponse, canal_type, discussion, PHRASES)

    def test_reply_within_seven_days_is_certain(self):
        for canal_type in ("chat_1a1", "conversation_mail"):
            d = self._d(_autrui(1, "2026-12-01T10:00:00Z"), _titulaire(2, "2026-12-07T09:00:00Z"), canal_type)
            self.assertEqual(d, {"decision": "certain", "cause": "owner_reply"})

    def test_late_reply_is_uncertain(self):
        d = self._d(_autrui(1, "2026-12-01T10:00:00Z"), _titulaire(2, "2026-12-08T10:00:00Z"))
        self.assertEqual(d, {"decision": "incertain", "cause": "late_reply"})

    def test_holding_reply_is_uncertain_in_both_languages(self):
        for texte in ("Let me check.", "Je regarde et je reviens vers toi."):
            d = self._d(_autrui(1, "2026-12-08T10:00:00Z"), _titulaire(2, "2026-12-08T10:05:00Z", texte))
            self.assertEqual((d["decision"], d["cause"]), ("incertain", "holding_reply"), texte)
            self.assertIn("phrase", d)

    def test_agent_message_without_send_is_uncertain(self):
        d = self._d(_autrui(1, "2026-12-08T10:00:00Z"),
                    _titulaire(2, "2026-12-08T10:05:00Z", emetteur="assistant_presume"))
        self.assertEqual(d, {"decision": "incertain", "cause": "agent_without_send"})

    def test_traced_send_is_left_to_burst_of_send(self):
        d = self._d(_autrui(1, "2026-12-08T10:00:00Z"), _titulaire(2, "2026-12-08T10:05:00Z", emetteur="assistant"))
        self.assertEqual(d, {"decision": "non", "cause": "traced_send"})

    def test_legacy_null_sender_counts_as_owner(self):
        r = dict(_titulaire(2, "2026-12-08T10:05:00Z"), emetteur=None)
        self.assertEqual(self._d(_autrui(1, "2026-12-08T10:00:00Z"), r)["decision"], "certain")

    def test_not_covered(self):
        r = _titulaire(5, "2026-12-08T10:05:00Z")
        cas = {
            "not_after": _autrui(6, "2026-12-08T10:06:00Z"),
            "not_open": _autrui(1, "2026-12-08T10:00:00Z", statut="clos"),
            "not_from_others": _titulaire(1, "2026-12-08T10:00:00Z"),
        }
        for cause, m in cas.items():
            self.assertEqual(self._d(m, r), {"decision": "non", "cause": cause}, cause)
        self.assertEqual(self._d(_autrui(1, "2026-12-08T10:00:00Z"), dict(_autrui(2, "2026-12-08T10:05:00Z")))["cause"],
                         "not_a_reply")
        self.assertEqual(self._d(_autrui(1, "2026-12-08T10:00:00Z"), r, "notes")["cause"], "channel_type")

    def test_same_time_is_ordered_by_id(self):
        self.assertEqual(self._d(_autrui(1, "2026-12-08T10:00:00Z"), _titulaire(2, "2026-12-08T10:00:00Z"))["decision"],
                         "certain")
        self.assertEqual(self._d(_autrui(3, "2026-12-08T10:00:00Z"), _titulaire(2, "2026-12-08T10:00:00Z"))["cause"],
                         "not_after")

    def test_to_reply_set_after_the_reply_wins(self):
        m = _autrui(1, "2026-12-08T10:00:00Z", statut="a_repondre", statut_le="2026-12-08T11:00:00Z")
        self.assertEqual(self._d(m, _titulaire(2, "2026-12-08T10:30:00Z")), {"decision": "non", "cause": "reopened"})
        # a later reply covers it again
        self.assertEqual(self._d(m, _titulaire(3, "2026-12-08T11:30:00Z"))["decision"], "certain")


class TestCoverageGroup(unittest.TestCase):
    def test_quick_reply_with_nobody_in_between_is_certain(self):
        m, r = _autrui(1, "2026-12-08T10:00:00Z"), _titulaire(3, "2026-12-08T10:40:00Z")
        same_author = _autrui(2, "2026-12-08T10:10:00Z")
        for canal_type in ("chat_groupe", "canal_equipe"):
            d = regles.couverture_par_reponse(m, r, canal_type, [m, same_author, r], PHRASES)
            self.assertEqual(d["decision"], "certain", canal_type)

    def test_someone_else_in_between_is_uncertain(self):
        m, r = _autrui(1, "2026-12-08T10:00:00Z"), _titulaire(3, "2026-12-08T10:10:00Z")
        autre = _autrui(2, "2026-12-08T10:05:00Z", auteur=MARC)
        d = regles.couverture_par_reponse(m, r, "chat_groupe", [m, autre, r], PHRASES)
        self.assertEqual(d, {"decision": "incertain", "cause": "group_interleaved"})

    def test_one_hour_or_more_is_uncertain(self):
        m, r = _autrui(1, "2026-12-08T10:00:00Z"), _titulaire(3, "2026-12-08T11:00:00Z")
        d = regles.couverture_par_reponse(m, r, "chat_groupe", [m, r], PHRASES)
        self.assertEqual(d, {"decision": "incertain", "cause": "late_reply"})


class TestCoveredMessages(unittest.TestCase):
    def test_lists_open_messages_before_the_reply(self):
        discussion = [_autrui(1, "2026-12-08T10:00:00Z"), _autrui(2, "2026-12-08T10:01:00Z", statut="propose"),
                      _autrui(3, "2026-12-08T10:02:00Z", statut="a_lire"), _titulaire(4, "2026-12-08T10:03:00Z"),
                      _autrui(5, "2026-12-08T10:04:00Z")]
        sortie_ = regles.messages_couverts(discussion, discussion[3], "chat_1a1", PHRASES)
        self.assertEqual([(d["message_id"], d["decision"]) for d in sortie_], [(1, "certain"), (3, "certain")])

    def test_holding_reply_closes_nothing(self):
        discussion = [_autrui(1, "2026-12-08T10:00:00Z"), _titulaire(2, "2026-12-08T10:03:00Z", "I'll look into it")]
        sortie_ = regles.messages_couverts(discussion, discussion[1], "conversation_mail", PHRASES)
        self.assertEqual([d["decision"] for d in sortie_], ["incertain"])


class TestBackfillPlan(unittest.TestCase):
    def test_first_certain_reply_closes_once(self):
        msgs = {
            10: [_autrui(1, "2026-12-01T10:00:00Z"), _titulaire(2, "2026-12-01T10:05:00Z", "Let me check"),
                 _titulaire(3, "2026-12-02T09:00:00Z", "Done."), _titulaire(4, "2026-12-02T09:30:00Z", "And attached."),
                 _autrui(5, "2026-12-03T10:00:00Z")],
            20: [_autrui(6, "2026-12-01T10:00:00Z"), _autrui(7, "2026-12-01T10:01:00Z", auteur=MARC),
                 _titulaire(8, "2026-12-01T10:02:00Z")],
        }
        plan = regles.plan_couverture(msgs, {10: "chat_1a1", 20: "chat_groupe"}, PHRASES)
        self.assertEqual(plan, [
            {"message_id": 1, "canal_id": 10, "couvert_par": 3, "raison": "covered_by_reply #3"},
            {"message_id": 7, "canal_id": 20, "couvert_par": 8, "raison": "covered_by_reply #8"},
        ])

    def test_unknown_channel_type_is_skipped(self):
        msgs = {30: [_autrui(1, "2026-12-01T10:00:00Z"), _titulaire(2, "2026-12-01T10:05:00Z")]}
        self.assertEqual(regles.plan_couverture(msgs, {30: "notes"}, PHRASES), [])


class TestCollectionHook(unittest.TestCase):
    def _run(self, canal_type, discussion, reponse):
        etats = []
        with patch.object(depot, "tous", return_value=discussion) as tous, \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: etats.append((a, kw))):
            clos = collecte.clore_couverts_par_reponse(None, 10, canal_type, reponse, NOW)
        return clos, etats, tous

    def test_closes_certain_coverage_by_code_with_coded_reason(self):
        r = _titulaire(3, "2026-12-08T10:05:00Z")
        clos, etats, _ = self._run("chat_1a1", [_autrui(1, "2026-12-08T10:00:00Z"), dict(r, corps_texte=None)], r)
        self.assertEqual(clos, [1])
        (a, kw), = etats
        self.assertEqual((a[1], a[3], a[4], kw["par"], kw["raison"], kw["le"]),
                         ("message_statut", 1, "clos", "code", "covered_by_reply #3", NOW))

    def test_uncertain_coverage_writes_nothing(self):
        r = _titulaire(3, "2026-12-08T10:05:00Z", "Je regarde")
        clos, etats, _ = self._run("chat_1a1", [_autrui(1, "2026-12-08T10:00:00Z")], r)
        self.assertEqual((clos, etats), ([], []))

    def test_other_channel_types_read_nothing(self):
        clos, etats, tous = self._run("notes", [], _titulaire(3, "2026-12-08T10:05:00Z"))
        self.assertEqual((clos, etats), ([], []))
        tous.assert_not_called()


class TestBackfillCommand(unittest.TestCase):
    PLAN = [{"message_id": 1, "canal_id": 10, "couvert_par": 3, "raison": "covered_by_reply #3"},
            {"message_id": 7, "canal_id": 20, "couvert_par": 8, "raison": "covered_by_reply #8"}]

    def _run(self, args):
        etats, sauvegardes = [], []

        @contextlib.contextmanager
        def fake_tx(_con):
            yield

        with patch.object(sc, "plan_couverts", return_value=list(self.PLAN)), \
             patch.object(sc.sauvegarde, "sauvegarder",
                          side_effect=lambda *a, **kw: sauvegardes.append(a) or {"chemin": "backup.db"}), \
             patch.object(depot, "transaction", fake_tx), \
             patch.object(depot, "ajouter_etat", side_effect=lambda *a, **kw: (etats.append((a, kw)),
                                                                              self.assertTrue(sauvegardes))):
            res = sc.cmd_couverture_reprendre(None, args, _ctx())
        return sortie.traduire(res), etats, sauvegardes

    def test_dry_run_by_default_writes_nothing(self):
        for args in ({}, {"a_sec": True}):
            en, etats, sauvegardes = self._run(args)
            self.assertEqual((etats, sauvegardes), ([], []))
            self.assertTrue(en["dry_run"])
            self.assertEqual((en["total"], en["conversations"], en["ids"]), (2, 2, [1, 7]))
            self.assertEqual(en["messages"][0]["covered_by"], 3)
            self.assertEqual(en["closed_messages"], [])
            self.assertIsNone(en["backup"])

    def test_apply_backs_up_first_then_closes_by_code(self):
        en, etats, sauvegardes = self._run({"appliquer": True})
        self.assertEqual(len(sauvegardes), 1)
        self.assertEqual([(a[3], a[4], kw["par"], kw["raison"]) for a, kw in etats],
                         [(1, "clos", "code", "covered_by_reply #3"), (7, "clos", "code", "covered_by_reply #8")])
        self.assertFalse(en["dry_run"])
        self.assertEqual(en["closed_messages"], [1, 7])
        self.assertEqual(en["backup"], "backup.db")

    def test_rejects_dry_run_and_apply_together(self):
        with self.assertRaises(ErreurUsage):
            sc.cmd_couverture_reprendre(None, {"a_sec": True, "appliquer": True}, _ctx())

    def test_cli_names(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        ns = parseur.parse_args(["message", "backfill-covered", "--apply"])
        self.assertEqual((ns._nom, ns.appliquer, ns.a_sec), ("message couverture-reprendre", True, False))
        ns = parseur.parse_args(["message", "backfill-covered"])
        self.assertEqual((ns.appliquer, ns.a_sec), (False, False))
        for argv in (["message", "couverture-reprendre"], ["message", "backfill-covered", "--appliquer"]):
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as cm:
                parseur.parse_args(argv)
            self.assertEqual(cm.exception.code, 2)


if __name__ == "__main__":
    unittest.main()
