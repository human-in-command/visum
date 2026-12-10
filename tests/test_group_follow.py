"""Groups (visum#134): a rule set on a group decides alone, for `to-handle` and for the wake-up; with no rule, one shared
definition of participation stands in. Pure: the database reads are replaced, no server, no network."""
import unittest
from unittest import mock

from assistant import collecte, services_suivi, services_triage
from assistant.noyau import depot, suivi, triage

NADIA, KOFI = 11, 12            # invented people: Nadia is known, Kofi is not
GROUPE = 5
RECU = "2026-11-30T10:00:00Z"
ACTIF, MUET = "2026-11-01T10:00:00Z", "2026-03-01T10:00:00Z"     # the owner's last message in the group


def regle(niveau, axe="conversation", **kw):
    return dict({"id": 1, "axe": axe, "niveau": niveau, "cible": None, "personne_id": None, "sujet_id": None,
                 "compte_id": None, "canal_id": GROUPE if axe == "conversation" else None}, **kw)


def tri(regles, dernier, auteur=NADIA, canal_type="chat_groupe"):
    """(state, level) of the message for the triage list, as `services_triage._lire` derives it."""
    m = {"id": 1, "statut": "nouveau", "emetteur": "autrui", "de_titulaire": 0, "auteur_personne_id": auteur,
         "auteur_nature": "humain", "auteur_nom": "X", "canal_id": GROUPE, "canal_type": canal_type, "recu_le": RECU,
         "urgence": "aucune"}
    ctx = {"canal_type": canal_type, "connus": {NADIA}, "titulaire_participe": suivi.participe(dernier, RECU)}
    ctx.update(services_triage.niveau_regle(regles, m))
    e = triage.processing_state(m, (), ctx)
    return e["state"], e["level"]


def collecter(regles, dernier, auteur=NADIA, mention=False, nature="humain", canal_type="chat_groupe", **m):
    """The collected message, up to what the wake-up planner receives -> (level, wakes?)."""
    lot = {"regles_suivi": regles, "connus": {NADIA}, "canaux_suivi": {GROUPE: {"ref_externe": None, "compte_id": None}}}
    message = dict({"auteur_nom": "X", "recu_le": RECU, "mentionne_titulaire": mention}, **m)
    with mock.patch.object(services_triage, "dernier_ecrit", return_value=dernier):
        niveau = collecte._niveau_entrant(None, lot, message, GROUPE, canal_type, auteur, False, nature, None, RECU)
    entrant = collecte.regles.message_entrant_concerne(
        {"emetteur": "autrui", "auteur_nature": nature, "auteur_nom": "X", "auteur_mail": m.get("auteur_mail")},
        {"type": canal_type}, {"groupe_suivi": suivi.reveille(niveau, canal_type, mention)})
    return niveau["niveau"], entrant


class TestDecidedGroup(unittest.TestCase):
    def test_the_rule_decides_alone_on_both_sides(self):
        for niveau, etat, reveil in (("urgent", "to_handle", True), ("follow", "to_handle", True),
                                     ("checkpoint", "to_handle", False), ("watch", "to_read", False),
                                     ("mute", "informational", False)):
            for dernier in (ACTIF, MUET, None):
                for auteur in (NADIA, KOFI):
                    for mention in (False, True):
                        cas = (niveau, dernier, auteur, mention)
                        self.assertEqual(tri([regle(niveau)], dernier, auteur), (etat, niveau), cas)
                        attendu = reveil or (mention and niveau == "checkpoint")       # visum#175
                        self.assertEqual(collecter([regle(niveau)], dernier, auteur, mention), (niveau, attendu), cas)

    def test_an_unknown_mention_does_not_lift_a_checkpoint_rule(self):
        self.assertFalse(collecter([regle("checkpoint")], ACTIF, mention=None)[1])
        self.assertFalse(suivi.reveille({"niveau": "checkpoint", "regle": regle("checkpoint")}, "chat_1a1", True))

    def test_a_rule_on_the_sender_stays_stronger(self):
        regles = [regle("mute"), regle("follow", "sender", id=2, personne_id=NADIA)]
        self.assertEqual(tri(regles, None), ("to_handle", "follow"))
        self.assertEqual(collecter(regles, None), ("follow", True))

    def test_a_bot_never_wakes(self):
        self.assertFalse(collecter([regle("follow")], ACTIF, nature="machine")[1])
        self.assertFalse(collecter([regle("follow")], ACTIF, auteur_mail="no-reply@example.com")[1])


class TestUndecidedGroup(unittest.TestCase):
    def test_both_sides_agree(self):
        for canal_type in ("chat_groupe", "canal_equipe"):
            for dernier, auteur, etat, niveau, reveil in (
                    (ACTIF, NADIA, "to_handle", "follow", True), (ACTIF, KOFI, "to_handle", "checkpoint", False),
                    (MUET, NADIA, "to_read", "watch", False), (MUET, KOFI, "informational", "mute", False),
                    (None, NADIA, "to_read", "watch", False)):
                cas = (canal_type, dernier, auteur)
                self.assertEqual(tri([], dernier, auteur, canal_type), (etat, niveau), cas)
                self.assertEqual(collecter([], dernier, auteur, canal_type=canal_type), (niveau, reveil), cas)

    def test_a_mention_always_wakes(self):
        for dernier in (ACTIF, MUET, None):
            for auteur in (NADIA, KOFI):
                self.assertTrue(collecter([], dernier, auteur, mention=True)[1], (dernier, auteur))
        self.assertFalse(collecter([], None, nature="machine", mention=True)[1])

    def test_a_mention_does_not_lift_another_rule(self):
        self.assertFalse(collecter([regle("mute", "sender", personne_id=NADIA)], None, mention=True)[1])
        self.assertFalse(suivi.reveille({"niveau": "watch", "regle": None}, "conversation_mail", True))

    def test_participation(self):
        for dernier, attendu in (("2026-08-02T10:00:00Z", True), ("2026-08-02T09:59:59Z", False),
                                 ("2026-12-05T10:00:00Z", True), (None, False)):     # 120 days before, or since
            self.assertEqual(suivi.participe(dernier, RECU), attendu, dernier)


class TestSuggestion(unittest.TestCase):
    def groupe(self, n, **kw):
        return dict({"canal_id": n, "titre": "Group %d" % n, "canal_type": "chat_groupe", "ref_externe": None,
                     "compte_id": 2, "sujet_id": None, "messages": 10 - n}, **kw)

    def sans_decision(self, groupes, regles):
        with mock.patch.object(depot, "tous", return_value=groupes), \
                mock.patch.object(services_suivi, "regles_actives", return_value=regles):
            return [g["canal_id"] for g in services_suivi.groupes_sans_decision(None, RECU)]

    def test_a_decided_group_is_left_out(self):
        groupes = [self.groupe(1), self.groupe(5), self.groupe(6, canal_type="canal_equipe", ref_externe="team-1/19:x"),
                   self.groupe(7, sujet_id=4)]
        self.assertEqual(self.sans_decision(groupes, []), [1, 5, 6, 7])
        self.assertEqual(self.sans_decision(groupes, [regle("watch"), regle("mute", "team", cible="team-1"),
                                                      regle("mute", "topic", sujet_id=4)]), [1])

    def test_a_rule_on_a_person_decides_no_group(self):
        self.assertEqual(self.sans_decision([self.groupe(1)], [regle("mute", "sender", personne_id=NADIA)]), [1])

    def test_the_welcome_line(self):
        self.assertIsNone(services_suivi.ligne_groupes([]))
        ligne = services_suivi.ligne_groupes([self.groupe(n, titre="T" * 60 if n == 1 else "Group %d" % n)
                                              for n in range(1, 6)])
        self.assertIn("5 ", ligne)
        self.assertIn("(#3)", ligne)
        self.assertNotIn("(#4)", ligne)
        self.assertNotIn("T" * 41, ligne)
        self.assertIn("follow set --conversation ID", ligne)
        self.assertNotIn("\n", ligne)

    def test_the_line_of_a_message(self):
        with mock.patch.object(depot, "tous", return_value=[self.groupe(1), self.groupe(GROUPE)]), \
                mock.patch.object(services_suivi, "regles_actives", return_value=[regle("follow")]):
            lignes = services_suivi.lignes_groupes_lus(None, [1, GROUPE, None])
        self.assertEqual(list(lignes), [1])
        self.assertIn("follow set --conversation 1 ", lignes[1])
        self.assertEqual(services_suivi.lignes_groupes_lus(None, []), {})


if __name__ == "__main__":
    unittest.main()
