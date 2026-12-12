"""Pure unit tests for #282: with owner approval, modify or delete any event the owner organizes.

No database, no network, no server. Covers: organizer vs. block rules in `noyau/agenda.py`, attendee
cancellation/update alerts before approval, mode downgrade from `auto` to `proposal` for non-block events,
preserved guardrails (someone else's meeting, cancelled event, mode `never`), untagged subject handling across
both calendar connectors (Microsoft 365 and Google Calendar), and `None`-safe creation paths.
"""
import unittest

from assistant import i18n, services_agenda as sa
from assistant.connecteurs.gmail import agenda as gmail_agenda
from assistant.connecteurs.m365 import analyse as m365_analyse, connecteur as m365_connecteur
from assistant.erreurs import ErreurUsage
from assistant.noyau import agenda as ag, regles, temps

NOW = "2026-12-12T10:00:00Z"


def setUpModule():
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


def evt(id_=1, **kw):
    e = {
        "id": id_, "ref_evenement": "EV%d" % id_, "ical_uid": "UID%d" % id_,
        "sujet": "Personal entry", "debut": "2026-12-15T09:00:00Z", "fin": "2026-12-15T10:00:00Z",
        "annule": 0, "reponse_titulaire": "organizer", "montre_comme": "busy", "toute_journee": 0,
        "est_organisateur": 1, "bloc": 0, "type_evenement": "singleInstance", "vu_le": None,
    }
    e.update(kw)
    return e


class _ResetLang(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)


class TestAlertsAndGuardrails(_ResetLang):
    def codes(self, *args, **kwargs):
        al, dem = ag.alertes(*args, **kwargs)
        return {x["code"]: x["gravite"] for x in al}, al, dem

    def test_owner_organized_non_block_is_not_blocked_by_pas_un_bloc(self):
        personal = evt(1, bloc=0, est_organisateur=1)
        self.assertTrue(ag.est_modifiable(personal))
        for op, champs in (("supprimer", None), ("modifier", {"sujet": True})):
            codes, _, _ = self.codes(op, None, personal, [], [], [], None,
                                     ag.engagement_requis(op, champs=champs, ev=personal))
            self.assertNotIn("pas_un_bloc", codes, op)
            self.assertNotIn("bloquant", codes.values(), op)

    def test_someone_elses_meeting_stays_blocked_with_pas_un_bloc(self):
        other = evt(2, bloc=0, est_organisateur=0, reponse_titulaire="accepted")
        self.assertFalse(ag.est_modifiable(other))
        presents = [{"nom": "Attendee One", "role": "organisateur", "est_titulaire": False}]
        for op in ("supprimer", "modifier"):
            codes, al, _ = self.codes(op, None, other, presents, [], [], None,
                                      ag.engagement_requis(op, champs={"sujet": True}, ev=other))
            self.assertEqual(codes["pas_un_bloc"], "bloquant", op)
            self.assertNotIn("cancels_for_attendees", codes, op)
            self.assertNotIn("updates_for_attendees", codes, op)
            texte = next(x["texte"] for x in al if x["code"] == "pas_un_bloc")
            self.assertIn("organized by the owner", texte)
            self.assertIn("agenda reply --answer decline", texte)
        i18n.configurer("fr")
        _, al_fr, _ = self.codes("supprimer", None, other, presents, [], [], None,
                                 ag.engagement_requis("supprimer", ev=other))
        texte_fr = next(x["texte"] for x in al_fr if x["code"] == "pas_un_bloc")
        self.assertIn("organisés par le titulaire", texte_fr)
        self.assertIn("agenda reply --answer decline", texte_fr)

    def test_cancelled_owner_event_stays_blocked(self):
        cancelled = evt(3, bloc=0, est_organisateur=1, annule=1)
        for op in ("supprimer", "modifier"):
            codes, _, _ = self.codes(op, None, cancelled, [], [], [], None,
                                     ag.engagement_requis(op, champs={"sujet": True}, ev=cancelled))
            self.assertEqual(codes["evenement_annule"], "bloquant", op)

    def test_owner_still_cannot_reply_to_own_event(self):
        own = evt(4, bloc=0, est_organisateur=1)
        codes, _, _ = self.codes("repondre", "decliner", own, [], [], [], None,
                                 ag.engagement_requis("repondre", "decliner"))
        self.assertEqual(codes["titulaire_organisateur"], "bloquant")

    def test_deleting_event_with_attendees_warns_before_approval(self):
        meeting = evt(5, bloc=0, est_organisateur=1, sujet="Weekly sync")
        presents = [
            {"nom": "Owner Example", "role": "organisateur", "est_titulaire": True},
            {"nom": "Attendee One", "role": "requis", "est_titulaire": False},
            {"nom": "Attendee Two", "role": "facultatif", "est_titulaire": False},
        ]
        codes, al, _ = self.codes("supprimer", None, meeting, presents, [], [], None,
                                  ag.engagement_requis("supprimer", ev=meeting))
        self.assertEqual(codes["cancels_for_attendees"], "attention")
        self.assertNotIn("bloquant", codes.values())
        texte = next(x["texte"] for x in al if x["code"] == "cancels_for_attendees")
        self.assertIn("CANCELS", texte)
        self.assertIn("Attendee One", texte)
        self.assertIn("Attendee Two", texte)
        self.assertNotIn("Owner Example", texte)

        i18n.configurer("fr")
        _, al_fr, _ = self.codes("supprimer", None, meeting, presents, [], [], None,
                                 ag.engagement_requis("supprimer", ev=meeting))
        texte_fr = next(x["texte"] for x in al_fr if x["code"] == "cancels_for_attendees")
        self.assertIn("ANNULE", texte_fr)
        self.assertIn("Attendee One", texte_fr)

    def test_deleting_event_without_other_attendees_has_no_cancellation_alert(self):
        personal = evt(6, bloc=0, est_organisateur=1)
        for presents in ([], None, [{"nom": "Owner Example", "role": "organisateur", "est_titulaire": True}]):
            codes, _, _ = self.codes("supprimer", None, personal, presents, [], [], None,
                                     ag.engagement_requis("supprimer", ev=personal))
            self.assertNotIn("cancels_for_attendees", codes)

    def test_modifying_event_with_attendees_warns_before_approval(self):
        meeting = evt(7, bloc=0, est_organisateur=1, sujet="Project review")
        presents = [
            {"nom": "Owner Example", "role": "organisateur", "est_titulaire": True},
            {"nom": "Attendee One", "role": "requis", "est_titulaire": False},
        ]
        codes, al, _ = self.codes("modifier", None, meeting, presents, [], [], None,
                                  ag.engagement_requis("modifier", champs={"sujet": True}, ev=meeting))
        self.assertEqual(codes["updates_for_attendees"], "attention")
        self.assertNotIn("bloquant", codes.values())
        texte = next(x["texte"] for x in al if x["code"] == "updates_for_attendees")
        self.assertIn("Attendee One", texte)

        i18n.configurer("fr")
        _, al_fr, _ = self.codes("modifier", None, meeting, presents, [], [], None,
                                 ag.engagement_requis("modifier", champs={"sujet": True}, ev=meeting))
        texte_fr = next(x["texte"] for x in al_fr if x["code"] == "updates_for_attendees")
        self.assertIn("MODIFIE", texte_fr)
        self.assertIn("Attendee One", texte_fr)

    def test_creation_and_none_fields_never_crash(self):
        self.assertFalse(ag.est_modifiable(None))
        self.assertFalse(ag.est_modifiable({}))
        self.assertFalse(ag.est_modifiable({"bloc": None, "est_organisateur": None}))
        self.assertTrue(ag.est_modifiable({"bloc": None, "est_organisateur": 1}))
        # Creation paths: ev is None
        codes_c, _, _ = self.codes("creer", None, None, [], [], [], None, ag.engagement_requis("creer"))
        self.assertNotIn("pas_un_bloc", codes_c)
        self.assertNotIn("cancels_for_attendees", codes_c)
        codes_r, _, _ = self.codes(
            "reunion", None, None, [{"nom": "Attendee One", "est_titulaire": False}], [], [], None,
            ag.engagement_requis("reunion", champs={"invites": [{"adresse": "attendee-one@example.com", "role": "requis"}]}),
            invites=[{"adresse": "attendee-one@example.com", "role": "requis"}], hors_domaine=[], teams=True,
        )
        self.assertNotIn("pas_un_bloc", codes_r)
        self.assertNotIn("cancels_for_attendees", codes_r)
        self.assertNotIn("updates_for_attendees", codes_r)
        # Missing/None name in presents
        codes_n, al_n, _ = self.codes(
            "supprimer", None, {"bloc": None, "est_organisateur": 1},
            [{"nom": None, "est_titulaire": False}], [], [], None,
            ag.engagement_requis("supprimer", ev={"bloc": None, "est_organisateur": 1}),
        )
        self.assertEqual(codes_n["cancels_for_attendees"], "attention")
        self.assertIn("?", next(x["texte"] for x in al_n if x["code"] == "cancels_for_attendees"))


class TestEngagementWording(_ResetLang):
    def test_delete_non_block_talks_about_event_not_block(self):
        personal = evt(1, bloc=0, est_organisateur=1)
        e_en = ag.engagement_requis("supprimer", ev=personal)
        self.assertEqual(e_en["requis"], "non")
        self.assertIn("event", e_en["raison"].lower())
        self.assertNotIn("block", e_en["raison"].lower())

        i18n.configurer("fr")
        e_fr = ag.engagement_requis("supprimer", ev=personal)
        self.assertEqual(e_fr["requis"], "non")
        self.assertIn("événement", e_fr["raison"].lower())
        self.assertNotIn("bloc", e_fr["raison"].lower())

    def test_delete_block_or_none_keeps_block_wording(self):
        bloc = evt(2, bloc=1, est_organisateur=1)
        for target in (bloc, None):
            e = ag.engagement_requis("supprimer", ev=target)
            self.assertEqual(e["requis"], "non")
            self.assertIn("block", e["raison"].lower())

    def test_modify_schedule_fields_in_french_and_english(self):
        personal = evt(3, bloc=0, est_organisateur=1)
        for field in ("debut", "fin", "montre_comme", "journee", "start", "end", "shown_as", "shown-as", "day"):
            self.assertEqual(ag.engagement_requis("modifier", champs={field: True}, ev=personal)["requis"], "oui", field)
        for field in ("sujet", "topic", "lieu", "location", "corps", "body"):
            self.assertEqual(ag.engagement_requis("modifier", champs={field: True}, ev=personal)["requis"], "non", field)


class TestApprovalProtection(_ResetLang):
    AUTO_RULE = {"envoi": "auto", "marque": "ninja", "regle_mode_id": 12, "mandat_id": 3,
                 "engagement_mandat_id": 3, "explication": []}
    NEVER_RULE = {"envoi": "jamais", "marque": "ninja", "regle_mode_id": 15, "mandat_id": None, "explication": []}
    NO_RULE = {"envoi": "proposition", "marque": "ninja", "regle_mode_id": None, "mandat_id": None, "explication": []}

    def test_non_block_never_auto_requires_approval(self):
        personal = evt(1, bloc=0, est_organisateur=1)
        bloc = evt(2, bloc=1, est_organisateur=1)
        mandat = {"etat": "actif", "parole_id": 1, "parole_statut": "verifiee", "expire_le": None}
        for op in ("supprimer", "modifier"):
            # Block stays auto under an auto mandate
            m_bloc = ag.mode_agenda(self.AUTO_RULE, "non", op, bloc)
            self.assertEqual(m_bloc["envoi"], "auto", op)
            # Non-block event is downgraded to proposal (keeps mandate ids for commitment checks)
            m_ev = ag.mode_agenda(self.AUTO_RULE, "non", op, personal)
            self.assertEqual(m_ev["envoi"], "proposition", op)
            self.assertEqual(m_ev["engagement_mandat_id"], 3)
            self.assertTrue(any("not an assistant block" in line for line in m_ev["explication"]))

            # Without approval -> refused
            refus_no = regles.controler_agenda({"mode": m_ev, "auto_suspendu": False, "parole": None,
                                                "mandat": mandat, "maintenant": NOW, "verification": "notes"})
            self.assertEqual([r["code"] for r in refus_no], ["parole_absente"], op)
            # Declared approval under verified mode -> refused
            refus_unv = regles.controler_agenda({"mode": m_ev, "auto_suspendu": False,
                                                 "parole": {"statut_verif": "non_verifiee", "source": "declaree"},
                                                 "mandat": mandat, "maintenant": NOW, "verification": "notes"})
            self.assertEqual([r["code"] for r in refus_unv], ["parole_non_verifiee"], op)
            # Verified approval -> allowed
            refus_ok = regles.controler_agenda({"mode": m_ev, "auto_suspendu": False,
                                                "parole": {"statut_verif": "verifiee", "source": "notes"},
                                                "mandat": mandat, "maintenant": NOW, "verification": "notes"})
            self.assertEqual(refus_ok, [], op)
            # Declared approval under verify=none -> allowed
            refus_decl = regles.controler_agenda({"mode": m_ev, "auto_suspendu": False,
                                                  "parole": {"statut_verif": "non_verifiee", "source": "declaree"},
                                                  "mandat": mandat, "maintenant": NOW, "verification": "none"})
            self.assertEqual(refus_decl, [], op)

    def test_mode_never_is_not_weakened(self):
        personal = evt(1, bloc=0, est_organisateur=1)
        for op in ("supprimer", "modifier"):
            m = ag.mode_agenda(self.NEVER_RULE, "non", op, personal)
            self.assertEqual(m["envoi"], "jamais", op)
            refus = regles.controler_agenda({"mode": m, "auto_suspendu": False,
                                             "parole": {"statut_verif": "verifiee", "source": "notes"},
                                             "mandat": None, "maintenant": NOW, "verification": "notes"})
            self.assertEqual([r["code"] for r in refus], ["mode_jamais"], op)

    def test_creation_with_ev_none_keeps_existing_mode(self):
        self.assertEqual(ag.mode_agenda(self.AUTO_RULE, "oui", "creer", None)["envoi"], "auto")
        self.assertEqual(ag.mode_agenda(self.NO_RULE, "oui", "creer", None)["envoi"], "jamais")
        self.assertEqual(ag.mode_agenda(self.NO_RULE, "non", "supprimer", evt(1, bloc=0))["envoi"], "proposition")


class TestSubjectAndConnectors(_ResetLang):
    def test_champs_keeps_tag_for_block_and_omits_it_for_owner_event(self):
        personal = evt(1, bloc=0, est_organisateur=1)
        bloc = evt(2, bloc=1, est_organisateur=1)
        self.assertEqual(sa._champs({"sujet": "Dentist"}, "modifier", ev=personal), {"sujet": "Dentist"})
        self.assertEqual(sa._champs({"sujet": "Focus"}, "modifier", ev=bloc), {"sujet": "[Bloc assistant] Focus"})
        self.assertEqual(sa._champs({"sujet": "Dentist"}, "modifier", ev=None), {"sujet": "Dentist"})
        c_create = sa._champs({"sujet": "Focus", "debut": "2026-12-15T14:00", "fin": "2026-12-15T15:00"}, "creer")
        self.assertEqual(c_create["sujet"], "[Bloc assistant] Focus")
        with self.assertRaises(ErreurUsage):
            sa._champs({"sujet": "   "}, "modifier", ev=personal)

    def test_both_connectors_preserve_untagged_subject_on_modify(self):
        m365_body = m365_analyse.corps_modification({"sujet": "Dentist"})
        self.assertEqual(m365_body, {"subject": "Dentist"})
        self.assertEqual(m365_analyse.corps_modification({"sujet": "[Bloc assistant] Focus"}),
                         {"subject": "[Bloc assistant] Focus"})
        with self.assertRaises(ValueError):
            m365_analyse.corps_modification({"sujet": "   "})

        gcal_body = gmail_agenda.corps_modification({"sujet": "Dentist"})
        self.assertEqual(gcal_body, {"summary": "Dentist"})
        self.assertEqual(gmail_agenda.corps_modification({"sujet": "[Bloc assistant] Focus"}),
                         {"summary": "[Bloc assistant] Focus"})

        self.assertEqual(m365_connecteur.requete_agenda("modifier", None, None, True, {"sujet": "Dentist"})["corps"],
                         {"subject": "Dentist"})
        self.assertEqual(gmail_agenda.requete_agenda("modifier", None, None, True, {"sujet": "Dentist"})["corps"],
                         {"summary": "Dentist"})
        self.assertEqual(m365_connecteur.requete_agenda("supprimer", None, None, True, {})["methode"], "DELETE")
        self.assertEqual(gmail_agenda.requete_agenda("supprimer", None, None, True, {})["methode"], "DELETE")


if __name__ == "__main__":
    unittest.main()
