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
        self.mails, self.top, self.panne, self.appels = sorted(mails, key=lambda m: m["receivedDateTime"], reverse=True), top, panne, 0
        self.recherches, self.panne_recherche = 0, False

    def obtenir(self, chemin, *args, **kw):
        if "/mailFolders/" in chemin:               # the listing of a junk folder
            return {"value": [m for m in self.mails if "/%s/" % m["parentFolderId"] in chemin]}
        if "internetMessageId%20eq" in chemin:      # the search for a mail that left junk
            self.recherches += 1
            if self.panne_recherche:
                raise graph.ErreurGraph("Graph HTTP 503", statut=503)
            return {"value": [m for m in self.mails if graph.quoter(m["internetMessageId"]) in chemin]}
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


class TestLeavingJunk(unittest.TestCase):
    """A mail taken out of junk keeps its old date and gets a new id."""
    def setUp(self):
        graph.reinitialiser_statistiques()      # a 429 counted by another test would stop the pass

    def mails(self, *plus):
        return [mail(n) for n in range(10, 20)] + list(plus)

    def sorti(self, dossier="INBOX"):
        return mail(99, dossier, receivedDateTime=_date(1), internetMessageId="<1@example.com>")

    def amorce(self):
        return collecter(Boite(self.mails(mail(1, "JUNK"))), {"mails_vus": ["m19"],
                                                              "mails_reprise": {"jusqu_a": _date(19)}})[0]["curseurs"]

    def test_seen_long_after_then_only_once(self):
        cur = self.amorce()
        self.assertEqual(cur["mails_indesirables"], {"m1": ["<1@example.com>", _date(1)]})
        boite = Boite(self.mails(self.sorti()), top=2)
        sortie, ids = collecter(boite, cur)
        self.assertIn(99, ids)
        sortie, ids = collecter(boite, sortie["curseurs"])
        self.assertNotIn(99, ids)
        self.assertEqual(sortie["curseurs"]["mails_indesirables"], {})
        _, ids = collecter(boite, sortie["curseurs"])
        self.assertEqual((ids.count(99), boite.recherches), (0, 2))

    def test_a_failed_write_is_tried_again(self):
        cur = self.amorce()
        boite = Boite(self.mails(self.sorti()))
        nouveaux = collecter(boite, cur)[0]["curseurs"]
        nouveaux = collecte.curseurs_apres_erreurs(cur, nouveaux, (), ["m99"], ())
        self.assertIn(99, collecter(boite, nouveaux)[1])

    def test_still_in_junk_costs_no_search(self):
        boite = Boite(self.mails(mail(1, "JUNK")))
        _, ids = collecter(boite, self.amorce())
        self.assertNotIn(1, ids)
        self.assertEqual(boite.recherches, 0)

    def test_deleted_or_moved_to_trash_is_forgotten(self):
        for plus in ((), (self.sorti("TRASH"),)):
            boite = Boite(self.mails(*plus))
            sortie, ids = collecter(boite, self.amorce())
            self.assertNotIn(99, ids)
            self.assertEqual(sortie["curseurs"]["mails_indesirables"], {})

    def test_a_failed_search_warns_and_is_tried_again(self):
        boite = Boite(self.mails(self.sorti()))
        boite.panne_recherche = True
        sortie, ids = collecter(boite, self.amorce())
        self.assertNotIn(99, ids)
        self.assertEqual(len(sortie["avertissements"]), 1)
        boite.panne_recherche = False
        self.assertIn(99, collecter(boite, sortie["curseurs"])[1])

    def test_searches_are_bounded_per_pass(self):
        n = connecteur.RECHERCHES_INDESIRABLES_MAX + 5
        memoire = {"j%d" % i: ["<j%d@example.com>" % i, _date(1)] for i in range(n)}
        boite = Boite(self.mails())
        sortie, _ = collecter(boite, {"mails_vus": ["m19"], "mails_indesirables": memoire})
        self.assertEqual(boite.recherches, connecteur.RECHERCHES_INDESIRABLES_MAX)
        self.assertEqual(len(sortie["curseurs"]["mails_indesirables"]), 5)

    def test_the_memory_is_bounded_and_stored(self):
        memoire = {"j%d" % i: ["<j>", _date(i)] for i in range(5)}
        self.assertEqual(list(a.borner_indesirables(memoire, 2)), ["j3", "j4"])
        for genre in ("mails", "complete"):
            r = collecte.fusion_curseurs({}, {"mails_indesirables": memoire}, collecte.SECTIONS_CURSEURS[genre])
            self.assertEqual(r["mails_indesirables"], memoire)


class TestSubfolders(unittest.TestCase):
    ENFANTS = {"JUNK": [{"id": "J1", "childFolderCount": 1}], "J1": [{"id": "J2", "childFolderCount": 0}],
               "TRASH": [{"id": "T1", "childFolderCount": 0}]}

    def dossiers(self, echec=None):
        connus = {"sentitems": "SENT", "junkemail": "JUNK", "deleteditems": "TRASH"}

        def obtenir(chemin, *args, **kw):
            nom = chemin.split("/mailFolders/")[1].split("?")[0]
            if nom in connus:
                ref = connus[nom]
                return {"id": ref, "childFolderCount": len(self.ENFANTS.get(ref, ()))}
            if echec:
                raise graph.ErreurGraph("Graph HTTP %d" % echec, statut=echec)
            return {"value": self.ENFANTS[nom.split("/")[0]]}
        with mock.patch.object(graph, "obtenir", obtenir), mock.patch.dict(connecteur._cache, {"dossiers": None}):
            return connecteur._dossiers_mail(MOI)

    def test_every_level_is_left_out(self):
        d = self.dossiers()
        self.assertEqual((d["sous_indesirables"], d["sous_corbeille"]), (["J1", "J2"], ["T1"]))
        for dossier in ("JUNK", "J1", "J2", "TRASH", "T1"):
            self.assertTrue(a.mail_ecarte(mail(1, dossier), d), dossier)
        for dossier in ("INBOX", "SENT", "OTHER"):
            self.assertFalse(a.mail_ecarte(mail(1, dossier), d), dossier)

    def test_a_vanished_folder_is_skipped_any_other_error_is_not(self):
        self.assertEqual(self.dossiers(404)["sous_indesirables"], [])
        with self.assertRaises(graph.ErreurGraph):
            self.dossiers(503)


class Fil:
    """A chat of `n` messages, one per second: pages of `$top`, newest first; understands `createdDateTime lt`."""
    def __init__(self, n):
        self.msgs, self.appels, self.refus = [msg(str(i), self.date(i)) for i in range(n)][::-1], 0, None

    @staticmethod
    def date(i):
        return "2026-11-02T%02d:%02d:%02d.000Z" % (12 + i // 3600, i // 60 % 60, i % 60)

    def obtenir(self, chemin, *args, **kw):
        if "$expand=members" in chemin:
            return {"id": "c", "chatType": "oneOnOne", "members": []}
        self.appels += 1
        if self.refus and "createdDateTime%20lt" in chemin:
            raise graph.ErreurGraph("Graph HTTP %d" % self.refus, statut=self.refus)
        if chemin.startswith("/suite"):
            avant, top, depart = chemin.split("|")[1:]
        else:
            top = chemin.split("$top=")[1].split("&")[0]
            avant, depart = chemin.split("%20lt%20")[1].split("&")[0] if "%20lt%20" in chemin else "", 0
        top, depart = int(top), int(depart)
        liste = [m for m in self.msgs if not avant or a.epoch(m["createdDateTime"]) < a.epoch(avant)]
        r = {"value": liste[depart:depart + top]}
        if depart + top < len(liste):
            r["@odata.nextLink"] = "/suite|%s|%d|%d" % (avant, top, depart + top)
        return r


class TestChatBacklog(unittest.TestCase):
    """More than 100 new messages in one chat: the next passes resume where the read stopped."""
    def setUp(self):
        graph.reinitialiser_statistiques()      # a 429 counted by another test would stop the pass

    VU = ["2026-11-02T10:00:00Z", "k"]

    def passe(self, fil, chats):
        chat = {"id": "c", "chatType": "oneOnOne", "members": [], "lastMessagePreview": fil.msgs[0]}
        sortie = {"canaux": [], "messages": [], "avertissements": [], "curseurs": {}, "reactions": []}
        with mock.patch.object(graph, "pages", return_value=([chat], False)), \
                mock.patch.object(graph, "obtenir", fil.obtenir):
            connecteur._collecter_chats({"chats": chats}, {}, MOI, sortie)
        return sortie, [int(m["ref_message"]) for m in sortie["messages"]]

    def test_nothing_is_lost_and_it_ends(self):
        fil = Fil(700)
        sortie, ids = self.passe(fil, {"c": self.VU})
        self.assertEqual(len(ids), 100)
        self.assertEqual(sortie["curseurs"]["chats"]["c"],
                         [fil.date(699), "699", {"depuis": self.VU[0], "avant": fil.date(600)}])
        lus, passes = set(ids), 0
        while len(sortie["curseurs"]["chats"]["c"]) > 2:
            passes += 1
            self.assertLess(passes, 5)
            fil.appels = 0
            sortie, ids = self.passe(fil, sortie["curseurs"]["chats"])
            self.assertLessEqual(fil.appels, connecteur.PAGES_MESSAGES_CHAT_MAX)
            lus.update(ids)
        self.assertEqual(lus, set(range(700)))
        self.assertEqual(sortie["curseurs"]["chats"]["c"], [fil.date(699), "699"])
        self.assertEqual(len(sortie["canaux"]), 1)
        fil.appels = 0
        self.passe(fil, sortie["curseurs"]["chats"])
        self.assertEqual(fil.appels, 0)

    def test_new_messages_meanwhile(self):
        sortie, ids = self.passe(Fil(300), {"c": self.VU})
        sortie, ids2 = self.passe(Fil(305), sortie["curseurs"]["chats"])
        self.assertEqual(set(ids) | set(ids2), set(range(305)))
        self.assertEqual(len(sortie["curseurs"]["chats"]["c"]), 2)

    def test_a_second_burst_keeps_the_first_backlog(self):
        sortie, ids = self.passe(Fil(300), {"c": self.VU})
        lus = set(ids)
        for _ in range(6):
            sortie, ids = self.passe(Fil(600), sortie["curseurs"]["chats"])
            lus.update(ids)
        self.assertEqual(lus, set(range(600)))
        self.assertEqual(len(sortie["curseurs"]["chats"]["c"]), 2)

    def test_a_passing_error_keeps_the_backlog(self):
        fil = Fil(300)
        sortie, _ = self.passe(fil, {"c": self.VU})
        for statut in (429, 503):
            fil.refus = statut
            apres, ids = self.passe(fil, sortie["curseurs"]["chats"])
            self.assertEqual((ids, apres["curseurs"]["chats"]), ([], sortie["curseurs"]["chats"]))
            self.assertEqual(len(apres["avertissements"]), 1)

    def test_a_refusal_ends_it_and_says_so(self):
        for statut in (400, 403, 404):
            fil = Fil(300)
            sortie, _ = self.passe(fil, {"c": self.VU})
            fil.refus = statut
            sortie, _ = self.passe(fil, sortie["curseurs"]["chats"])
            self.assertEqual(sortie["curseurs"]["chats"]["c"], [fil.date(299), "299"])
            self.assertEqual(len(sortie["avertissements"]), 1)

    def test_the_whole_pass_is_bounded(self):
        fil, trou = Fil(2000), {"depuis": self.VU[0], "avant": Fil.date(1999)}
        chats = {"c%d" % i: [Fil.date(1999), "1999", trou] for i in range(10)}
        chats["c"] = [Fil.date(1999), "1999"]
        with mock.patch.object(connecteur.analyse, "analyser_canal", return_value={"ref": "x"}):
            sortie, _ = self.passe(fil, chats)
        self.assertEqual(fil.appels, connecteur.PAGES_ARRIERE_CHATS_MAX)
        avances = [r for r, c in sortie["curseurs"]["chats"].items() if c[2:] and c[2] != trou]
        self.assertEqual(avances, ["c0", "c1", "c2", "c3"])
        # the chats that were not read come first on the next pass
        self.assertEqual(list(sortie["curseurs"]["chats"])[:2], ["c4", "c5"])

    def test_messages_of_the_very_same_date_do_not_loop(self):
        trou = {"depuis": self.VU[0], "avant": Fil.date(5)}
        bruts = [msg(str(i), Fil.date(5)) for i in range(50)]
        suite = a.trou_apres_lecture(trou, bruts, False)
        self.assertLess(a.epoch(suite["avant"]), a.epoch(trou["avant"]))
        self.assertIsNone(a.trou_apres_lecture(trou, bruts, True))
        self.assertEqual(a.trou_apres_lecture(trou, [], False), trou)

    def test_the_notes_chat_resumes_too(self):
        fil, curseurs, lus = Fil(300), {"notes": {"48:notes": self.VU}}, set()
        for _ in range(3):
            sortie = {"canaux": [], "messages": [], "avertissements": [], "curseurs": {}}
            with mock.patch.object(graph, "obtenir", fil.obtenir):
                connecteur._collecter_notes(curseurs, {"chats_notes": ["48:notes"]}, MOI, sortie)
            lus.update(int(m["ref_message"]) for m in sortie["messages"])
            curseurs = sortie["curseurs"]
        self.assertEqual(lus, set(range(300)))
        self.assertEqual(len(curseurs["notes"]["48:notes"]), 2)

    def test_the_history_leaves_the_backlog_to_collection(self):
        cur = {"chats": {"c": [Fil.date(9), "9", {"depuis": self.VU[0], "avant": Fil.date(3)}]}}
        self.assertEqual(connecteur.borne_collecte(cur, "chat", "c"), (True, self.VU[0]))


if __name__ == "__main__":
    unittest.main()
