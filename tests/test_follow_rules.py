"""Follow-up rules (visum#26): resolution (specificity, ties, `urgent` always wins), the axes, the code defaults, the
copy of the urgency rules, and the state a level gives. Pure: no database, no server, no network."""
import unittest
from unittest.mock import patch

from assistant import services_regles, services_suivi
from assistant.noyau import schema, suivi, triage

NADIA, MARC, KOFI = 11, 12, 13          # invented people


def _r(rid, axe, niveau, **kw):
    return dict({"id": rid, "axe": axe, "niveau": niveau, "cible": None, "personne_id": None, "canal_id": None,
                 "sujet_id": None, "compte_id": None}, **kw)


def _m(**kw):
    return dict({"auteur_personne_id": NADIA, "auteur_mail": "nadia@shop.example",
                 "canal_id": 5, "canal_type": "conversation_mail", "ref_externe": None, "sujet_id": None,
                 "compte_id": 2, "source_class": "primary", "type": None}, **kw)


class TestAxes(unittest.TestCase):
    def test_each_axis_touches_its_messages(self):
        equipe = _m(canal_type="canal_equipe", ref_externe="team-1/19:abc@thread")
        cas = [
            (_r(1, "sender", "mute", personne_id=NADIA), _m(), _m(auteur_personne_id=MARC)),
            (_r(3, "event_change", "urgent", cible="cancelled"), _m(type="agenda_annule"), _m(type="agenda_modifie")),
            (_r(4, "conversation", "watch", canal_id=5), _m(), _m(canal_id=6)),
            (_r(5, "domain", "mute", cible="shop.example"), _m(), _m(auteur_mail="marc@other.example")),
            (_r(6, "team", "watch", cible="team-1"), equipe, _m(canal_type="canal_equipe", ref_externe="team-2/19:x")),
            (_r(7, "topic", "mute", sujet_id=4), _m(sujet_id=4), _m(sujet_id=None)),
            (_r(8, "account", "checkpoint", compte_id=2), _m(), _m(compte_id=3)),
            (_r(9, "source_type", "mute", cible="other"), _m(source_class="other"), _m()),
            (_r(10, "source_type", "watch", cible="chat_groupe"), _m(canal_type="chat_groupe"), _m()),
        ]
        for regle, oui, non in cas:
            self.assertTrue(suivi.touche(regle, oui), regle["axe"])
            self.assertFalse(suivi.touche(regle, non), regle["axe"])

    def test_team_is_derived_from_a_team_channel_reference_only(self):
        self.assertEqual(suivi.equipe_de("canal_equipe", "team-1/19:abc"), "team-1")
        self.assertIsNone(suivi.equipe_de("chat_groupe", "team-1/19:abc"))
        self.assertIsNone(suivi.equipe_de("canal_equipe", "no-slash"))

    def test_event_change_any(self):
        r = _r(1, "event_change", "checkpoint", cible="any")
        self.assertTrue(suivi.touche(r, _m(type="agenda_annule")))
        self.assertTrue(suivi.touche(r, _m(type="agenda_modifie")))
        self.assertFalse(suivi.touche(r, _m(type="agenda_nouveau")))


class TestNoWordMatching(unittest.TestCase):
    """visum#119: the text of a message never decides its level."""

    def test_a_word_rule_is_never_evaluated(self):
        regle = _r(1, "keyword", "urgent", cible="outage")
        m = _m(texte="Subject\nan outage now")
        self.assertNotIn("keyword", suivi.AXES)
        self.assertFalse(suivi.touche(regle, m))
        self.assertEqual(suivi.resoudre([regle], m, "follow"), {"niveau": "follow", "regle": None})

    def test_the_commands_take_no_word(self):
        self.assertNotIn("keyword", [axe for _, axe in services_suivi.OPTIONS_AXE])
        suivi_poser = next(c for c in services_suivi.COMMANDES if c["nom"] == "suivi poser")
        self.assertNotIn("--mot", [a[0] for a in suivi_poser["args"]])
        self.assertNotIn("urgence poser", [c["nom"] for c in services_regles.COMMANDES])

    def test_a_closed_word_rule_stays_readable(self):
        r = dict(_r(3, "keyword", "urgent", cible="outage"), valide_du="2026-01-01T00:00:00Z",
                 valide_au="2026-02-01T00:00:00Z")
        vue = services_suivi._affichage(r)
        self.assertEqual((vue["axe"], vue["cible"], vue["valide_au"]), ("keyword", "outage", "2026-02-01T00:00:00Z"))


class TestResolution(unittest.TestCase):
    def test_no_rule_gives_the_default(self):
        self.assertEqual(suivi.resoudre([], _m(), "follow"), {"niveau": "follow", "regle": None})

    def test_most_specific_wins(self):
        regles = [_r(1, "domain", "mute", cible="shop.example"), _r(2, "sender", "follow", personne_id=NADIA),
                  _r(3, "source_type", "watch", cible="conversation_mail")]
        self.assertEqual(suivi.resoudre(regles, _m())["regle"]["id"], 2)
        self.assertEqual(suivi.resoudre(regles, _m(auteur_personne_id=MARC))["regle"]["id"], 1)

    def test_equal_specificity_the_most_attentive_wins(self):
        regles = [_r(1, "source_type", "mute", cible="primary"),
                  _r(2, "source_type", "checkpoint", cible="conversation_mail")]
        r = suivi.resoudre(regles, _m())
        self.assertEqual((r["niveau"], r["regle"]["id"]), ("checkpoint", 2))

    def test_urgent_always_wins_on_any_axis(self):
        regles = [_r(1, "sender", "mute", personne_id=NADIA), _r(2, "source_type", "urgent", cible="conversation_mail")]
        self.assertEqual(suivi.resoudre(regles, _m())["niveau"], "urgent")

    def test_the_do_not_handle_perimeter_is_an_implicit_mute(self):
        regles = suivi.regles_implicites([4])
        r = suivi.resoudre(regles, _m(sujet_id=4), "follow")
        self.assertEqual(r["niveau"], "mute")
        self.assertEqual(suivi.libelle_regle(r["regle"]), {"id": None, "axe": "topic", "cible": 4,
                                                          "implicite": "do_not_handle"})


class TestCodeDefaults(unittest.TestCase):
    def defaut(self, **kw):
        return suivi.niveau_defaut(dict({"connu": True, "canal_type": "chat_1a1"}, **kw))

    def test_the_table_of_the_issue(self):
        self.assertEqual(self.defaut(), "follow")                                         # known, directly
        self.assertEqual(self.defaut(canal_type="conversation_mail", role_titulaire="cc"), "watch")
        self.assertEqual(self.defaut(canal_type="chat_groupe", titulaire_participe=False), "watch")
        self.assertEqual(self.defaut(canal_type="chat_groupe", titulaire_participe=True), "follow")
        self.assertEqual(self.defaut(connu=False), "follow")                              # unknown, one to one chat (#165)
        self.assertEqual(self.defaut(connu=False, canal_type="conversation_mail"), "checkpoint")   # unknown, a mail
        self.assertEqual(self.defaut(connu=False, automate=True), "mute")
        self.assertEqual(self.defaut(connu=True, auteur_nature="liste"), "mute")
        self.assertEqual(self.defaut(connu=False, source_class="other"), "mute")          # a promotion
        self.assertEqual(self.defaut(connu=True, source_class="other"), "follow")
        self.assertEqual(self.defaut(connu=False, canal_type="conversation_mail", role_titulaire="cc"), "mute")


class TestChannelKinds(unittest.TestCase):
    """visum#165: the first contact default depends on the kind of channel; collection and triage agree."""

    def test_the_kind_of_a_channel(self):
        for tipo, genre in (("chat_1a1", "instant_messaging"), ("chat_groupe", "instant_messaging"),
                            ("canal_equipe", "instant_messaging"), ("conversation_mail", "mailbox"),
                            ("agenda", "calendar"), ("notes", None)):
            self.assertEqual(suivi.genre(tipo), genre, tipo)
        self.assertEqual(suivi.genre("chat_1a1", True), "social_network")
        self.assertEqual(suivi.genre("conversation_mail", True), "social_network")
        self.assertEqual(suivi.genre("agenda", True), "calendar")

    def test_a_first_contact_by_kind(self):
        d = lambda **kw: suivi.niveau_defaut(dict({"connu": False, "auteur_nature": "humain"}, **kw))
        self.assertEqual(d(canal_type="chat_1a1"), "follow")
        self.assertEqual(d(canal_type="chat_1a1", reseau_social=True), "checkpoint")
        self.assertEqual(d(canal_type="conversation_mail", role_titulaire="to"), "checkpoint")
        self.assertEqual(d(canal_type="chat_groupe", titulaire_participe=True), "checkpoint")      # groups unchanged
        self.assertEqual(d(canal_type="chat_groupe", titulaire_participe=False), "mute")
        self.assertEqual(d(canal_type="chat_1a1", automate=True), "mute")                          # never wakes
        self.assertEqual(d(canal_type="chat_1a1", auteur_nature="machine"), "mute")
        self.assertIn(d(canal_type="chat_1a1"), suivi.REVEILLENT)

    def test_triage_gives_the_level_collection_gives(self):
        etat = lambda tipo, **ctx: triage.processing_state(
            {"id": 1, "statut": "nouveau", "statut_par": "code", "emetteur": "autrui", "de_titulaire": 0,
             "auteur_personne_id": KOFI, "auteur_nom": "Kofi", "auteur_mail": "kofi@example.com",
             "auteur_nature": "humain", "urgence": "aucune", "recu_le": "2026-12-08T10:00:00Z"}, (),
            dict({"canal_type": tipo, "connus": {NADIA}, "titulaire_participe": True}, **ctx))
        for tipo, social in (("chat_1a1", False), ("chat_1a1", True), ("conversation_mail", False),
                             ("chat_groupe", False)):
            e = etat(tipo, reseau_social=social)
            attendu = suivi.niveau_defaut({"connu": False, "canal_type": tipo, "reseau_social": social,
                                           "titulaire_participe": True})
            self.assertEqual((e["state"], e["cause"], e["level"]), ("to_handle", "first_contact", attendu))

    def test_a_rule_on_a_kind(self):
        regle = {"id": 1, "axe": "source_type", "cible": "instant_messaging", "niveau": "mute"}
        self.assertTrue(suivi.touche(regle, _m(canal_type="chat_1a1")))
        self.assertTrue(suivi.touche(regle, _m(canal_type="canal_equipe")))
        self.assertFalse(suivi.touche(regle, _m(canal_type="conversation_mail")))
        self.assertFalse(suivi.touche(regle, _m(canal_type="chat_1a1", reseau_social=True)))
        social = {"id": 2, "axe": "source_type", "cible": "social_network", "niveau": "mute"}
        self.assertTrue(suivi.touche(social, _m(canal_type="chat_1a1", reseau_social=True)))
        self.assertIn("calendar", suivi.TYPES_SOURCE)

    def test_a_narrow_value_comes_before_the_kind(self):
        genre = {"id": 1, "axe": "source_type", "cible": "instant_messaging", "niveau": "mute"}
        etroit = {"id": 2, "axe": "source_type", "cible": "chat_1a1", "niveau": "follow"}
        for ordre in ([genre, etroit], [etroit, genre]):
            r = suivi.resoudre(ordre, _m(canal_type="chat_1a1"), "checkpoint")
            self.assertEqual((r["niveau"], r["regle"]["id"]), ("follow", 2))
        r = suivi.resoudre([genre, etroit], _m(canal_type="chat_groupe"), "checkpoint")
        self.assertEqual(r["niveau"], "mute")
        # a more specific axis still wins over any source_type
        domaine = {"id": 3, "axe": "domain", "cible": "shop.example", "niveau": "watch"}
        self.assertEqual(suivi.resoudre([etroit, domaine], _m(canal_type="chat_1a1"), None)["niveau"], "watch")


class TestUrgencyRulesCopy(unittest.TestCase):
    def test_mapping(self):
        cas = [({"type": "personne", "personne_id": NADIA, "motif": "Nadia", "effet": "reveil_immediat"},
                ("sender", None, NADIA, "urgent")),
               ({"type": "mot", "personne_id": None, "motif": "outage", "effet": "point_suivant"},
                ("keyword", "outage", None, "checkpoint")),
               ({"type": "changement", "personne_id": None, "motif": "agenda annulé", "effet": "ignorer"},
                ("event_change", "cancelled", None, "mute"))]
        for ligne, attendu in cas:
            r = suivi.depuis_urgence(dict(ligne, id=7, parole_id=3, valide_du="2026-01-01T00:00:00Z", valide_au=None))
            self.assertEqual((r["axe"], r["cible"], r["personne_id"], r["niveau"]), attendu)
            self.assertEqual((r["parole_id"], r["regle_urgence_id"]), (3, 7))

    def test_event_change_from_the_old_pattern(self):
        for motif, attendu in (("annulation", "cancelled"), ("agenda annulé", "cancelled"), ("modifié", "modified"),
                               ("changement", "any"), ("*", "any"), ("", "any")):
            self.assertEqual(suivi.changement_depuis_motif(motif), attendu, motif)

    def test_urgency_written_at_collection(self):
        self.assertEqual(suivi.urgence_de({"niveau": "urgent", "regle": {"id": 1}}), "immediate")
        self.assertEqual(suivi.urgence_de({"niveau": "checkpoint", "regle": {"id": 1}}), "point")
        self.assertEqual(suivi.urgence_de({"niveau": "checkpoint", "regle": None}), "aucune")   # a code default
        self.assertEqual(suivi.urgence_de({"niveau": "watch", "regle": {"id": 1}}), "aucune")

    def test_only_urgent_and_follow_wake_the_agent(self):
        self.assertEqual(suivi.REVEILLENT, ("urgent", "follow"))


class _Con:
    """Records the statements of migration 30; `SELECT ... FROM regle_urgence` returns the given rows."""

    def __init__(self, lignes, copiees=()):
        self.lignes, self.copiees, self.inserts, self.ddl = lignes, copiees, [], []

    def execute(self, sql, params=()):
        if sql.startswith("SELECT regle_urgence_id"):
            return _Res([(i,) for i in self.copiees])
        if sql.startswith("SELECT"):
            return _Res(self.lignes)
        if sql.startswith("INSERT"):
            self.inserts.append(params)
        else:
            self.ddl.append(sql)
        return _Res([])


class _Res:
    def __init__(self, lignes):
        self.lignes = lignes

    def fetchall(self):
        return list(self.lignes)


class TestMigration30(unittest.TestCase):
    LIGNES = [(1, "2026-01-01T00:00:00Z", "personne", NADIA, "Nadia", "reveil_immediat", 4, "2026-01-01T00:00:00Z", None),
              (2, "2026-01-02T00:00:00Z", "changement", None, "agenda annule", "reveil_immediat", None,
               "2026-01-02T00:00:00Z", None),
              (3, "2026-01-03T00:00:00Z", "mot", None, "due", "point_suivant", 5, "2026-01-03T00:00:00Z",
               "2026-02-01T00:00:00Z")]

    def test_copies_every_rule_closed_ones_included(self):
        con = _Con(self.LIGNES)
        schema.MIGRATIONS[30](con)
        self.assertEqual([(p[0], p[1], p[2], p[3], p[6], p[7]) for p in con.inserts],
                         [("sender", None, NADIA, "urgent", None, 1),
                          ("event_change", "cancelled", None, "urgent", None, 2),
                          ("keyword", "due", None, "checkpoint", "2026-02-01T00:00:00Z", 3)])
        self.assertEqual(sum("CREATE TRIGGER regle_urgence_lecture_seule" in s for s in con.ddl), 3)

    def test_a_rule_already_copied_is_not_copied_again(self):
        con = _Con(self.LIGNES, copiees=(1, 2))
        schema.MIGRATIONS[30](con)
        self.assertEqual([p[7] for p in con.inserts], [3])


class TestMigration32(unittest.TestCase):
    def test_word_rules_in_force_are_ended_never_deleted(self):
        journal = []

        class Con:
            def execute(self, sql, params=()):
                journal.append((sql, params))

        schema.MIGRATIONS[32](Con())
        (trace, p_trace), (cloture, p_cloture) = journal           # traced first: the same rows, still open
        self.assertTrue(trace.startswith("INSERT INTO historique"))
        self.assertTrue(cloture.startswith("UPDATE follow_rule SET valide_au=?"))
        for sql in (trace, cloture):
            self.assertTrue(sql.endswith("WHERE axe='keyword' AND valide_au IS NULL"), sql)
        self.assertEqual(p_trace, p_cloture * 2)


class TestStateOfALevel(unittest.TestCase):
    def etat(self, message=None, **ctx):
        m = dict({"id": 1, "statut": "nouveau", "statut_par": "code", "emetteur": "autrui", "de_titulaire": 0,
                  "auteur_personne_id": NADIA, "auteur_nom": "Nadia", "auteur_mail": "nadia@shop.example",
                  "auteur_nature": "humain", "urgence": "aucune", "recu_le": "2026-12-08T10:00:00Z"}, **(message or {}))
        return triage.processing_state(m, (), dict({"canal_type": "chat_1a1", "connus": {NADIA},
                                                    "titulaire_participe": True}, **ctx))

    def test_each_level(self):
        regle = {"id": 12, "axe": "domain", "cible": "shop.example"}
        for niveau, etat, cause in (("mute", "informational", "mute"), ("watch", "to_read", "watch"),
                                    ("checkpoint", "to_handle", "checkpoint"), ("follow", "to_handle", "follow"),
                                    ("urgent", "to_handle", "urgent")):
            e = self.etat(niveau=niveau, regle_suivi=regle)
            self.assertEqual((e["state"], e["cause"], e["level"], e["rule"]), (etat, cause, niveau, regle), niveau)

    def test_code_defaults_carry_their_level_and_no_rule(self):
        e = self.etat()
        self.assertEqual((e["state"], e["cause"], e["level"], e["rule"]), ("to_handle", "known_sender", "follow", None))
        e = self.etat({"auteur_personne_id": KOFI})
        self.assertEqual((e["cause"], e["level"]), ("first_contact", "follow"))      # one to one chat (visum#165)
        e = self.etat({"auteur_personne_id": KOFI}, canal_type="conversation_mail")
        self.assertEqual((e["cause"], e["level"]), ("first_contact", "checkpoint"))
        e = self.etat({"auteur_nature": "machine"})
        self.assertEqual((e["state"], e["level"]), ("informational", "mute"))

    def test_a_stored_urgency_still_wins_over_a_mute_rule(self):
        e = self.etat({"urgence": "immediate"}, niveau="mute", regle_suivi={"id": 3, "axe": "sender", "cible": NADIA})
        self.assertEqual((e["state"], e["cause"]), ("to_handle", "urgent"))

    def test_a_stored_urgency_does_not_outlive_its_rule(self):
        """visum#127."""
        u = triage.urgence_active
        urgent = {"urgence": "immediate", "regle_urgence_id": 7, "canal_type": "chat_1a1"}
        self.assertEqual(u(urgent, None, []), "aucune")
        self.assertEqual(u(urgent, "mute", [{"axe": "sender", "niveau": "urgent", "regle_urgence_id": 8}]), "aucune")
        self.assertEqual(u(urgent, None, [{"axe": "event_change", "niveau": "urgent", "regle_urgence_id": 7}]), "immediate")
        sans_trace = dict(urgent, regle_urgence_id=None)
        self.assertEqual(u(sans_trace, None, []), "aucune")
        self.assertEqual(u(sans_trace, "urgent", []), "immediate")
        self.assertEqual(u(dict(sans_trace, urgence="point"), "checkpoint", []), "point")
        self.assertEqual(u(sans_trace, "checkpoint", []), "aucune")
        agenda = dict(sans_trace, canal_type="agenda")
        regle = {"axe": "event_change", "cible": "any", "niveau": "urgent"}
        self.assertEqual(u(agenda, None, [regle]), "immediate")
        self.assertEqual(u(sans_trace, None, [regle]), "aucune")
        self.assertEqual(u(agenda, None, []), "aucune")
        self.assertEqual(u({"urgence": "aucune"}, "urgent", []), "aucune")


class TestRecordedRule(unittest.TestCase):
    """visum#137: the rule that made a message urgent."""

    def test_recorded_only_when_it_gives_the_urgency(self):
        def rid(niveau, regle):
            return suivi.regle_d_urgence({"niveau": niveau, "regle": regle})
        self.assertEqual(rid("urgent", {"id": 4}), 4)
        self.assertEqual(rid("checkpoint", {"id": 4}), 4)
        self.assertIsNone(rid("follow", {"id": 4}))
        self.assertIsNone(rid("urgent", None))

    def test_a_calendar_change_follows_its_own_rule(self):
        m = {"urgence": "immediate", "regle_suivi_id": 4, "canal_type": "agenda"}
        def u(*regles, **kw):
            return triage.urgence_active(dict(m, **kw), None, list(regles))
        autre = _r(9, "event_change", "urgent", cible="modified")
        self.assertEqual(u(_r(4, "event_change", "urgent")), "immediate")
        self.assertEqual(u(autre), "aucune")
        self.assertEqual(u(dict(autre, remplacees=[6, 4])), "immediate")
        self.assertEqual(u(dict(autre, niveau="watch", remplacees=[4])), "aucune")
        self.assertEqual(u(_r(4, "sender", "urgent"), canal_type="chat_1a1"), "aucune")     # the rules of now decide

    def test_the_rules_a_rule_replaced(self):
        self.assertEqual(suivi.lignee(9, {9: 6, 6: 4, 4: None}), [6, 4])
        self.assertEqual(suivi.lignee(9, {9: 6, 6: 9}), [6, 9])

    def test_why_names_the_recorded_rule(self):
        e = triage.processing_state({"id": 1, "statut": "nouveau", "urgence": "immediate", "recu_le": "2026-12-09T08:00:00Z"},
                                    (), {"canal_type": "agenda", "regle_urgence": {"id": 4}})
        self.assertEqual((e["cause"], e["level"], e["rule"]), ("urgent", "urgent", {"id": 4}))

    def test_shown_with_the_message(self):
        with patch.object(services_suivi, "_une", side_effect=lambda _c, rid: {"id": rid}):
            self.assertEqual(services_suivi.regle_du_message(None, {"regle_suivi_id": 4}), {"id": 4})
            self.assertIsNone(services_suivi.regle_du_message(None, {"regle_suivi_id": None}))

    def test_migration_35_adds_the_column_once(self):
        for existantes, attendu in ((["id"], 1), (["id", "regle_suivi_id"], 0)):
            ddl = []

            class Con:
                def execute(self, sql, params=()):
                    if sql.startswith("PRAGMA"):
                        return _Res([(i, c) for i, c in enumerate(existantes)])
                    ddl.append(sql)
            schema.MIGRATIONS[35](Con())
            self.assertEqual(len(ddl), attendu)


if __name__ == "__main__":
    unittest.main()
