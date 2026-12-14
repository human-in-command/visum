"""Calendar reschedule dedup (visum#320): pure iCalendar extraction, connector parsers, and
collection in both orders (invite mail then agenda event, and the reverse), in one pass and in
two passes. Offline: in-memory SQLite only, synthetic identifiers, no account, no network."""
import base64
import sqlite3
import unittest
from unittest.mock import MagicMock, patch

from assistant import collecte
from assistant.connecteurs.base import ErreurConnecteur
from assistant.connecteurs.gmail import analyse as gmail_analyse
from assistant.connecteurs.imap import analyse as imap_analyse
from assistant.connecteurs.m365 import analyse as m365_analyse
from assistant.connecteurs.m365 import connecteur as m365_connecteur
from assistant.noyau import agenda as ag
from assistant.noyau import depot

MOI = {"adresses": ["owner@example.com"], "compte_id": None, "mail": "owner@example.com"}
NOW = "2026-12-10T09:00:00Z"


def _ical(method="REQUEST", uid="ical-1"):
    lignes = ["BEGIN:VCALENDAR", "VERSION:2.0"]
    if method:
        lignes.append("METHOD:%s" % method)
    lignes += ["BEGIN:VEVENT", "UID:%s" % uid, "SUMMARY:Weekly review", "END:VEVENT", "END:VCALENDAR"]
    return "\r\n".join(lignes) + "\r\n"


class TestExtraireIcal(unittest.TestCase):
    def test_unfolding_and_method(self):
        texte = ("BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\n"
                 "UID:ical-\r\n 1\r\nSUMMARY:Weekly\r\n review\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
        self.assertEqual(ag.extraire_ical(texte), {"ical_uid": "ical-1", "type_message_reunion": "request"})

    def test_valarm_ignored_and_uid_outside_vevent(self):
        texte = ("UID:outside-1\r\nBEGIN:VEVENT\r\nBEGIN:VALARM\r\nUID:alarm-1\r\nEND:VALARM\r\n"
                 "UID:ical-2\r\nEND:VEVENT\r\n")
        self.assertEqual(ag.extraire_ical(texte)["ical_uid"], "ical-2")
        self.assertIsNone(ag.extraire_ical("UID:outside-1\r\nBEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n")["ical_uid"])

    def test_cancel_and_no_method(self):
        self.assertEqual(ag.extraire_ical(_ical("CANCEL"))["type_message_reunion"], "cancel")
        r = ag.extraire_ical(_ical(None))
        self.assertEqual(r, {"ical_uid": "ical-1", "type_message_reunion": None})
        self.assertEqual(ag.extraire_ical(""), {"ical_uid": None, "type_message_reunion": None})
        self.assertEqual(ag.extraire_ical(None), {"ical_uid": None, "type_message_reunion": None})


class TestIdentifiants(unittest.TestCase):
    def test_pairs(self):
        self.assertEqual(ag.identifiants_evenement("ical-1", "evt-1"),
                         {("ical_uid", "ical-1"), ("event_id", "evt-1")})
        self.assertEqual(ag.identifiants_evenement(" ical-1 ", None), {("ical_uid", "ical-1")})
        self.assertEqual(ag.identifiants_evenement(), set())
        self.assertEqual(ag.FENETRE_DEDUP_AGENDA_MINUTES, 120)

    def test_correspond(self):
        ids = ag.identifiants_evenement("ical-1", "evt-1")
        existant = {"message_id": 7, "identifiants": ids, "recu_le": "2026-12-10T10:00:00Z", "apparie": False}
        self.assertEqual(ag.correspond_evenement(ids, "2026-12-10T11:59:00Z", [existant]), 7)
        self.assertIsNone(ag.correspond_evenement(ids, "2026-12-10T12:01:00Z", [existant]))
        self.assertIsNone(ag.correspond_evenement(ids, "2026-12-10T10:30:00Z",
                                                  [dict(existant, apparie=True)]))
        self.assertIsNone(ag.correspond_evenement(ag.identifiants_evenement("ical-2"),
                                                  "2026-12-10T10:30:00Z", [existant]))
        self.assertIsNone(ag.correspond_evenement(set(), "2026-12-10T10:30:00Z", [existant]))

    def test_closest_then_smallest_id(self):
        ids = ag.identifiants_evenement("ical-1")
        deux = [{"message_id": 9, "identifiants": ids, "recu_le": "2026-12-10T10:00:00Z"},
                {"id": 3, "ids": ids, "recu_le": "2026-12-10T10:10:00Z"},
                {"message_id": 5, "identifiants": ids, "recu_le": "2026-12-10T10:10:00Z"}]
        self.assertEqual(ag.correspond_evenement(ids, "2026-12-10T10:12:00Z", deux), 3)

    def test_raison(self):
        self.assertEqual(ag.raison_doublon_agenda(7), "covered_by_calendar_event #7")
        self.assertEqual(ag.raison_doublon_agenda("7"), "covered_by_calendar_event #7")


class TestParseurs(unittest.TestCase):
    def _raw_m365(self, otype="#microsoft.graph.eventMessageRequest", **kw):
        return dict({"id": "msg-1", "receivedDateTime": "2026-12-10T10:00:00Z",
                     "subject": "Weekly review",
                     "from": {"emailAddress": {"address": "nadia@example.com", "name": "Nadia"}},
                     "toRecipients": [{"emailAddress": {"address": "owner@example.com", "name": "Owner"}}],
                     "body": {"contentType": "text", "content": "Moved."},
                     "@odata.type": otype}, **kw)

    def test_m365_type(self):
        t = m365_analyse.type_message_reunion
        self.assertEqual(t(self._raw_m365()), "request")
        self.assertEqual(t(self._raw_m365(meetingMessageType="meetingCancelled")), "cancel")
        self.assertEqual(t(self._raw_m365("#microsoft.graph.eventMessage",
                                          meetingMessageType="meetingRequest")), "request")
        self.assertEqual(t(self._raw_m365("#microsoft.graph.eventMessage",
                                          meetingMessageType="meetingCancelled")), "cancel")
        self.assertIsNone(t(self._raw_m365("#microsoft.graph.message")))
        self.assertIsNone(t(self._raw_m365("#microsoft.graph.eventMessageResponse")))
        self.assertIsNone(t({}))

    def test_m365_identifiants_et_mail(self):
        evenement = {"id": "evt-1", "iCalUId": "ical-1"}
        self.assertEqual(m365_analyse.identifiants_evenement_mail(self._raw_m365(), evenement),
                         {("ical_uid", "ical-1"), ("event_id", "evt-1")})
        self.assertEqual(m365_analyse.identifiants_evenement_mail(self._raw_m365()), set())
        m = m365_analyse.analyser_mail(self._raw_m365(), MOI, evenement=evenement)
        self.assertEqual((m["ical_uid"], m["evenement_ref"], m["type_message_reunion"]),
                         ("ical-1", "evt-1", "request"))
        sans = m365_analyse.analyser_mail(self._raw_m365(), MOI)
        self.assertEqual((sans["ical_uid"], sans["evenement_ref"], sans["type_message_reunion"]),
                         (None, None, "request"))

    def test_m365_404_non_bloquant(self):
        brut = self._raw_m365()
        message_initial = m365_analyse.analyser_mail(brut, MOI)

        def collecter(effet):
            sortie = {"messages": [], "canaux": [], "avertissements": [], "curseurs": {}}
            faux = MagicMock(side_effect=effet) if isinstance(effet, Exception) \
                else MagicMock(return_value=effet)
            with patch.object(m365_connecteur, "_suivre_indesirables", return_value=([], {}, None)), \
                 patch.object(m365_connecteur, "_pages_mails", return_value=([brut], True, None)), \
                 patch.object(m365_connecteur, "_mails_retenus", return_value=[(message_initial, brut)]), \
                 patch.object(m365_connecteur.graph, "obtenir", faux):
                m365_connecteur._collecter_mails({"mails_vus": []}, {}, MOI, sortie)
            return sortie, faux

        perdu, faux_perdu = collecter(ErreurConnecteur("gone", statut=404))
        faux_perdu.assert_called_once_with(
            "/me/messages/msg-1/microsoft.graph.eventMessage/event?$select=id,iCalUId")
        self.assertEqual(perdu["avertissements"], [])
        self.assertEqual(len(perdu["messages"]), 1)
        self.assertEqual(perdu["messages"][0]["type_message_reunion"], "request")
        self.assertIsNone(perdu["messages"][0]["ical_uid"])

        trouve, _ = collecter({"id": "evt-1", "iCalUId": "ical-1"})
        self.assertEqual((trouve["messages"][0]["ical_uid"], trouve["messages"][0]["evenement_ref"]),
                         ("ical-1", "evt-1"))

    def test_gmail_calendar_inline(self):
        def b64(texte):
            return base64.urlsafe_b64encode(texte.encode()).decode()
        brut = {"id": "msg-1", "threadId": "thread-1", "labelIds": ["INBOX"],
                "internalDate": "1794384600000",
                "payload": {"mimeType": "multipart/mixed",
                            "headers": [{"name": "From", "value": "Nadia <nadia@example.com>"},
                                        {"name": "To", "value": "owner@example.com"},
                                        {"name": "Subject", "value": "Weekly review"},
                                        {"name": "Message-ID", "value": "<msg-1@example.com>"}],
                            "parts": [{"mimeType": "text/plain", "partId": "0",
                                       "body": {"data": b64("Moved."), "size": 6}},
                                      {"mimeType": "text/calendar", "partId": "1",
                                       "body": {"data": b64(_ical()), "size": 90}}]}}
        m = gmail_analyse.analyser_message(brut)
        self.assertEqual((m["ical_uid"], m["evenement_ref"], m["type_message_reunion"]),
                         ("ical-1", None, "request"))
        brut["payload"]["parts"] = brut["payload"]["parts"][:1]
        m2 = gmail_analyse.analyser_message(brut)
        self.assertEqual((m2["ical_uid"], m2["type_message_reunion"]), (None, None))

    def test_imap_calendar(self):
        brut = (b"From: Nadia <nadia@example.com>\r\nTo: owner@example.com\r\n"
                b"Subject: Weekly review\r\nDate: Wed, 10 Dec 2026 10:00:00 +0000\r\n"
                b"Message-ID: <msg-1@example.com>\r\nMIME-Version: 1.0\r\n"
                b"Content-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n--b1\r\n"
                b"Content-Type: text/plain; charset=utf-8\r\n\r\nMoved.\r\n--b1\r\n"
                b"Content-Type: text/calendar; method=CANCEL; charset=utf-8\r\n"
                b"Content-Transfer-Encoding: 7bit\r\n\r\n" +
                _ical("CANCEL", "ical-9").encode() + b"--b1--\r\n")
        m = imap_analyse.analyser_rfc822("INBOX:1", brut, ("owner@example.com",))
        self.assertEqual((m["ical_uid"], m["evenement_ref"], m["type_message_reunion"]),
                         ("ical-9", None, "cancel"))


def _mail(ref="msg-1", recu="2026-12-10T10:00:00Z", **kw):
    m = {"canal_ref": "conv-1", "ref_message": ref, "ref_conversation": "conv-1",
         "internet_message_id": "imid-%s" % ref,
         "auteur_nom": "Nadia", "auteur_mail": "nadia@example.com", "auteur_compte_id": None,
         "de_titulaire": False, "recu_le": recu, "objet": "Weekly review",
         "corps_texte": "The meeting moved.", "a_pieces": False, "pieces": [], "images": [],
         "repond_a_ref": None, "destinataires": [{"nom": "Owner", "mail": "owner@example.com",
                                                  "role": "to"}],
         "ical_uid": "ical-1", "evenement_ref": "evt-1", "type_message_reunion": "request",
         "classe_source": "primary", "classification": None, "reponse_reunion": None,
         "mentionne_titulaire": None}
    m.update(kw)
    return m


def _ev(ref="evt-1", debut="2026-12-11T14:00:00Z", fin="2026-12-11T15:00:00Z", signature="sig-1", **kw):
    ev = {"ref_evenement": ref, "ical_uid": "ical-1", "sujet": "Weekly review",
          "debut": debut, "fin": fin, "organisateur_nom": "Nadia",
          "organisateur_mail": "nadia@example.com", "en_ligne": False, "annule": False,
          "modifie_source_le": "2026-12-10T10:05:00Z", "signature": signature, "participants": [],
          "toute_journee": False, "reponse_titulaire": "accepted", "est_organisateur": False,
          "montre_comme": "busy", "type_evenement": "singleInstance", "serie": None,
          "agenda_id": None, "agenda_nom": None, "signature_agenda": "agsig-1",
          "participants_requis": [], "participants_facultatifs": []}
    ev.update(kw)
    return ev


def _canal_mail():
    return {"ref": "conv-1", "type": "conversation_mail", "titre": "Weekly review", "membres": []}


class TestCollecteDedup(unittest.TestCase):
    def setUp(self):
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        depot.migrer(self.con)
        self.espace_id = depot.inserer(self.con, "espace",
                                       {"slug": "space1", "nom": "Space 1", "categorie": "pro"})
        self.compte_id = depot.inserer(self.con, "compte",
                                       {"slug": "account1", "espace_id": self.espace_id,
                                        "provider": "m365", "identifiant": "owner@example.com"})
        self.compte2_id = depot.inserer(self.con, "compte",
                                        {"slug": "account2", "espace_id": self.espace_id,
                                         "provider": "m365", "identifiant": "owner2@example.com"})
        self.passe_id = depot.inserer(self.con, "passe",
                                      {"debut": NOW, "connecteur": "m365",
                                       "compte_id": self.compte_id, "mode": "reel"})

    def tearDown(self):
        self.con.close()

    def _lot(self, compte_id=None):
        lot = collecte._nouveau_lot(self.con, "m365", NOW, self.passe_id,
                                    compte_id=self.compte_id if compte_id is None else compte_id,
                                    espace_id=self.espace_id)
        lot["adresses_titulaire"] = {"owner@example.com"}
        return lot

    def _ecrire(self, messages=(), evenements=(), now=NOW, compte_id=None, canaux=()):
        lot = self._lot(compte_id)
        if messages and not canaux:
            canaux = [_canal_mail()]
        resultat = {"canaux": list(canaux), "messages": list(messages),
                    "evenements": list(evenements)}
        infos, compte = collecte.ecrire_resultat(self.con, lot, resultat, now, set())
        return infos, compte, lot

    def _semer(self):
        infos, _, _ = self._ecrire(evenements=[_ev()])
        self.assertEqual(infos, [])

    def _agenda(self):
        return depot.tous(self.con, "SELECT m.id, m.ref_message, m.statut FROM message m "
                                    "JOIN canal c ON c.id=m.canal_id WHERE c.type='agenda' ORDER BY m.id")

    def _par_ref(self, ref):
        return depot.un(self.con, "SELECT id, statut FROM message WHERE ref_message=?", (ref,))

    def _liens(self, mid, type_=None):
        sql = "SELECT type, valeur FROM lien WHERE objet_table='message' AND objet_id=?"
        params = [mid]
        if type_:
            sql += " AND type=?"
            params.append(type_)
        return depot.tous(self.con, sql + " ORDER BY id", params)

    def _raison(self, mid):
        r = depot.un(self.con, "SELECT raison FROM message_statut WHERE message_id=? ORDER BY id DESC LIMIT 1",
                     (mid,))
        return r["raison"] if r else None

    def _clore(self, mid):
        depot.ajouter_etat(self.con, "message_statut", "message_id", mid, "clos",
                           par="code", raison="handled", le=NOW)

    def test_ordre1_meme_passe(self):
        self._semer()
        infos, _, _ = self._ecrire(messages=[_mail()],
                                   evenements=[_ev(debut="2026-12-11T16:00:00Z",
                                                   fin="2026-12-11T17:00:00Z", signature="sig-2")])
        mail = self._par_ref("msg-1")
        self.assertEqual(self._agenda(), [])
        self.assertEqual([i["id"] for i in infos], [mail["id"]])
        self.assertEqual(mail["statut"], "nouveau")
        self.assertEqual([l["valeur"] for l in self._liens(mail["id"], "agenda_dedup")], ["sig-2"])

    def test_ordre1_deux_passes(self):
        infos1, _, _ = self._ecrire(messages=[_mail()], evenements=[_ev()])
        self.assertEqual(len(infos1), 1)
        infos2, _, _ = self._ecrire(evenements=[_ev(debut="2026-12-11T16:00:00Z",
                                                    fin="2026-12-11T17:00:00Z", signature="sig-2")])
        mail = self._par_ref("msg-1")
        self.assertEqual(infos2, [])
        self.assertEqual(self._agenda(), [])
        self.assertEqual([l["valeur"] for l in self._liens(mail["id"], "agenda_dedup")], ["sig-2"])

    def test_ordre2_meme_passe(self):
        lot = self._lot()
        infos_v1, infos_v2 = [], []
        collecte._enregistrer_evenement(self.con, lot, _ev(), NOW, False, infos_v1)
        collecte._enregistrer_evenement(self.con, lot, _ev(debut="2026-12-11T16:00:00Z",
                                                          fin="2026-12-11T17:00:00Z", signature="sig-2"),
                                        NOW, False, infos_v2)
        self.assertEqual(infos_v1, [])
        self.assertEqual(len(infos_v2), 1)
        agenda_mid = infos_v2[0]["id"]
        canal_id, canal_type = collecte._canal(self.con, lot, "conv-1", _canal_mail(), NOW)
        compte = {"inseres": 0, "deja_connus": 0, "deplaces": 0, "amorces": 0, "de_titulaire": 0}
        infos = []
        collecte._enregistrer_message(self.con, lot, _mail(recu="2026-12-10T10:30:00Z"),
                                      canal_id, canal_type, NOW, False, infos, compte)
        mail = self._par_ref("msg-1")
        self.assertEqual(infos, [])
        self.assertEqual(mail["statut"], "clos")
        self.assertEqual(self._raison(mail["id"]),
                         "covered_by_calendar_event #%d" % agenda_mid)
        self.assertEqual([l["valeur"] for l in self._liens(mail["id"], "agenda_dedup")],
                         [str(agenda_mid)])

    def test_ordre2_deux_passes(self):
        infos1, _, _ = self._ecrire(evenements=[_ev(), _ev(debut="2026-12-11T16:00:00Z",
                                                          fin="2026-12-11T17:00:00Z", signature="sig-2")])
        self.assertEqual(len(infos1), 1)
        agenda_mid = infos1[0]["id"]
        infos2, _, _ = self._ecrire(messages=[_mail(recu="2026-12-10T10:30:00Z")])
        mail = self._par_ref("msg-1")
        self.assertEqual(infos2, [])
        self.assertEqual(mail["statut"], "clos")
        self.assertEqual(self._raison(mail["id"]),
                         "covered_by_calendar_event #%d" % agenda_mid)

    def test_pont_event_id_vers_ical_uid(self):
        self._semer()
        lot = self._lot()
        canal_id, _ = collecte._canal_agenda(self.con, lot, NOW)
        synth = depot.inserer(self.con, "message",
                              {"canal_id": canal_id, "ref_message": "evt:evt-1:sig-2",
                               "auteur_nom": "Nadia", "auteur_mail": "nadia@example.com",
                               "recu_le": "2026-12-10T10:05:00Z", "objet": "Weekly review",
                               "corps_texte": "Moved.", "statut": "nouveau",
                               "passe_id": self.passe_id})
        depot.ajouter_etat(self.con, "message_statut", "message_id", synth, "nouveau",
                           par="code", raison="collecte (agenda)", le=NOW)
        depot.lier(self.con, "message", synth, "m365", "ical_uid", "ical-1")
        canal_mail, type_mail = collecte._canal(self.con, lot, "conv-1", _canal_mail(), NOW)
        compte = {"inseres": 0, "deja_connus": 0, "deplaces": 0, "amorces": 0, "de_titulaire": 0}
        infos = []
        collecte._enregistrer_message(self.con, lot,
                                      _mail(ical_uid=None, recu="2026-12-10T10:30:00Z"),
                                      canal_mail, type_mail, NOW, False, infos, compte)
        mail = self._par_ref("msg-1")
        self.assertEqual(infos, [])
        self.assertEqual(mail["statut"], "clos")
        self.assertEqual(self._raison(mail["id"]), "covered_by_calendar_event #%d" % synth)

    def test_order1_mail_without_type_keeps_agenda_wake(self):
        self._semer()
        infos, _, _ = self._ecrire(
            messages=[_mail(type_message_reunion=None)],
            evenements=[_ev(debut="2026-12-11T16:00:00Z", fin="2026-12-11T17:00:00Z",
                            signature="sig-2")])
        mail = self._par_ref("msg-1")
        self.assertEqual(mail["statut"], "nouveau")
        self.assertEqual(len(self._agenda()), 1)
        self.assertEqual({i["id"] for i in infos}, {mail["id"], self._agenda()[0]["id"]})
        self.assertEqual(self._liens(mail["id"], "ical_uid"), [])
        self.assertEqual(self._liens(mail["id"], "event_id"), [])
        self.assertEqual(self._liens(mail["id"], "agenda_dedup"), [])

    def test_order1_first_mail_already_closed_still_pairs(self):
        self._ecrire(messages=[_mail()], evenements=[_ev()])
        mail = self._par_ref("msg-1")
        self._clore(mail["id"])
        infos, _, _ = self._ecrire(evenements=[_ev(debut="2026-12-11T16:00:00Z",
                                                    fin="2026-12-11T17:00:00Z", signature="sig-2")])
        self.assertEqual(infos, [])
        self.assertEqual(self._agenda(), [])
        self.assertEqual([l["valeur"] for l in self._liens(mail["id"], "agenda_dedup")], ["sig-2"])

    def test_order2_first_agenda_already_closed_still_pairs(self):
        infos1, _, _ = self._ecrire(evenements=[_ev(), _ev(debut="2026-12-11T16:00:00Z",
                                                          fin="2026-12-11T17:00:00Z", signature="sig-2")])
        agenda_mid = infos1[0]["id"]
        self._clore(agenda_mid)
        infos2, _, _ = self._ecrire(messages=[_mail(recu="2026-12-10T10:30:00Z")])
        mail = self._par_ref("msg-1")
        self.assertEqual(infos2, [])
        self.assertEqual(mail["statut"], "clos")
        self.assertEqual(self._raison(mail["id"]),
                         "covered_by_calendar_event #%d" % agenda_mid)

    def test_meme_sujet_uid_different_pas_de_doublon_supprime(self):
        self._semer()
        infos, _, _ = self._ecrire(
            messages=[_mail(ical_uid="ical-2", evenement_ref="evt-2")],
            evenements=[_ev(debut="2026-12-11T16:00:00Z", fin="2026-12-11T17:00:00Z",
                            signature="sig-2")])
        mail = self._par_ref("msg-1")
        self.assertEqual(mail["statut"], "nouveau")
        self.assertEqual(len(self._agenda()), 1)
        self.assertEqual({i["id"] for i in infos}, {mail["id"], self._agenda()[0]["id"]})

    def test_sans_identifiants_pas_de_dedup(self):
        self._ecrire(evenements=[_ev(), _ev(debut="2026-12-11T16:00:00Z",
                                            fin="2026-12-11T17:00:00Z", signature="sig-2")])
        infos, _, _ = self._ecrire(messages=[_mail(ical_uid=None, evenement_ref=None,
                                                   recu="2026-12-10T10:30:00Z")])
        mail = self._par_ref("msg-1")
        self.assertEqual(mail["statut"], "nouveau")
        self.assertEqual([i["id"] for i in infos], [mail["id"]])

    def test_mail_humain_re_non_clos(self):
        self._ecrire(evenements=[_ev(), _ev(debut="2026-12-11T16:00:00Z",
                                            fin="2026-12-11T17:00:00Z", signature="sig-2")])
        infos, _, _ = self._ecrire(messages=[_mail(ref="msg-re", objet="Re: Weekly review",
                                                   type_message_reunion=None,
                                                   recu="2026-12-10T10:30:00Z")])
        mail = self._par_ref("msg-re")
        self.assertEqual(mail["statut"], "nouveau")
        self.assertEqual([i["id"] for i in infos], [mail["id"]])
        self.assertEqual(self._liens(mail["id"], "agenda_dedup"), [])

    def test_second_report_ulterieur_non_dedoublonne(self):
        self._semer()
        self._ecrire(messages=[_mail()],
                     evenements=[_ev(debut="2026-12-11T16:00:00Z", fin="2026-12-11T17:00:00Z",
                                     signature="sig-2")])
        self.assertEqual(self._agenda(), [])
        infos, _, _ = self._ecrire(
            evenements=[_ev(debut="2026-12-11T18:00:00Z", fin="2026-12-11T19:00:00Z",
                            signature="sig-3", modifie_source_le="2026-12-10T13:05:00Z")],
            now="2026-12-10T13:10:00Z")
        self.assertEqual(len(self._agenda()), 1)
        self.assertEqual([i["id"] for i in infos], [self._agenda()[0]["id"]])

    def test_nouvelle_invitation_non_dedoublonne(self):
        pid = depot.inserer(self.con, "personne",
                            {"slug": "nadia", "nom": "Nadia", "nature": "humain", "est_titulaire": 0})
        self.con.execute("INSERT INTO identite (personne_id, systeme, type, valeur, valide_du) "
                         "VALUES (?, 'm365', 'mail', 'nadia@example.com', ?)", (pid, NOW))
        self.con.execute("INSERT INTO follow_rule (axe, niveau, personne_id, valide_du) "
                         "VALUES ('sender', 'urgent', ?, ?)", (pid, NOW))
        self._ecrire(messages=[_mail()])
        infos, _, _ = self._ecrire(evenements=[_ev(signature="sig-new")])
        mail = self._par_ref("msg-1")
        self.assertEqual(len(self._agenda()), 1)
        self.assertEqual([i["id"] for i in infos], [self._agenda()[0]["id"]])
        self.assertEqual(self._liens(mail["id"], "agenda_dedup"), [])

    def test_autre_compte_isole(self):
        self._ecrire(evenements=[_ev(), _ev(debut="2026-12-11T16:00:00Z",
                                            fin="2026-12-11T17:00:00Z", signature="sig-2")])
        infos, _, _ = self._ecrire(messages=[_mail(ref="msg-other", recu="2026-12-10T10:30:00Z")],
                                   compte_id=self.compte2_id)
        mail = self._par_ref("msg-other")
        self.assertEqual(mail["statut"], "nouveau")
        self.assertEqual([i["id"] for i in infos], [mail["id"]])


if __name__ == "__main__":
    unittest.main()
