"""Pure unit tests for `to-handle` by conversation (visum#25): the grouping, the sections and their order, the cases,
`--awaiting-reply`, and the screen. No database, no server, no network."""
import unittest

from assistant import services_etat as se
from assistant.noyau import conversations as conv

MAINTENANT = "2026-12-08T10:00:00Z"        # a Tuesday
CANAUX = {10: {"titre": "Nadia", "type": "chat_1a1"}, 20: {"titre": "Team", "type": "chat_groupe"},
          30: {"titre": "Offer", "type": "conversation_mail"}, 40: {"titre": "Kofi", "type": "conversation_mail"},
          50: {"titre": "Marc", "type": "chat_1a1"}}


def _p(mid, canal, etat, cause="known_sender", recu_le="2026-12-08T08:00:00Z", urgence="aucune", covered_by=None):
    return ({"id": mid, "canal_id": canal, "recu_le": recu_le, "urgence": urgence},
            {"state": etat, "cause": cause, "covered_by": covered_by})


PAIRES = [
    _p(1, 20, "to_handle", recu_le="2026-12-08T07:00:00Z"),
    _p(2, 20, "to_handle", recu_le="2026-12-08T09:00:00Z"),
    _p(3, 20, "to_confirm", cause="group_interleaved", covered_by=9),
    _p(4, 20, "informational", cause="automated_sender"),
    _p(5, 10, "to_validate", cause="proposal", recu_le="2026-12-07T08:00:00Z"),
    _p(6, 30, "to_handle", cause="urgent", urgence="immediate", recu_le="2026-12-08T09:30:00Z"),
    _p(7, 40, "to_handle", cause="first_contact", recu_le="2026-12-05T08:00:00Z"),
    _p(8, 50, "to_confirm", cause="holding_reply", covered_by=12),
    _p(11, 60, "informational", cause="automated_sender"),
    _p(13, 70, "to_read", cause="copy"),
    _p(14, 80, "closed", cause="explicit_status"),
]


def _par_id(groupes):
    return {g["conversation"]: g for g in groupes}


class TestGrouper(unittest.TestCase):
    def test_one_entry_per_conversation_closed_left_out(self):
        self.assertEqual(sorted(_par_id(conv.grouper(PAIRES, CANAUX))), [10, 20, 30, 40, 50, 60, 70])

    def test_strongest_state_and_its_messages(self):
        g = _par_id(conv.grouper(PAIRES, CANAUX))[20]
        self.assertEqual((g["etat"], g["section"], g["messages"], g["ids"]), ("to_handle", "a_traiter", 2, [1, 2]))
        self.assertEqual((g["titre"], g["canal_type"]), ("Team", "chat_groupe"))
        self.assertEqual((g["derniere_reception"], g["plus_ancien"]), ("2026-12-08T09:00:00Z", "2026-12-08T07:00:00Z"))

    def test_messages_to_confirm_in_a_stronger_conversation_are_kept(self):
        g = _par_id(conv.grouper(PAIRES, CANAUX))
        self.assertEqual(g[20]["a_confirmer"], [3])
        self.assertEqual((g[50]["section"], g[50]["a_confirmer"], g[50]["couvert_par"]), ("a_confirmer", [], 12))

    def test_to_validate_goes_with_to_handle(self):
        g = _par_id(conv.grouper(PAIRES, CANAUX))[10]
        self.assertEqual((g["etat"], g["section"], g["a_valider"]), ("to_validate", "a_traiter", [5]))

    def test_first_contacts(self):
        g = _par_id(conv.grouper(PAIRES, CANAUX))
        self.assertEqual((g[40]["section"], g[40]["premier_contact"]), ("premiers_contacts", True))
        mixte = conv.grouper([_p(1, 40, "to_handle", cause="first_contact"), _p(2, 40, "to_handle")], CANAUX)
        self.assertEqual((mixte[0]["section"], mixte[0]["premier_contact"]), ("a_traiter", False))

    def test_strongest_urgency(self):
        g = conv.grouper([_p(1, 20, "to_handle"), _p(2, 20, "to_read", urgence="point")], CANAUX)[0]
        self.assertEqual(g["urgence"], "point")


class TestSections(unittest.TestCase):
    def test_order_urgency_then_oldest_waiting(self):
        sections = conv.par_section(conv.grouper(PAIRES, CANAUX))
        self.assertEqual([c["conversation"] for c in sections["a_traiter"]], [30, 10, 20])
        self.assertEqual(list(sections), ["a_traiter", "premiers_contacts", "a_confirmer", "a_lire"])

    def test_all_adds_the_hidden_sections(self):
        sections = conv.par_section(conv.grouper(PAIRES, CANAUX), tous=True)
        self.assertEqual([c["conversation"] for c in sections["informatifs"]], [60])
        self.assertEqual(sections["traites"], [])

    def test_counts(self):
        self.assertEqual(conv.comptes_sections(conv.grouper(PAIRES, CANAUX)),
                         {"a_traiter": 3, "premiers_contacts": 1, "a_confirmer": 1, "a_lire": 1, "informatifs": 1,
                          "traites": 0})


class TestJoursOuvres(unittest.TestCase):
    def test_working_days(self):
        self.assertEqual(conv.jours_ouvres_entre(MAINTENANT, "2026-12-08T18:00:00Z"), 0)
        self.assertEqual(conv.jours_ouvres_entre(MAINTENANT, "2026-12-10T10:00:00Z"), 2)
        self.assertEqual(conv.jours_ouvres_entre("2026-12-11T10:00:00Z", "2026-12-14T10:00:00Z"), 1)   # Fri -> Mon
        self.assertEqual(conv.jours_ouvres_entre(MAINTENANT, "2026-12-04"), -2)

    def test_ago(self):
        self.assertEqual(conv.il_y_a("2026-12-08T09:45:00Z", MAINTENANT), ("min", 15))
        self.assertEqual(conv.il_y_a("2026-12-08T07:00:00Z", MAINTENANT), ("h", 3))
        self.assertEqual(conv.il_y_a("2026-12-05T10:00:00Z", MAINTENANT), ("d", 3))


DOSSIERS = [{"id": 2, "titre": "Lease", "etat": "attente_titulaire", "echeance": None},
            {"id": 1, "titre": "Audit", "etat": "attente_titulaire", "echeance": "2026-12-10T08:00:00Z"},
            {"id": 3, "titre": "Quote", "etat": "attente_tiers", "echeance": "2026-12-04T08:00:00Z"},
            {"id": 4, "titre": "Open", "etat": "ouvert", "echeance": "2026-12-09T08:00:00Z"}]


class TestDossiers(unittest.TestCase):
    def test_waiting_for_the_owner_nearest_deadline_first(self):
        d = conv.dossiers_en_attente(DOSSIERS, "attente_titulaire", MAINTENANT)
        self.assertEqual([(x["dossier"], x["jours_ouvres"]) for x in d], [(1, 2), (2, None)])

    def test_waiting_for_a_third_party_overdue(self):
        d = conv.dossiers_en_attente(DOSSIERS, "attente_tiers", MAINTENANT)
        self.assertEqual([(x["dossier"], x["jours_ouvres"]) for x in d], [(3, -2)])


DERNIERS = [
    {"canal_id": 10, "titre": "Nadia", "canal_type": "chat_1a1", "emetteur": "titulaire",
     "recu_le": "2026-12-04T08:00:00Z", "mode": None},
    {"canal_id": 20, "titre": "Team", "canal_type": "chat_groupe", "emetteur": "assistant",
     "recu_le": "2026-12-07T08:00:00Z", "mode": "auto"},
    {"canal_id": 30, "titre": "Offer", "canal_type": "conversation_mail", "emetteur": "autrui",
     "recu_le": "2026-12-07T08:00:00Z", "mode": None},
    {"canal_id": 40, "titre": "Notes", "canal_type": "notes", "emetteur": "titulaire",
     "recu_le": "2026-12-07T08:00:00Z", "mode": None},
    {"canal_id": 50, "titre": "Marc", "canal_type": "chat_1a1", "emetteur": "assistant_presume",
     "recu_le": "2026-10-01T08:00:00Z", "mode": None},
]


class TestAttenteReponse(unittest.TestCase):
    def test_last_word_is_ours_oldest_first(self):
        lignes = conv.attente_reponse(DERNIERS, "2026-11-08T00:00:00Z", MAINTENANT, {10: (7, "2026-12-10T08:00:00Z")})
        self.assertEqual([(x["conversation"], x["dernier_mot"], x["mode"]) for x in lignes],
                         [(10, "titulaire", None), (20, "assistant", "auto")])
        self.assertEqual((lignes[0]["depuis_jours"], lignes[0]["dossier"], lignes[0]["jours_ouvres"]), (2, 7, 2))
        self.assertIsNone(lignes[1]["jours_ouvres"])

    def test_view_keeps_the_latest_message_of_a_tie_and_lists_third_party_cases(self):
        derniers = [dict(DERNIERS[1], emetteur="autrui"), DERNIERS[1]]
        vue = se.vue_attente_reponse(derniers, {}, DOSSIERS, "2026-11-08T00:00:00Z", MAINTENANT)
        self.assertEqual((vue["total"], [d["dossier"] for d in vue["dossiers"]]), (1, [3]))


class TestVue(unittest.TestCase):
    def test_shape(self):
        vue = se.vue_conversations(PAIRES, CANAUX, 50, MAINTENANT, dossiers=DOSSIERS)
        self.assertEqual((vue["total"], vue["dossiers_en_attente"]), (4, 2))
        a_lire = vue["a_confirmer"][0]          # visum#132: the reply to read, then the command that settles
        self.assertTrue(a_lire["voir"].endswith("message show 12"))
        self.assertTrue(a_lire["commande"].endswith("message confirm 50 --outcome settled|to_reply"))
        premiere = vue["a_traiter"][0]
        self.assertEqual(set(premiere) >= {"conversation", "canal_type", "etat", "messages",
                                           "derniere_reception_paris", "urgence", "premier_contact"}, True)
        self.assertNotIn("informatifs", vue)
        self.assertIn("caches", vue)

    def test_limit_per_section_and_all(self):
        vue = se.vue_conversations(PAIRES, CANAUX, 1, MAINTENANT, tous=True)
        self.assertEqual((len(vue["a_traiter"]), vue["conversations"]["a_traiter"]), (1, 3))
        self.assertEqual(len(vue["informatifs"]), 1)


class TestEcran(unittest.TestCase):
    def test_sections_in_order(self):
        vue = se.vue_conversations(PAIRES, CANAUX, 50, MAINTENANT, dossiers=DOSSIERS)
        lignes = se.texte_a_traiter(vue, MAINTENANT)
        titres = [l for l in lignes if l.startswith("── ")]
        self.assertEqual(len(titres), 5)        # to handle, first contacts, to confirm, to read, cases
        self.assertTrue(lignes[0].startswith("4 "))
        self.assertTrue(any(l.startswith(" ! #30") for l in lignes))

    def test_what_the_agent_must_see_is_on_the_screen(self):
        vue = se.vue_conversations(PAIRES, CANAUX, 50, MAINTENANT)
        vue["a_traiter"][0]["a_noter"] = ["draft note"]
        vue["suites"] = [{"message_id": 7, "titre": "T", "a_faire": "call back", "ticket": "X-1",
                          "relance_paris": "2026-12-10T09:00+01:00", "suite": "settle it"}]
        vue["clos_sans_reponse"] = [{"message_id": 8, "titre": "U", "ticket": "X-2", "recu_paris": "2026-12-09T09:00+01:00",
                                     "suite": "answer it"}]
        ecran = "\n".join(se.texte_a_traiter(vue, MAINTENANT))
        for attendu in ("→ draft note", "#7", "call back", "X-1", "→ settle it", "#8", "X-2", "→ answer it"):
            self.assertIn(attendu, ecran)

    def test_generic_rendering_kept_for_the_other_views(self):
        self.assertIsNone(se.texte_a_traiter({"messages": [], "total": 0}, MAINTENANT))
        self.assertIsNone(se.texte_a_traiter({"pourquoi": []}, MAINTENANT))
        vue = se.vue_conversations(PAIRES, CANAUX, 50, MAINTENANT)
        vue["point"] = "8h"
        self.assertIsNone(se.texte_a_traiter(vue, MAINTENANT))

    def test_awaiting_reply_screen(self):
        vue = se.vue_attente_reponse(DERNIERS, {}, DOSSIERS, "2026-11-08T00:00:00Z", MAINTENANT)
        lignes = se.texte_a_traiter(vue, MAINTENANT)
        self.assertEqual(len(lignes), 2 + 2 + 2)       # summary, header, 2 conversations, cases title, 1 case


if __name__ == "__main__":
    unittest.main()
