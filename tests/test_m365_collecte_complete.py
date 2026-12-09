"""Microsoft 365 collection loses nothing (visum#126): mail paging, new chats, owner replies. Graph is simulated."""
import unittest
from unittest import mock

from assistant import collecte
from assistant.connecteurs.m365 import analyse as a, connecteur, graph

MOI = {"mail": "owner@example.com", "adresses": ["owner@example.com"], "compte_id": "acct-owner", "nom": "Owner"}
DOSSIERS = {"envoyes": "SENT", "indesirables": "JUNK", "corbeille": "TRASH"}


def _date(n):
    """The n-th minute of a fictional day: a higher n is a more recent mail."""
    return "2026-11-02T%02d:%02d:00Z" % divmod(n, 60)


def mail(n, dossier="INBOX", de="other@example.com", **kw):
    return dict({"id": "m%d" % n, "receivedDateTime": _date(n), "subject": "s", "conversationId": "c%d" % n,
                 "from": {"emailAddress": {"name": "X", "address": de}}, "parentFolderId": dossier, "isDraft": False,
                 "body": {"contentType": "text", "content": "t"}, "internetMessageId": "<%d@example.com>" % n}, **kw)


class Boite:
    """A mailbox: pages of `top`, newest first; understands `receivedDateTime le` and a `nextLink`."""
    def __init__(self, mails, top=2, panne=None):
        self.mails, self.top, self.panne, self.appels = sorted(mails, key=lambda m: -int(m["id"][1:])), top, panne, 0

    def obtenir(self, chemin, *args, **kw):
        self.appels += 1
        if self.panne and self.appels == self.panne:
            raise graph.ErreurGraph("Graph HTTP 503", statut=503)
        depart = int(chemin.split("skip=")[1]) if "skip=" in chemin else 0
        avant = None
        if "%20le%20" in chemin:
            avant = chemin.split("%20le%20")[1].split("&")[0]
        liste = [m for m in self.mails if not avant or m["receivedDateTime"] <= avant]
        r = {"value": liste[depart:depart + self.top]}
        if depart + self.top < len(liste):
            r["@odata.nextLink"] = "/suite?%sskip=%d" % ("x%%20le%%20%s&" % avant if avant else "", depart + self.top)
        return r


def collecter(boite, curseurs, pages=3):
    sortie = {"canaux": [], "messages": [], "avertissements": [], "curseurs": {}}
    with mock.patch.object(graph, "obtenir", boite.obtenir), \
            mock.patch.object(connecteur, "PAGES_MAILS_MAX", pages), \
            mock.patch.object(connecteur, "_dossiers_mail", return_value=DOSSIERS):
        connecteur._collecter_mails(curseurs, {"top_mails": 2}, MOI, sortie)
    return sortie, sorted(int(m["ref_message"][1:]) for m in sortie["messages"])


class TestMailPaging(unittest.TestCase):
    def test_reads_back_to_a_known_mail(self):
        sortie, ids = collecter(Boite([mail(n) for n in range(10)]), {"mails_vus": ["m5"]})
        self.assertEqual(ids, [4, 6, 7, 8, 9])      # m4 shares the page of the known mail; the database dedups it
        self.assertEqual(sortie["avertissements"], [])
        self.assertEqual(sortie["curseurs"]["mails_reprise"], {"jusqu_a": _date(9)})

    def test_reads_back_to_the_covered_date_when_no_known_mail_is_left(self):
        _, ids = collecter(Boite([mail(n) for n in range(10)]),
                           {"mails_vus": ["moved"], "mails_reprise": {"jusqu_a": _date(6)}})
        self.assertEqual(ids, [6, 7, 8, 9])

    def test_first_pass_reads_one_page(self):
        sortie, ids = collecter(Boite([mail(n) for n in range(10)]), {})
        self.assertEqual(ids, [8, 9])
        self.assertEqual(sortie["curseurs"]["mails_reprise"], {"jusqu_a": _date(9)})

    def test_at_the_bound_it_warns_and_the_next_passes_finish(self):
        vus, recus = {"mails_vus": ["m0"], "mails_reprise": {"jusqu_a": _date(0)}}, set()
        mails = [mail(n) for n in range(20)]
        sortie, ids = collecter(Boite(mails), vus)
        self.assertEqual(ids, [14, 15, 16, 17, 18, 19])
        self.assertEqual(len(sortie["avertissements"]), 1)
        self.assertEqual(sortie["curseurs"]["mails_reprise"], {"jusqu_a": _date(0), "avant": _date(14)})
        recus.update(ids)
        mails.append(mail(20))                      # new mail while the backlog is still being read
        for _ in range(6):
            sortie, ids = collecter(Boite(mails), sortie["curseurs"])
            recus.update(ids)
            if not sortie["avertissements"]:
                break
        self.assertEqual(sortie["avertissements"], [])
        self.assertEqual(recus, set(range(1, 21)))
        self.assertEqual(sortie["curseurs"]["mails_reprise"], {"jusqu_a": _date(20)})

    def test_a_failing_later_page_keeps_the_rest_for_later(self):
        sortie, ids = collecter(Boite([mail(n) for n in range(10)], panne=2),
                                {"mails_vus": ["m0"], "mails_reprise": {"jusqu_a": _date(0)}})
        self.assertEqual(ids, [8, 9])
        self.assertEqual(sortie["curseurs"]["mails_reprise"], {"jusqu_a": _date(0), "avant": _date(8)})
        self.assertEqual(len(sortie["avertissements"]), 2)

    def test_the_seen_list_holds_more_than_a_full_pass(self):
        self.assertGreaterEqual(a.MAILS_VUS_MAX, 2 * 25 * connecteur.PAGES_MAILS_MAX)

    def test_collection_stores_the_resume_point(self):
        for genre in ("mails", "complete"):
            r = collecte.fusion_curseurs({}, {"mails_reprise": {"jusqu_a": "d"}}, collecte.SECTIONS_CURSEURS[genre])
            self.assertEqual(r["mails_reprise"], {"jusqu_a": "d"})


class TestOwnerReply(unittest.TestCase):
    def retenus(self, *mails):
        with mock.patch.object(connecteur, "_dossiers_mail", return_value=DOSSIERS):
            return {m["ref_message"]: m["de_titulaire"] for m, _ in connecteur._mails_retenus(mails, MOI)}

    def test_only_sent_items_make_an_owner_reply(self):
        self.assertEqual(self.retenus(mail(1, "SENT", MOI["mail"]), mail(2, "INBOX", MOI["mail"]), mail(3)),
                         {"m1": True, "m2": False, "m3": False})

    def test_someone_else_in_sent_items_is_not_the_owner(self):
        self.assertEqual(self.retenus(mail(1, "SENT")), {"m1": False})

    def test_drafts_junk_and_trash_are_left_out(self):
        self.assertEqual(self.retenus(mail(1, "SENT", MOI["mail"], isDraft=True), mail(2, "JUNK"), mail(3, "TRASH")), {})

    def test_received_copy_of_a_sent_mail_stays_the_owner_s(self):
        copie = mail(2, "INBOX", MOI["mail"], internetMessageId="<1@example.com>")
        self.assertEqual(self.retenus(mail(1, "SENT", MOI["mail"]), copie), {"m1": True, "m2": True})

    def test_a_left_out_mail_is_not_seen(self):
        sortie, ids = collecter(Boite([mail(1), mail(2, "JUNK"), mail(3, isDraft=True)], top=5), {"mails_vus": []})
        self.assertEqual(ids, [1])
        self.assertEqual(sortie["curseurs"]["mails_vus"], ["m1"])

    def test_unknown_folder_error_is_not_swallowed(self):
        def refuse(*args, **kw):
            raise graph.ErreurGraph("Graph HTTP 503", statut=503)
        with mock.patch.object(graph, "obtenir", refuse), mock.patch.dict(connecteur._cache, {"dossiers": None}):
            with self.assertRaises(graph.ErreurGraph):
                connecteur._dossiers_mail(MOI)


def msg(i, date):
    return {"id": i, "messageType": "message", "createdDateTime": date, "body": {"contentType": "text", "content": "t"},
            "from": {"user": {"id": "acct-x", "displayName": "X"}}}


class TestNewChat(unittest.TestCase):
    CURSEURS = {"chats": {"known": ["2026-11-02T10:00:00Z", "k"]}}

    def collecter(self, bruts, curseurs=None):
        chat = {"id": "new", "chatType": "oneOnOne", "members": [], "lastMessagePreview": bruts[0]}
        sortie = {"canaux": [], "messages": [], "avertissements": [], "curseurs": {}, "reactions": []}

        def obtenir(chemin, *args, **kw):
            if isinstance(self.erreur, Exception):
                raise self.erreur
            return {"value": bruts}
        with mock.patch.object(graph, "pages", return_value=([chat], False)), \
                mock.patch.object(graph, "obtenir", obtenir):
            connecteur._collecter_chats(curseurs or self.CURSEURS, {}, MOI, sortie)
        return sortie

    def setUp(self):
        self.erreur = None

    def test_all_recent_messages_but_not_the_history(self):
        s = self.collecter([msg("3", "2026-11-02T12:02:00Z"), msg("2", "2026-11-02T12:01:00Z"),
                            msg("1", "2026-11-02T12:00:00Z"), msg("0", "2026-09-01T12:00:00Z")])
        self.assertEqual([m["ref_message"] for m in s["messages"]], ["1", "2", "3"])
        self.assertEqual(s["curseurs"]["chats"]["new"], ["2026-11-02T12:02:00Z", "3"])

    def test_an_old_chat_discovered_late_wakes_nobody(self):
        self.assertEqual(self.collecter([msg("0", "2026-09-01T12:00:00Z")])["messages"], [])

    def test_failed_read_is_retried_from_the_same_point(self):
        self.erreur = graph.ErreurGraph("Graph HTTP 503", statut=503)
        s = self.collecter([msg("3", "2026-11-02T12:02:00Z")])
        self.assertEqual(s["curseurs"]["chats"]["new"], ["2026-11-02T09:00:00Z", None])

    def test_a_full_bound_warns(self):
        page = {"value": [msg(str(i), "2026-11-02T12:%02d:00Z" % (59 - i)) for i in range(20)],
                "@odata.nextLink": "https://graph/next"}
        av = []
        with mock.patch.object(graph, "obtenir", return_value=page):
            brut = connecteur._lire_brut("c", "2026-11-01T00:00:00Z", 20, av)
        self.assertEqual(len(brut), 100)
        self.assertEqual(len(av), 1)


class TestCollectionBound(unittest.TestCase):
    """What the backfill must leave to collection."""
    def test_mail(self):
        self.assertEqual(connecteur.borne_collecte({}, "mails"), (False, None))
        self.assertEqual(connecteur.borne_collecte({"mails_vus": ["m1"]}, "mails"), (True, None))
        # with a backlog, everything above the covered date still belongs to collection
        cur = {"mails_vus": ["m1"], "mails_reprise": {"jusqu_a": _date(1), "avant": _date(9)}}
        self.assertEqual(connecteur.borne_collecte(cur, "mails"), (True, _date(1)))

    def test_chat(self):
        cur = {"chats": {"known": ["2026-11-02T10:00:00Z", "k"]}}
        self.assertEqual(connecteur.borne_collecte({}, "chat", "known"), (False, None))
        self.assertEqual(connecteur.borne_collecte(cur, "chat", "known"), (True, "2026-11-02T10:00:00Z"))
        self.assertEqual(connecteur.borne_collecte(cur, "chat", "new"), (True, "2026-11-02T09:00:00Z"))


if __name__ == "__main__":
    unittest.main()
