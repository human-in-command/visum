"""Read-only Teams team channels collection (pure tests, mocked Graph, no DB)."""
import os
import tempfile
import unittest
from unittest import mock

from assistant import collecte, i18n, services_envoi, services_reaction
from assistant.connecteurs.m365 import analyse, connecteur, graph
from assistant.connecteurs.m365.connecteur import (
    _attente_canaux_equipe_apres_429, _equipes_a_partir_de, _iso_apres_s, _nb_canaux_reports)
from assistant.noyau import regles

ME = {"mail": "owner@example.com", "adresses": ["owner@example.com"], "compte_id": "aad-owner", "nom": "Owner"}


def _msg(mid, created, text="hello", *, modified=None, author_id="aad-p1", author_name="Person One",
         reply_to=None, msg_type="message", deleted=None, subject=None, mentions=None):
    return {
        "id": mid,
        "messageType": msg_type,
        "createdDateTime": created,
        "lastModifiedDateTime": modified or created,
        "deletedDateTime": deleted,
        "subject": subject,
        "replyToId": reply_to,
        "from": {"user": {"id": author_id, "displayName": author_name}},
        "body": {"contentType": "text", "content": text},
        "mentions": mentions or [],
        "attachments": [],
        "reactions": [],
    }


class FakeGraph:
    """In-memory Microsoft Graph stub for pure unit tests (no network)."""
    ErreurGraph = graph.ErreurGraph
    quoter = staticmethod(graph.quoter)

    def __init__(self, responses, *, stats=None):
        self.responses = dict(responses)
        self.calls = []
        self.STATS = stats if stats is not None else {
            "appels": 0, "par_statut": {}, "retry_after_max": 0.0, "attente_s": 0.0,
        }

    def obtenir(self, path, en_tetes=None, **kw):
        self.calls.append(path)
        self.STATS["appels"] += 1
        res = self.responses.get(path)
        if callable(res):
            res = res(path)
        if isinstance(res, Exception):
            st = getattr(res, "statut", None)
            if st is not None:
                self.STATS["par_statut"][st] = self.STATS["par_statut"].get(st, 0) + 1
            raise res
        if res is None:
            self.STATS["par_statut"][404] = self.STATS["par_statut"].get(404, 0) + 1
            raise graph.ErreurGraph("Graph HTTP 404", statut=404)
        self.STATS["par_statut"][200] = self.STATS["par_statut"].get(200, 0) + 1
        return res

    def pages(self, path, max_pages=30, en_tetes=None, **kw):
        url, items, n = path, [], 0
        while url and n < max_pages:
            r = self.obtenir(url, en_tetes=en_tetes, **kw)
            items += r.get("value", [])
            url = r.get("@odata.nextLink")
            n += 1
        return items, bool(url)

    def telecharger_octets(self, url, max_octets, **kw):
        self.calls.append("GET " + url)
        return b"file-bytes"

    def lire_octets(self, path, max_octets, **kw):
        self.calls.append("BYTES " + path)
        return b"\x89PNG", "image/png"


class TestAnalyseTeamChannel(unittest.TestCase):
    def test_ref_roundtrip(self):
        ref = analyse.ref_canal_equipe("team-1", "19:room@thread.tacv2")
        self.assertEqual(ref, "team-1/19:room@thread.tacv2")
        self.assertEqual(analyse.extraire_ids_canal_equipe(ref), ("team-1", "19:room@thread.tacv2"))
        self.assertIsNone(analyse.extraire_ids_canal_equipe("19:chat@thread.v2"))
        self.assertIsNone(analyse.extraire_ids_canal_equipe("48:notes"))
        self.assertIsNone(analyse.extraire_ids_canal_equipe(""))

    def test_analyser_canal_equipe(self):
        c = analyse.analyser_canal_equipe(
            {"id": "t1", "displayName": "Engineering"},
            {"id": "19:c1@thread.tacv2", "displayName": "General", "membershipType": "private"},
        )
        self.assertEqual(c["ref"], "t1/19:c1@thread.tacv2")
        self.assertEqual(c["type"], "canal_equipe")
        self.assertEqual(c["titre"], "Engineering / General")
        self.assertEqual(c["type_graph"], "private")
        self.assertEqual(c["membres"], [])

    def test_activity_and_cursor(self):
        m = _msg("m1", "2026-12-01T10:00:00Z", modified="2026-12-02T12:30:00.500Z")
        self.assertEqual(analyse.date_activite_canal(m), "2026-12-02T12:30:00.500Z")
        cur = analyse.curseur_canal_equipe_apres(None, [m], maintenant_iso="2026-12-07T12:00:00Z")
        self.assertEqual(cur, ["2026-12-02T12:30:00.500Z", "m1"])
        # Empty channel on first pass still gets initialized cursor
        cur_empty = analyse.curseur_canal_equipe_apres(None, [], maintenant_iso="2026-12-07T12:00:00Z")
        self.assertEqual(cur_empty, ["2026-12-07T12:00:00Z", None])

    def test_il_y_a_jours(self):
        self.assertEqual(analyse.il_y_a_jours(14, "2026-12-15T10:00:00Z"), "2026-12-01T10:00:00Z")

    def test_reply_to_fallback(self):
        raw = _msg("r1", "2026-12-07T10:05:00Z", reply_to=None)
        parsed = analyse.analyser_message_chat(raw, "t1/c1", ME, reply_to_id="root-1")
        self.assertEqual(parsed["repond_a_ref"], "root-1")


class TestCollectTeamChannels(unittest.TestCase):
    def _run(self, fake, curseurs=None, options=None):
        opts = {"seulement_teams": True, "maintenant_iso": "2026-12-07T12:00:00Z"}
        opts.update(options or {})
        with mock.patch.object(connecteur, "graph", fake), \
                mock.patch.object(connecteur, "moi", return_value=ME), \
                mock.patch.object(connecteur, "_collecter_chats", return_value=False):
            return connecteur.collecter(curseurs or {"v": 1, "chats": {}}, opts)

    def test_first_pass_14_day_window_and_replies(self):
        recent_root = _msg("m-new", "2026-12-05T10:00:00Z", "root post", subject="Release")
        old_root = _msg("m-old", "2026-11-01T10:00:00Z", "too old")
        reply = _msg("r-1", "2026-12-05T11:00:00Z", "reply text", reply_to="m-new", author_id="aad-bob", author_name="Bob")
        fake = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Core"}]},
            "/teams/t1/channels": {"value": [
                {"id": "c-std", "displayName": "General", "membershipType": "standard"},
                {"id": "c-priv", "displayName": "Private", "membershipType": "private"},
                {"id": "c-shared", "displayName": "Shared", "membershipType": "shared"},
            ]},
            "/teams/t1/channels/c-std/messages?$top=50": {"value": [recent_root, old_root]},
            "/teams/t1/channels/c-std/messages/m-new/replies?$top=50": {"value": [reply]},
            "/teams/t1/channels/c-priv/messages?$top=50": {"value": []},
            "/teams/t1/channels/c-shared/messages?$top=50": {"value": []},
        })
        res = self._run(fake)
        self.assertIn("canaux_equipe", res["sections_initiales"])
        self.assertTrue(res["premiere_passe"])
        ids = [m["ref_message"] for m in res["messages"]]
        self.assertEqual(ids, ["m-new", "r-1"])
        self.assertEqual(res["messages"][1]["repond_a_ref"], "m-new")
        self.assertEqual(res["messages"][0]["objet"], "Release")
        # All 3 discovered channels (including empty ones) are emitted in canaux and get cursors
        self.assertEqual(len(res["canaux"]), 3)
        by_ref = {c["ref"]: c for c in res["canaux"]}
        self.assertEqual(by_ref["t1/c-std"]["type"], "canal_equipe")
        self.assertEqual(by_ref["t1/c-std"]["titre"], "Core / General")
        self.assertEqual(by_ref["t1/c-priv"]["titre"], "Core / Private")
        self.assertEqual(by_ref["t1/c-shared"]["titre"], "Core / Shared")
        self.assertEqual(set(res["curseurs"]["canaux_equipe"].keys()), {"t1/c-std", "t1/c-priv", "t1/c-shared"})
        self.assertEqual(res["curseurs"]["canaux_equipe"]["t1/c-std"], ["2026-12-05T11:00:00Z", "r-1"])
        self.assertNotIn("canaux_equipe_incomplet", res["curseurs"])
        # Old team_channels_limit warning is gone
        self.assertEqual(res["avertissements"], [])

    def test_incremental_pass_fetches_new_reply_on_existing_root(self):
        root_modified = _msg("m-1", "2026-12-05T10:00:00Z", "root", modified="2026-12-07T11:30:00Z")
        old_reply = _msg("r-1", "2026-12-05T11:00:00Z", "old reply", reply_to="m-1")
        new_reply = _msg("r-2", "2026-12-07T11:30:00Z", "new reply", reply_to="m-1")
        fake = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Core"}]},
            "/teams/t1/channels": {"value": [{"id": "c1", "displayName": "General", "membershipType": "standard"}]},
            "/teams/t1/channels/c1/messages?$top=50": {"value": [root_modified]},
            "/teams/t1/channels/c1/messages/m-1/replies?$top=50": {"value": [new_reply, old_reply]},
        })
        curseurs = {"v": 1, "chats": {}, "canaux_equipe": {"t1/c1": ["2026-12-05T11:00:00Z", "r-1"]}}
        res = self._run(fake, curseurs=curseurs)
        self.assertEqual(res["sections_initiales"], [])
        self.assertFalse(res["premiere_passe"])
        # Only the new reply is returned (not the older root or old reply)
        self.assertEqual([m["ref_message"] for m in res["messages"]], ["r-2"])
        self.assertEqual(res["messages"][0]["repond_a_ref"], "m-1")
        self.assertEqual(res["curseurs"]["canaux_equipe"]["t1/c1"], ["2026-12-07T11:30:00Z", "r-2"])

    def test_403_and_404_skipped_and_counted_in_warnings(self):
        ok_msg = _msg("m-ok", "2026-12-06T10:00:00Z", "ok")
        fake = FakeGraph({
            "/me/joinedTeams": {"value": [
                {"id": "t-ok", "displayName": "OkTeam"},
                {"id": "t-403", "displayName": "DeniedTeam"},
            ]},
            "/teams/t-ok/channels": {"value": [
                {"id": "c-403", "displayName": "Secret"},
                {"id": "c-404", "displayName": "Deleted"},
                {"id": "c-ok", "displayName": "General"},
            ]},
            "/teams/t-403/channels": graph.ErreurGraph("Graph HTTP 403", statut=403),
            "/teams/t-ok/channels/c-403/messages?$top=50": graph.ErreurGraph("Graph HTTP 403", statut=403),
            "/teams/t-ok/channels/c-404/messages?$top=50": graph.ErreurGraph("Graph HTTP 404", statut=404),
            "/teams/t-ok/channels/c-ok/messages?$top=50": {"value": [ok_msg]},
            "/teams/t-ok/channels/c-ok/messages/m-ok/replies?$top=50": {"value": []},
        })
        res = self._run(fake)
        self.assertEqual(res["sections_en_echec"], [])
        self.assertEqual([m["ref_message"] for m in res["messages"]], ["m-ok"])
        self.assertTrue(any("3" in w and "403/404" in w for w in res["avertissements"]))

    def test_5xx_keeps_cursor_and_emits_health_mark(self):
        fake = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "team12345678", "displayName": "Core"}]},
            "/teams/team12345678/channels": {"value": [{"id": "19:room1234567890", "displayName": "Ops"}]},
            "/teams/team12345678/channels/19:room1234567890/messages?$top=50": graph.ErreurGraph("HTTP 503", statut=503),
        })
        old_cur = {"team12345678/19:room1234567890": ["2026-12-01T00:00:00Z", "m0"]}
        res = self._run(fake, curseurs={"v": 1, "chats": {}, "canaux_equipe": old_cur})
        self.assertEqual(res["sections_en_echec"], [])
        self.assertEqual(res["curseurs"]["canaux_equipe"], old_cur)
        self.assertTrue(any(connecteur.MARQUE_ILLISIBLE in w for w in res["avertissements"]))
        # Health detector parses the unreadable channel ref across passes
        text = collecte.texte_avertissements(res["avertissements"])
        self.assertEqual(collecte.chats_illisibles_persistants([text] * 5), ["team1234/19:room1234567"])

    def test_429_yields_without_failing_and_resumes_seeding_cleanly(self):
        m1 = _msg("m1", "2026-12-06T10:00:00Z", "first")
        m2 = _msg("m2", "2026-12-06T11:00:00Z", "second")
        fake1 = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Core"}]},
            "/teams/t1/channels": {"value": [
                {"id": "c1", "displayName": "One"},
                {"id": "c2", "displayName": "Two"},
            ]},
            "/teams/t1/channels/c1/messages?$top=50": {"value": [m1]},
            "/teams/t1/channels/c1/messages/m1/replies?$top=50": {"value": []},
            "/teams/t1/channels/c2/messages?$top=50": graph.ErreurGraph("Graph HTTP 429", statut=429, retry_after=30),
        })
        res1 = self._run(fake1)
        self.assertEqual(res1["sections_en_echec"], [])
        self.assertIn("canaux_equipe", res1["sections_initiales"])
        self.assertTrue(res1["curseurs"].get("canaux_equipe_incomplet"))
        self.assertEqual([m["ref_message"] for m in res1["messages"]], ["m1"])
        self.assertIn("t1/c1", res1["curseurs"]["canaux_equipe"])
        self.assertNotIn("t1/c2", res1["curseurs"]["canaux_equipe"])
        self.assertTrue(any("429" in w for w in res1["avertissements"]))

        # Pass 2 resumes cleanly: c1 already has cursor, c2 finishes initial 14-day seeding
        # Advance time by 60s to let the 429 pause elapsed (retry_after=30s)
        curseurs_avance = dict(res1["curseurs"])
        curseurs_avance["canaux_equipe_pause_jusqu_a"] = None
        curseurs_avance["canaux_equipe_reprise_depuis"] = None
        fake2 = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Core"}]},
            "/teams/t1/channels": {"value": [
                {"id": "c1", "displayName": "One"},
                {"id": "c2", "displayName": "Two"},
            ]},
            "/teams/t1/channels/c1/messages?$top=50": {"value": [m1]},
            "/teams/t1/channels/c2/messages?$top=50": {"value": [m2]},
            "/teams/t1/channels/c2/messages/m2/replies?$top=50": {"value": []},
        })
        res2 = self._run(fake2, curseurs=curseurs_avance, options={"seulement_teams": True, "maintenant_iso": "2026-12-07T12:01:00Z"})
        self.assertIn("canaux_equipe", res2["sections_initiales"])
        self.assertNotIn("canaux_equipe_incomplet", res2["curseurs"])
        self.assertEqual([m["ref_message"] for m in res2["messages"]], ["m2"])
        self.assertEqual(set(res2["curseurs"]["canaux_equipe"].keys()), {"t1/c1", "t1/c2"})

    def test_429_on_joined_teams_yields_without_failing(self):
        fake = FakeGraph({
            "/me/joinedTeams": graph.ErreurGraph("Graph HTTP 429", statut=429, retry_after=60),
        })
        res = self._run(fake)
        self.assertEqual(res["sections_en_echec"], [])
        self.assertIsNone(res["curseurs"]["canaux_equipe_reprise_depuis"])
        self.assertTrue(any("429" in w for w in res["avertissements"]))

    def test_early_429_preserves_stored_resume_team(self):
        stored = {
            "v": 1, "chats": {},
            "canaux_equipe": {"t1/c1": ["2026-12-06T10:00:00Z", "m1"]},
            "canaux_equipe_reprise_depuis": "t2",
        }
        # 429 on /me/joinedTeams keeps canaux_equipe_reprise_depuis intact
        fake_teams = FakeGraph({
            "/me/joinedTeams": graph.ErreurGraph("Graph HTTP 429", statut=429, retry_after=60),
        })
        res_teams = self._run(fake_teams, curseurs=stored)
        self.assertEqual(res_teams["curseurs"]["canaux_equipe_reprise_depuis"], "t2")
        self.assertTrue(any("429" in w for w in res_teams["avertissements"]))

        # 429 already recorded before team sweep (e.g. during chats) skips /me/joinedTeams and keeps resume team
        fake_chats = FakeGraph(
            {},
            stats={"appels": 0, "par_statut": {429: 1}, "retry_after_max": 30.0, "attente_s": 0.0},
        )
        res_chats = self._run(fake_chats, curseurs=stored)
        self.assertEqual(fake_chats.calls, [])
        self.assertEqual(res_chats["curseurs"]["canaux_equipe_reprise_depuis"], "t2")
        self.assertTrue(any("429" in w for w in res_chats["avertissements"]))

    def test_cap_250_root_messages_warns_without_dropping_silently(self):
        def _page_msgs(prefix, start_idx, count, base_sec):
            items = []
            for offset in range(count):
                idx = start_idx - offset
                sec = base_sec + idx
                ts = "2026-12-07T%02d:%02d:%02dZ" % (sec // 3600, (sec % 3600) // 60, sec % 60)
                items.append(_msg("%s-%d" % (prefix, idx), ts, "body %d" % idx))
            return items

        responses = {
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Core"}]},
            "/teams/t1/channels": {"value": [{"id": "c1", "displayName": "General"}]},
        }
        base = "/teams/t1/channels/c1/messages?$top=50"
        for p in range(5):
            url = base if p == 0 else "%s&page=%d" % (base, p + 1)
            nxt = "%s&page=%d" % (base, p + 2)
            msgs = _page_msgs("m", 300 - p * 50, 50, 3600)
            for m in msgs:
                responses["/teams/t1/channels/c1/messages/%s/replies?$top=50" % m["id"]] = {"value": []}
            responses[url] = {"value": msgs, "@odata.nextLink": nxt}
        responses["%s&page=6" % base] = {"value": _page_msgs("m", 50, 50, 3600)}

        fake = FakeGraph(responses)
        cur = {"v": 1, "chats": {}, "canaux_equipe": {"t1/c1": ["2026-12-07T00:00:00Z", "m0"]}}
        res = self._run(fake, curseurs=cur)
        self.assertNotIn("%s&page=6" % base, fake.calls)
        self.assertEqual(len(res["messages"]), 250)
        want_warn = i18n.t("msg.m365_connecteur.team_channel_too_many", channel="t1/c1", n=250)
        self.assertIn(want_warn, res["avertissements"])

        # Exactly 250 messages with no nextLink on page 5 emits no cap warning
        responses["%s&page=5" % base] = {"value": responses["%s&page=5" % base]["value"]}
        fake_exact = FakeGraph(responses)
        res_exact = self._run(fake_exact, curseurs=cur)
        self.assertEqual(res_exact["avertissements"], [])

    def test_cap_250_replies_warns_with_channel_and_message(self):
        root = _msg("root-busy-1", "2026-12-07T11:00:00Z", "root")
        responses = {
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Core"}]},
            "/teams/t1/channels": {"value": [{"id": "c1", "displayName": "General"}]},
            "/teams/t1/channels/c1/messages?$top=50": {"value": [root]},
        }
        rbase = "/teams/t1/channels/c1/messages/root-busy-1/replies?$top=50"
        for p in range(5):
            url = rbase if p == 0 else "%s&page=%d" % (rbase, p + 1)
            nxt = "%s&page=%d" % (rbase, p + 2)
            reps = []
            for offset in range(50):
                idx = 300 - p * 50 - offset
                sec = 3600 + idx
                ts = "2026-12-07T%02d:%02d:%02dZ" % (sec // 3600, (sec % 3600) // 60, sec % 60)
                reps.append(_msg("r-%d" % idx, ts, "reply %d" % idx, reply_to="root-busy-1"))
            responses[url] = {"value": reps, "@odata.nextLink": nxt}
        responses["%s&page=6" % rbase] = {"value": [_msg("r-old", "2026-12-07T01:00:00Z", "old", reply_to="root-busy-1")]}

        fake = FakeGraph(responses)
        cur = {"v": 1, "chats": {}, "canaux_equipe": {"t1/c1": ["2026-12-07T00:00:00Z", "m0"]}}
        res = self._run(fake, curseurs=cur)
        self.assertNotIn("%s&page=6" % rbase, fake.calls)
        want_warn = i18n.t("msg.m365_connecteur.team_channel_replies_too_many",
                           channel="t1/c1", message="root-busy-1", n=250)
        self.assertIn(want_warn, res["avertissements"])

    def test_5xx_on_replies_page_1_keeps_cursor_and_skips_channel(self):
        root = _msg("m1", "2026-12-07T10:00:00Z", "root")
        fake = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "team12345678", "displayName": "Core"}]},
            "/teams/team12345678/channels": {"value": [{"id": "19:room1234567890", "displayName": "Ops"}]},
            "/teams/team12345678/channels/19:room1234567890/messages?$top=50": {"value": [root]},
            "/teams/team12345678/channels/19:room1234567890/messages/m1/replies?$top=50": graph.ErreurGraph("HTTP 503", statut=503),
        })
        old_cur = {"team12345678/19:room1234567890": ["2026-12-05T11:00:00Z", "m0"]}
        res = self._run(fake, curseurs={"v": 1, "chats": {}, "canaux_equipe": old_cur})
        self.assertEqual(res["sections_en_echec"], [])
        self.assertEqual(res["messages"], [])
        self.assertEqual(res["curseurs"]["canaux_equipe"], old_cur)
        self.assertTrue(any(connecteur.MARQUE_ILLISIBLE in w for w in res["avertissements"]))

    def test_complete_sweep_clears_pause_keys(self):
        # After a complete (non-429) sweep, _collecter_canaux_equipe sets
        # canaux_equipe_pause_jusqu_a and canaux_equipe_reprise_depuis to None
        # so they do not persist as stale values (None clears via fusion_curseurs).
        old_cur = {
            "v": 1, "chats": {}, "canaux_equipe": {},
            "canaux_equipe_pause_jusqu_a": "2026-12-07T11:00:00Z",
            "canaux_equipe_reprise_depuis": "t1",
        }
        fake = FakeGraph({"/me/joinedTeams": {"value": []}})
        res = self._run(fake, curseurs=old_cur)
        self.assertIsNone(res["curseurs"]["canaux_equipe_pause_jusqu_a"])
        self.assertIsNone(res["curseurs"]["canaux_equipe_reprise_depuis"])

    def test_interval_throttle_skips_until_due_or_forced(self):
        fake = FakeGraph({"/me/joinedTeams": {"value": []}})
        cur = {
            "v": 1, "chats": {},
            "canaux_equipe": {"t1/c1": ["2026-12-07T10:00:00Z", "m1"]},
            "canaux_equipe_le": "2026-12-07T11:58:00Z",
        }
        # 2 minutes elapsed < 5 minutes interval -> skipped with 0 Graph calls
        res = self._run(fake, curseurs=cur, options={"canaux_equipe_intervalle_min": 5})
        self.assertEqual(fake.calls, [])
        self.assertEqual(res["curseurs"]["canaux_equipe"], cur["canaux_equipe"])

        # Forced -> runs immediately
        self._run(fake, curseurs=cur, options={"canaux_equipe_intervalle_min": 5, "forcer_canaux_equipe": True})
        self.assertEqual(fake.calls, ["/me/joinedTeams"])

    def test_empty_channel_registered_and_not_duplicated(self):
        fake = FakeGraph({
            "/me/joinedTeams": {"value": [{"id": "t1", "displayName": "Operations"}]},
            "/teams/t1/channels": {"value": [
                {"id": "c-empty", "displayName": "Announcements", "membershipType": "standard"},
                {"id": "c-empty", "displayName": "Announcements", "membershipType": "standard"},
            ]},
            "/teams/t1/channels/c-empty/messages?$top=50": {"value": []},
        })
        res1 = self._run(fake)
        self.assertEqual(res1["messages"], [])
        self.assertEqual(len(res1["canaux"]), 1)
        self.assertEqual(res1["canaux"][0]["ref"], "t1/c-empty")
        self.assertEqual(res1["canaux"][0]["type"], "canal_equipe")
        self.assertEqual(res1["canaux"][0]["titre"], "Operations / Announcements")
        # Subsequent pass on the same already-initialized empty channel still emits one unique entry
        res2 = self._run(fake, curseurs=res1["curseurs"])
        self.assertEqual(res2["messages"], [])
        self.assertEqual(len(res2["canaux"]), 1)
        self.assertEqual(res2["canaux"][0]["ref"], "t1/c-empty")
        self.assertEqual(res2["canaux"][0]["titre"], "Operations / Announcements")


class TestHelperFunctions(unittest.TestCase):
    def test_attente_canaux_equipe_apres_429_no_retry_after(self):
        self.assertEqual(_attente_canaux_equipe_apres_429(None, 0), 0)
        self.assertEqual(_attente_canaux_equipe_apres_429(None, 5), 300)
        self.assertEqual(_attente_canaux_equipe_apres_429(10, None), 10)

    def test_attente_canaux_equipe_apres_429_retry_after(self):
        self.assertEqual(_attente_canaux_equipe_apres_429(30, None), 30)
        self.assertEqual(_attente_canaux_equipe_apres_429(60, None), 60)

    def test_iso_apres_s(self):
        iso = "2026-12-07T12:00:00Z"
        result = _iso_apres_s(iso, 30)
        self.assertEqual(result, "2026-12-07T12:00:30Z")

    def test_equipes_a_partir_de(self):
        equipes = [{"id": "t2", "displayName": "Team Two"}, {"id": "t1", "displayName": "Team One"}]
        res = _equipes_a_partir_de(equipes, "t1")
        self.assertEqual(res[0]["id"], "t1")
        res_no = _equipes_a_partir_de(equipes, None)
        self.assertEqual(res_no, equipes)

    def test_nb_canaux_reports(self):
        canaux_eq = [
            {"id": "c1", "displayName": "Channel One"},
            {"id": "c2", "displayName": "Channel Two"},
            {"id": None, "displayName": "Channel None"},
        ]
        illisibles = set()
        tid = "t1"
        n = _nb_canaux_reports(canaux_eq, 0, illisibles, tid)
        self.assertEqual(n, 2)
        n = _nb_canaux_reports(canaux_eq, 1, illisibles, tid)
        self.assertEqual(n, 1)
        n = _nb_canaux_reports(canaux_eq, 2, illisibles, tid)
        self.assertEqual(n, 0)


class TestCoreAndRules(unittest.TestCase):
    def test_section_message_and_cursor_merge(self):
        self.assertEqual(collecte._section_message("canal_equipe"), "canaux_equipe")
        en_base = {
            "v": 1, "mails_vus": ["m1"], "chats": {"c": ["d1", "i1"]},
            "canaux_equipe": {"t1/c1": ["d1", "i1"]}, "canaux_equipe_incomplet": True,
        }
        nouveau = {
            "v": 1, "chats": {"c": ["d2", "i2"]},
            "canaux_equipe": {"t1/c1": ["d1", "i1"], "t1/c2": ["d2", "i2"]},
            "canaux_equipe_le": "2026-12-07T12:00:00Z",
        }
        merged = collecte.fusion_curseurs(en_base, nouveau, collecte.SECTIONS_CURSEURS["teams"])
        self.assertEqual(merged["mails_vus"], ["m1"])
        self.assertEqual(set(merged["canaux_equipe"].keys()), {"t1/c1", "t1/c2"})
        self.assertNotIn("canaux_equipe_incomplet", merged)

    def test_cursor_rollback_on_savepoint_error(self):
        anciens = {"canaux_equipe": {"t1/c1": ["d1", "i1"]}}
        nouveaux = {"canaux_equipe": {"t1/c1": ["d2", "i2"], "t1/c2": ["d3", "i3"]}}
        res = collecte.curseurs_apres_erreurs(anciens, nouveaux, {"t1/c1", "t1/c2"}, set(), set())
        self.assertEqual(res["canaux_equipe"], {"t1/c1": ["d1", "i1"]})

    def test_fusion_curseurs_none_efface_anciennes_valeurs(self):
        # fusion_curseurs copie None littéralement : une ancienne pause/reprise
        # présente dans actuels est effacée par la valeur None de nouveaux.
        actuels = {"v": 1, "chats": {}, "canaux_equipe": {}, "notes": {},
                   "canaux_equipe_pause_jusqu_a": "2026-12-07T12:01:00Z",
                   "canaux_equipe_reprise_depuis": "t1"}
        nouveau = {
            "v": 1, "chats": {}, "canaux_equipe": {}, "notes": {},
            "canaux_equipe_pause_jusqu_a": None,
            "canaux_equipe_reprise_depuis": None,
        }
        merged = collecte.fusion_curseurs(actuels, nouveau, collecte.SECTIONS_CURSEURS["complete"])
        self.assertIsNone(merged["canaux_equipe_pause_jusqu_a"])
        self.assertIsNone(merged["canaux_equipe_reprise_depuis"])

    def test_message_entrant_concerne_team_channel(self):
        base = {"emetteur": "autrui", "auteur_nom": "Person One", "auteur_mail": None, "auteur_nature": "humain"}
        channel = {"type": "canal_equipe"}
        self.assertFalse(regles.message_entrant_concerne(base, channel, {}))
        self.assertTrue(regles.message_entrant_concerne(base, channel, {"groupe_suivi": True}))
        self.assertFalse(regles.message_entrant_concerne(
            dict(base, auteur_nature="machine"), channel, {"groupe_suivi": True}))

    def test_write_and_reaction_remain_out_of_scope(self):
        self.assertIsNone(services_envoi.type_cible("canal_equipe", False))
        self.assertIsNone(services_envoi.type_cible("canal_equipe", True))
        refus = services_reaction.controles_locaux_reaction({"systeme": "m365", "type": "canal_equipe"}, {"ref_message": "m1"})
        self.assertTrue(any(r["code"] == "canal_non_gere" for r in refus))

    def test_fusion_curseurs_preserves_pause_et_reprise(self):
        # Test that fusion_curseurs preserves the new cursor keys for genres "complete" and "teams"
        for genre in ("complete", "teams"):
            ecrites = collecte.SECTIONS_CURSEURS[genre]
            self.assertIn("canaux_equipe_pause_jusqu_a", ecrites)
            self.assertIn("canaux_equipe_reprise_depuis", ecrites)

        actuels = {"v": 1, "chats": {}, "canaux_equipe": {}, "notes": {},
                   "canaux_equipe_le": "2026-12-07T10:00:00Z"}
        nouveau = {
            "v": 1, "chats": {}, "canaux_equipe": {}, "notes": {},
            "canaux_equipe_le": "2026-12-07T12:00:00Z",
            "canaux_equipe_pause_jusqu_a": "2026-12-07T12:01:00Z",
            "canaux_equipe_reprise_depuis": "t1",
        }
        merged = collecte.fusion_curseurs(actuels, nouveau, collecte.SECTIONS_CURSEURS["complete"])
        self.assertEqual(merged["canaux_equipe_pause_jusqu_a"], "2026-12-07T12:01:00Z")
        self.assertEqual(merged["canaux_equipe_reprise_depuis"], "t1")

        merged2 = collecte.fusion_curseurs(actuels, nouveau, collecte.SECTIONS_CURSEURS["teams"])
        self.assertEqual(merged2["canaux_equipe_pause_jusqu_a"], "2026-12-07T12:01:00Z")
        self.assertEqual(merged2["canaux_equipe_reprise_depuis"], "t1")

class TestReadOnlyChannelHelpers(unittest.TestCase):
    def test_fresh_read_root_and_reply(self):
        fake = FakeGraph({
            "/teams/t1/channels/c1/messages/m1": _msg("m1", "2026-12-07T10:00:00Z", "root"),
            "/teams/t1/channels/c1/messages/m1/replies/r1": _msg("r1", "2026-12-07T10:05:00Z", "reply", reply_to="m1"),
        })
        with mock.patch.object(connecteur, "graph", fake), mock.patch.object(connecteur, "moi", return_value=ME):
            root = connecteur.lire_message_canal_equipe("t1/c1", "m1")
            rep = connecteur.lire_message_canal_equipe("t1/c1", "r1", parent_ref="m1")
        self.assertEqual(root["corps_texte"], "root")
        self.assertEqual(rep["corps_texte"], "reply")
        self.assertEqual(rep["repond_a_ref"], "m1")

    def test_attachment_and_image_download_for_team_channel(self):
        share_url = "https://example.sharepoint.com/doc.pdf"
        share_id = analyse.id_partage(share_url)
        fake = FakeGraph({
            "/teams/t1/channels/c1/messages/m1/replies/r1": {
                "attachments": [{"id": "a1", "name": "doc.pdf", "contentType": "reference", "contentUrl": share_url}],
            },
            "/shares/%s/driveItem" % share_id: {
                "name": "doc.pdf", "size": 10, "@microsoft.graph.downloadUrl": "https://dl.example/doc.pdf",
            },
        })
        with tempfile.TemporaryDirectory() as d, mock.patch.object(connecteur, "graph", fake):
            p1 = connecteur.telecharger_piece_chat("t1/c1", "r1", "a1", d, "doc.pdf", parent_ref="m1")
            p2 = connecteur.telecharger_image_chat("t1/c1", "r1", "hc1", d, "img", parent_ref="m1")
            self.assertTrue(os.path.exists(p1))
            self.assertTrue(p2.endswith(".png"))
        self.assertIn("/teams/t1/channels/c1/messages/m1/replies/r1", fake.calls)
        self.assertIn("BYTES /teams/t1/channels/c1/messages/m1/replies/r1/hostedContents/hc1/$value", fake.calls)


if __name__ == "__main__":
    unittest.main()
