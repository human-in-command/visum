"""Pure unit tests for the derived processing state and the shared triage list (visum#24): every state, the precedence,
and the views built on the shared list (to-handle, welcome, checkpoint, wake-up planner). No database, no server, no
network."""
import os
import unittest

from assistant import collecte, i18n, services_accueil as sa, services_etat as se, services_triage as st
from assistant.noyau import regles, triage

PHRASES = regles.phrases_attente([i18n.charger_catalogue(code) for code in i18n.LANGUES])
NADIA, MARC, KOFI = 11, 12, 13        # invented people; Nadia and Marc are known, Kofi is not
CONNUS = {NADIA, MARC}


def _m(mid=1, recu_le="2026-12-08T10:00:00Z", statut="nouveau", auteur=NADIA, **kw):
    return dict({"id": mid, "recu_le": recu_le, "cree_le": recu_le, "statut": statut, "statut_par": "code",
                 "statut_raison": "collecte", "statut_le": recu_le, "emetteur": "autrui", "de_titulaire": 0,
                 "auteur_personne_id": auteur, "auteur_nom": "Nadia", "auteur_mail": "nadia@example.com",
                 "auteur_nature": "humain", "urgence": "aucune", "dossier_id": None, "dossier_etat": None,
                 "role_titulaire": None, "canal_id": 10}, **kw)


def _rep(mid, recu_le, texte="Done, thanks.", emetteur="titulaire"):
    return {"id": mid, "recu_le": recu_le, "emetteur": emetteur, "de_titulaire": 1, "statut": "clos",
            "auteur_personne_id": 1, "corps_texte": texte}


def _ctx(canal_type="chat_1a1", **kw):
    return dict({"canal_type": canal_type, "connus": CONNUS, "titulaire_participe": True, "phrases": PHRASES,
                 "niveau": None, "classe_source": None}, **kw)


def _etat(message, conversation=(), **ctx):
    return triage.processing_state(message, conversation, _ctx(**ctx))


class TestFailedWakeups(unittest.TestCase):
    def test_welcome_lists_undelivered_unacknowledged_wakeups(self):
        def r(i, ok, vu=None, detail="x"):
            return {"id": i, "notify_ok": ok, "pris_en_compte_le": vu, "detail": detail}
        lus = sa.reveils_rates([r(1, 0), r(2, 1), r(3, 0, "2026-12-08T10:00:00Z"), r(4, None, detail="ombre"), r(5, None)])
        self.assertEqual([x["id"] for x in lus], [1, 5])


class TestOpenStates(unittest.TestCase):
    def test_known_and_first_contact_are_to_handle(self):
        self.assertEqual(_etat(_m())["state"], "to_handle")
        self.assertEqual(_etat(_m())["cause"], "known_sender")
        self.assertEqual(_etat(_m(auteur=KOFI))["cause"], "first_contact")
        self.assertEqual(_etat(_m(auteur=None))["cause"], "first_contact")

    def test_proposal_is_to_validate(self):
        self.assertEqual(_etat(_m(statut="propose", statut_par="assistant")),
                         {"state": "to_validate", "cause": "proposal", "covered_by": None})

    def test_certain_coverage_is_handled_by_owner(self):
        m = _m()
        e = _etat(m, [m, _rep(2, "2026-12-08T10:05:00Z")])
        self.assertEqual(e, {"state": "handled_by_owner", "cause": "owner_reply", "covered_by": 2})

    def test_uncertain_coverage_is_to_confirm_with_the_decision_of_22(self):
        m = _m()
        e = _etat(m, [m, _rep(2, "2026-12-08T10:05:00Z", "Je regarde et je reviens vers toi")])
        self.assertEqual((e["state"], e["cause"], e["covered_by"]), ("to_confirm", "holding_reply", 2))
        self.assertIn("phrase", e)
        e = _etat(m, [m, _rep(2, "2026-12-16T10:05:00Z")])
        self.assertEqual((e["state"], e["cause"]), ("to_confirm", "late_reply"))
        e = _etat(m, [m, _rep(2, "2026-12-08T10:05:00Z", emetteur="assistant_presume")])
        self.assertEqual((e["state"], e["cause"]), ("to_confirm", "agent_without_send"))

    def test_a_certain_reply_after_an_uncertain_one_wins(self):
        m = _m()
        conv = [m, _rep(2, "2026-12-08T10:05:00Z", "Let me check"), _rep(3, "2026-12-08T11:00:00Z")]
        self.assertEqual(_etat(m, conv)["covered_by"], 3)
        self.assertEqual(_etat(m, conv)["state"], "handled_by_owner")

    def test_traced_send_is_not_a_signal_here(self):
        m = _m()
        self.assertEqual(_etat(m, [m, _rep(2, "2026-12-08T10:05:00Z", emetteur="assistant")])["state"], "to_handle")

    def test_urgent(self):
        self.assertEqual(_etat(_m(urgence="immediate", auteur_nature="machine"))["cause"], "urgent")

    def test_informational(self):
        cas = {
            "automated_sender": (_m(auteur_nature="machine"), {}),
            "promotion": (_m(auteur=KOFI), {"classe_source": "other", "canal_type": "conversation_mail"}),
            "copy_unknown_sender": (_m(auteur=KOFI, role_titulaire="cc"), {"canal_type": "conversation_mail"}),
            "group_unknown_sender": (_m(auteur=KOFI), {"canal_type": "chat_groupe", "titulaire_participe": False}),
            "mute": (_m(), {"niveau": "mute"}),
        }
        for cause, (m, ctx) in cas.items():
            self.assertEqual((_etat(m, **ctx)["state"], _etat(m, **ctx)["cause"]), ("informational", cause), cause)
        liste = _m(auteur_nature="liste")
        self.assertEqual(_etat(liste)["state"], "informational")

    def test_to_read(self):
        cas = {
            "copy": (_m(role_titulaire="cc"), {"canal_type": "conversation_mail"}),
            "group_owner_silent": (_m(), {"canal_type": "canal_equipe", "titulaire_participe": False}),
            "watch": (_m(), {"niveau": "watch"}),
            "to_read": (_m(statut="a_lire"), {}),
        }
        for cause, (m, ctx) in cas.items():
            self.assertEqual((_etat(m, **ctx)["state"], _etat(m, **ctx)["cause"]), ("to_read", cause), cause)

    def test_known_sender_in_a_silent_group_or_in_copy_is_never_informational(self):
        self.assertEqual(_etat(_m(), canal_type="chat_groupe", titulaire_participe=False)["state"], "to_read")
        self.assertEqual(_etat(_m(role_titulaire="cc"), canal_type="conversation_mail")["state"], "to_read")

    def test_owner_note_stays_to_handle(self):
        note = _m(emetteur="titulaire", de_titulaire=1, auteur=1)
        self.assertEqual(_etat(note, canal_type="notes"), {"state": "to_handle", "cause": "owner_note", "covered_by": None})


class TestPrecedence(unittest.TestCase):
    def test_explicit_to_reply_set_after_the_reply_wins_over_coverage(self):
        m = _m(statut="a_repondre", statut_par="assistant", statut_le="2026-12-08T11:00:00Z")
        self.assertEqual(_etat(m, [m, _rep(2, "2026-12-08T10:05:00Z")])["cause"], "explicit_to_reply")

    def test_explicit_status_set_before_a_certain_reply_is_superseded(self):
        m = _m(statut="a_repondre", statut_par="assistant", statut_le="2026-12-08T10:01:00Z")
        self.assertEqual(_etat(m, [m, _rep(2, "2026-12-08T10:05:00Z")])["state"], "handled_by_owner")

    def test_explicit_status_beats_case_uncertain_coverage_and_urgency(self):
        m = _m(statut="a_lire", statut_par="assistant", dossier_id=4, dossier_etat="ouvert", urgence="immediate")
        self.assertEqual(_etat(m, [m, _rep(2, "2026-12-08T10:05:00Z", "Let me check")])["cause"], "explicit_to_read")

    def test_case_beats_coverage(self):
        m = _m(dossier_id=4, dossier_etat="attente_titulaire")
        e = _etat(m, [m, _rep(2, "2026-12-08T10:05:00Z")])
        self.assertEqual((e["state"], e["cause"], e["case"]), ("to_handle", "case", 4))
        clos = _m(dossier_id=4, dossier_etat="clos")
        self.assertEqual(_etat(clos, [clos, _rep(2, "2026-12-08T10:05:00Z")])["state"], "handled_by_owner")

    def test_certain_coverage_beats_to_confirm_urgency_and_informational(self):
        m = _m(urgence="immediate", auteur_nature="machine")
        self.assertEqual(_etat(m, [m, _rep(2, "2026-12-08T10:05:00Z")])["state"], "handled_by_owner")

    def test_to_confirm_beats_urgency(self):
        m = _m(urgence="immediate")
        self.assertEqual(_etat(m, [m, _rep(2, "2026-12-08T10:05:00Z", "Let me check")])["state"], "to_confirm")

    def test_urgency_beats_informational_and_to_read(self):
        self.assertEqual(_etat(_m(urgence="point"), niveau="mute")["cause"], "urgent")
        self.assertEqual(_etat(_m(urgence="point"), niveau="watch")["cause"], "urgent")

    def test_a_follow_rule_beats_the_code_defaults(self):
        # visum#26: the most specific rule wins over the code defaults, an automated sender included
        self.assertEqual(_etat(_m(), niveau="mute")["state"], "informational")
        self.assertEqual(_etat(_m(auteur_nature="machine"), niveau="watch")["state"], "to_read")
        self.assertEqual(_etat(_m(auteur_nature="machine"), niveau="follow")["state"], "to_handle")


class TestClosedStates(unittest.TestCase):
    def test_code_closures_read_as_coverage(self):
        e = _etat(_m(statut="clos", statut_raison="covered_by_reply #42"))
        self.assertEqual(e, {"state": "handled_by_owner", "cause": "covered_by_reply", "covered_by": 42})
        e = triage.processing_state(_m(statut="envoye", statut_raison="burst_of_send #7"), (),
                                    _ctx(modes_envoi={7: "auto"}))
        self.assertEqual((e["state"], e["cause"], e["send"]), ("handled_auto", "burst_of_send", 7))
        e = triage.processing_state(_m(statut="envoye", statut_raison="burst_of_send #8"), (), _ctx(modes_envoi={8: "valide"}))
        self.assertEqual(e["state"], "handled_by_owner")

    def test_sent_reaction_and_other_closures(self):
        e = triage.processing_state(_m(statut="envoye", statut_par="assistant", statut_raison=None), (),
                                    _ctx(modes_envoi_message={1: "auto"}))
        self.assertEqual((e["state"], e["cause"]), ("handled_auto", "sent"))
        e = triage.processing_state(_m(statut="clos", statut_raison="acknowledged"), (), _ctx(reaction_titulaire=True))
        self.assertEqual((e["state"], e["cause"]), ("handled_by_owner", "owner_reaction"))
        self.assertEqual(_etat(_m(statut="clos", statut_raison="seeding"))["cause"], "closed_by_code")
        self.assertEqual(_etat(_m(statut="ignore", statut_par="assistant"))["cause"], "explicit_status")

    def test_own_messages(self):
        self.assertEqual(_etat(_rep(5, "2026-12-08T10:00:00Z"))["state"], "handled_by_owner")
        self.assertEqual(_etat(_rep(5, "2026-12-08T10:00:00Z", emetteur="assistant"))["state"], "handled_auto")


class TestHelpers(unittest.TestCase):
    def test_owner_role_among_recipients(self):
        moi = {"owner@example.com"}
        self.assertEqual(triage.role_titulaire([{"mail": "Owner@example.com", "role": "cc"}], moi), "cc")
        self.assertEqual(triage.role_titulaire([{"mail": "owner@example.com", "role": "cc"},
                                                {"mail": "owner@example.com", "role": "to"}], moi), "to")
        self.assertIsNone(triage.role_titulaire([{"mail": "nadia@example.com", "role": "to"}], moi))
        self.assertIsNone(triage.role_titulaire(None, moi))

    def test_counts_include_zeros(self):
        c = triage.compter([{"state": "to_handle"}, {"state": "to_handle"}, {"state": "to_read"}])
        self.assertEqual((c["to_handle"], c["to_read"], c["informational"]), (2, 1, 0))
        self.assertEqual(set(c), set(triage.ETATS))


def _paires():
    return [
        (_m(1, "2026-12-08T09:00:00Z", urgence="immediate"), {"state": "to_handle", "cause": "urgent", "covered_by": None}),
        (_m(2, "2026-12-07T09:00:00Z"), {"state": "to_handle", "cause": "known_sender", "covered_by": None}),
        (_m(3, "2026-12-08T09:30:00Z", statut="propose"), {"state": "to_validate", "cause": "proposal", "covered_by": None}),
        (_m(4, "2026-12-08T10:00:00Z"), {"state": "to_confirm", "cause": "holding_reply", "covered_by": 9}),
        (_m(5, "2026-12-08T10:30:00Z", statut="a_lire"), {"state": "to_read", "cause": "copy", "covered_by": None}),
        (_m(6, "2026-12-08T11:00:00Z"), {"state": "informational", "cause": "automated_sender", "covered_by": None}),
        (_m(7, "2026-12-08T11:30:00Z"), {"state": "handled_by_owner", "cause": "owner_reply", "covered_by": 8}),
    ]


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


class TestSharedListViews(_Langue):
    def test_to_handle_view(self):
        vue = se.vue_a_traiter(_paires(), 50)
        self.assertEqual(vue["total"], 3)
        self.assertEqual([m["id"] for m in vue["messages"]], [1, 2, 3])          # urgency, then age
        self.assertEqual([m["etat"] for m in vue["messages"]], ["to_handle", "to_handle", "to_validate"])
        self.assertEqual([(m["id"], m["couvert_par"]) for m in vue["a_confirmer"]], [(4, 9)])
        self.assertEqual([m["id"] for m in vue["a_lire"]], [5])
        self.assertEqual((vue["etats"]["informational"], vue["etats"]["handled_by_owner"]), (1, 1))
        self.assertIn("1 informational, 1 already handled", vue["caches"])
        self.assertNotIn("informatifs", vue)

    def test_all_lists_the_hidden_messages(self):
        vue = se.vue_a_traiter(_paires(), 50, tous=True)
        self.assertEqual([m["id"] for m in vue["informatifs"]], [6])
        self.assertEqual([m["id"] for m in vue["traites"]], [7])

    def test_limit(self):
        self.assertEqual(len(se.vue_a_traiter(_paires(), 1)["messages"]), 1)

    def test_nothing_hidden_no_line(self):
        self.assertIsNone(st.ligne_masques(triage.compter([])))

    def test_checkpoint_arrivals_skip_hidden_states(self):
        arrives = se.arrives_depuis(_paires(), "2026-12-08T08:00:00Z", 50)
        self.assertEqual([m["id"] for m, _ in arrives], [1, 3, 4, 5])

    def test_welcome_counts(self):
        r = sa.resume_a_traiter(_paires())
        self.assertEqual((r["total"], r["immediate"], r["aucune"], r["a_confirmer"], r["a_lire"], r["informatifs"],
                          r["traites"]), (3, 1, 2, 1, 1, 1, 1))

    def test_wake_up_planner_pending(self):
        self.assertEqual(collecte.en_attente_point(_paires(), set()), 4)        # to_handle x2, to_confirm, to_read
        self.assertEqual(collecte.en_attente_point(_paires(), {1, 4}), 2)


if __name__ == "__main__":
    unittest.main()
