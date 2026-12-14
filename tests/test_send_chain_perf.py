"""Send-chain performance (visum#319): fast `a_savoir` on the outbound chain, single preflight
load in `send`, and reuse of an unchanged `tone_check` between `propose` and `preflight confirm`
(in both directions) whenever neither the text, the owner style rules, nor the owner's own
messages in that channel type have moved. Pure offline tests: mocks like `test_tone`, plus an
in-memory migrated SQLite database for the cache freshness guards. No guardrail is weakened:
a changed text, a changed style rule, a new owner message, another channel, or a corrupt cache
always recomputes.
"""
import configparser
import json
import os
import sqlite3
import unittest
from contextlib import ExitStack
from unittest.mock import MagicMock, patch

from assistant import config, i18n
from assistant import services_apprentissage as sapp
from assistant import services_brief, services_chat as sch
from assistant import services_envoi as se, services_preflight as sp
from assistant import services_recherche as srec
from assistant import services_regles as sr, services_style as ss
from assistant.cli import Contexte
from assistant.connecteurs import registre
from assistant.erreurs import Refus
from assistant.noyau import depot, preflight as pf

NOW = "2026-12-08T12:00:00Z"
CACHED_AT = "2026-12-08T10:00:00Z"
_VERIFIER_TON_ORIGINAL = ss.verifier_ton

OWNER_HISTORY = [
    "Yes, that works for me, let us do it that way",
    "Ok thanks",
    "I will check this afternoon",
    "Can you send me the link again please?",
    "Perfect, see you tomorrow at ten",
    "No problem, keep me posted",
    "Seen, I will take care of it",
    "Let us talk Thursday morning if that suits you",
]

ALERT_TEXT = (
    "## Weekly update\n\n"
    "Hi Nadia,\n\n"
    "Here are the items:\n"
    "- **Task A**: done and deployed; production is live.\n"
    "- **Task B**: in progress; a return is expected Friday.\n"
    "- **Task C**: waiting for the other teams to confirm.\n\n"
    "Thanks for confirming if that works for you!"
)

MSG = {"id": 42, "canal_id": 7, "auteur_nom": "Nadia Test", "auteur_personne_id": 2,
       "recu_le": "2026-12-08T09:30:00Z", "corps_texte": "Can we sync this week?",
       "a_pieces": 0, "sujet_id": None, "statut": "a_repondre"}
CANAL = {"id": 7, "type": "chat_1a1", "titre": "Nadia Test", "ref_externe": "chat-nadia-test", "espace_id": 1}
MODE = {"envoi": "proposition", "marque": "ninja", "texte_marque": None, "regle_mode_id": 1, "explication": []}


def cached_marker():
    return {"score": 0.42, "threshold": 0.30, "alert": True, "features": ["bullets"],
            "contributions": {"bullets": 0.18}, "sample_size": 777}


def _ctx(maintenant="2026-12-08T10:05:00Z"):
    ctx = Contexte(configparser.ConfigParser(), par="assistant")
    ctx.maintenant = lambda: maintenant
    return ctx


def _base(con):
    con.execute("INSERT INTO espace (id, slug, nom) VALUES (1, 'pro-space', 'Pro Space')")
    con.execute("INSERT INTO personne (id, slug, nom, est_titulaire) VALUES (1, 'owner-test', 'Owner Test', 1)")
    con.execute("INSERT INTO personne (id, slug, nom, est_titulaire) VALUES (2, 'nadia-test', 'Nadia Test', 0)")
    con.execute("INSERT INTO canal (id, systeme, type, ref_externe, titre, espace_id) "
                "VALUES (7, 'demo', 'chat_1a1', 'chat-nadia-test', 'Nadia Test', 1)")
    con.execute("INSERT INTO canal (id, systeme, type, ref_externe, titre, espace_id) "
                "VALUES (8, 'demo', 'chat_1a1', 'chat-marc-test', 'Marc Test', 1)")
    for i, corps in enumerate(OWNER_HISTORY):
        le = "2026-12-08T09:0%d:00Z" % i
        con.execute("INSERT INTO message (canal_id, de_titulaire, emetteur, recu_le, cree_le, corps_texte) "
                    "VALUES (7, 1, 'titulaire', ?, ?, ?)", (le, le, corps))
    con.execute("INSERT INTO message (id, canal_id, auteur_personne_id, auteur_nom, de_titulaire, emetteur, "
                "recu_le, cree_le, corps_texte, ref_message, statut) VALUES "
                "(42, 7, 2, 'Nadia Test', 0, 'autrui', '2026-12-08T09:30:00Z', '2026-12-08T09:30:00Z', "
                "'Can we sync this week?', 'msg-nadia-test-1', 'a_repondre')")


class _LangueEN(unittest.TestCase):
    def setUp(self):
        self._env = patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(self._env.stop)


class TestCacheTonEnBase(_LangueEN):
    """Freshness guards of `verifier_ton_ou_reutiliser` against a real (in-memory) database."""

    def setUp(self):
        super().setUp()
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        depot.migrer(self.con)
        self.addCleanup(self.con.close)
        _base(self.con)
        self.canal = depot.un(self.con, "SELECT * FROM canal WHERE id=7")

    def _proposition(self, texte, tone_check, canal_id=7, cree_le=CACHED_AT, message_id=42):
        self.con.execute(
            "INSERT INTO proposition (cree_le, message_id, canal_id, destinataires, texte, tone_check, "
            "jugement_auto, jugement_raison, action, etat) VALUES (?, ?, ?, 'Nadia Test', ?, ?, 'non', "
            "'needs review', 'propose', 'ouverte')",
            (cree_le, message_id, canal_id, texte, tone_check))

    def _preflight_confirme(self, texte, tc, canal_id=7, confirme_le=CACHED_AT):
        self.con.execute(
            "INSERT INTO preflight (cree_le, expire_le, action, canal_id, destinataires, sujet_texte, "
            "engagement, message_id, contexte, etat, texte_sha256, confirme_le) VALUES "
            "(?, '2026-12-08T12:00:00Z', 'message', ?, '[]', 'weekly sync', 'non', 42, ?, 'confirme', ?, ?)",
            (confirme_le, canal_id, json.dumps({"tone_check": tc}), pf.hash_texte(texte), confirme_le))

    def _style(self, valide_au):
        cur = self.con.execute(
            "INSERT INTO style_titulaire (cree_le, valide_du, valide_au, source, statut, personne_id) "
            "VALUES ('2026-12-08T09:00:00Z', '2026-12-08T09:00:00Z', ?, 'observe', 'propose', 2)",
            (valide_au,))
        return cur.lastrowid

    def test_proposition_cache_reused_same_text_channel_and_message(self):
        cached = cached_marker()
        self._proposition(ALERT_TEXT, json.dumps(cached))
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_not_called()
        self.assertEqual(res, cached)
        self.assertTrue(res["alert"])   # callers still emit the one-line warning from it

    def test_confirmed_preflight_cache_reused(self):
        cached = cached_marker()
        self._preflight_confirme(ALERT_TEXT, cached)
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_not_called()
        self.assertEqual(res, cached)

    def test_provided_preflight_cache_reused(self):
        cached = cached_marker()
        faux_pf = {"texte_sha256": pf.hash_texte(ALERT_TEXT),
                   "contexte": {"tone_check": cached}, "confirme_le": CACHED_AT}
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal, message_id=42,
                                                preflight=faux_pf)
        mock_vt.assert_not_called()
        self.assertEqual(res, cached)

    def test_modified_text_recomputes(self):
        self._proposition(ALERT_TEXT + " One more line.", json.dumps(cached_marker()))
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_called_once()
        self.assertTrue(res["alert"])
        self.assertEqual(res["sample_size"], len(OWNER_HISTORY))

    def test_new_style_rule_recomputes(self):
        self._proposition(ALERT_TEXT, json.dumps(cached_marker()))
        self._style("2026-12-08T11:00:00Z")   # closed after the cached computation
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_called_once()
        self.assertNotEqual(res["sample_size"], 777)

    def test_style_validated_in_place_recomputes(self):
        # `style_valider` without correction: propose -> valide on the same row, so neither
        # `cree_le` nor `valide_au` moves — only the `historique` trace (`le`) does.
        style_id = self._style(None)
        self._proposition(ALERT_TEXT, json.dumps(cached_marker()))
        self.con.execute("INSERT INTO parole (id, canal_fil, canal_msg, statut_verif) "
                         "VALUES (1, 1, 1, 'verifiee')")
        self.con.execute("UPDATE style_titulaire SET statut='valide', source='dit_titulaire', "
                         "parole_id=1 WHERE id=?", (style_id,))
        self.con.execute("INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, parole_id, le) "
                         "VALUES ('style_titulaire', ?, 'statut', 'propose', 'valide', 'titulaire', 1, "
                         "'2026-12-08T11:00:00Z')", (style_id,))
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_called_once()
        self.assertNotEqual(res["sample_size"], 777)

    def test_new_owner_message_recomputes(self):
        self._proposition(ALERT_TEXT, json.dumps(cached_marker()))
        # Sent before the cached computation (`recu_le`) but stored after it (`cree_le`):
        # it does enter the owner's reference, so the cache must not be reused.
        self.con.execute("INSERT INTO message (canal_id, de_titulaire, emetteur, recu_le, cree_le, corps_texte) "
                         "VALUES (7, 1, 'titulaire', '2026-12-08T09:45:00Z', '2026-12-08T11:00:00Z', "
                         "'A quick extra note from the owner')")
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_called_once()
        self.assertEqual(res["sample_size"], len(OWNER_HISTORY) + 1)

    def test_other_channel_recomputes(self):
        self._proposition(ALERT_TEXT, json.dumps(cached_marker()), canal_id=8)
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                personne_ids=[2], message_id=42)
        mock_vt.assert_called_once()
        self.assertNotEqual(res["sample_size"], 777)

    def test_corrupt_or_incomplete_cache_recomputes(self):
        # Stored in DB the cache must satisfy `json_valid(tone_check)`: use valid JSON that is
        # incomplete or mistyped there, and exercise a syntactically corrupt cache in memory only.
        for brut in ("{}", "[]", '{"score": "bad"}', '{"score": 0.42}'):
            with self.subTest(brut=brut):
                self.con.execute("DELETE FROM proposition")
                self._proposition(ALERT_TEXT, brut)
                with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
                    res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                        personne_ids=[2], message_id=42)
                mock_vt.assert_called_once()
                self.assertNotEqual(res.get("sample_size"), 777)
        self.con.execute("DELETE FROM proposition")
        for contexte in ("{corrupt", {"tone_check": "{corrupt"}):
            with self.subTest(contexte=contexte):
                faux_pf = {"texte_sha256": pf.hash_texte(ALERT_TEXT),
                           "contexte": contexte, "confirme_le": CACHED_AT}
                with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
                    res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, self.canal,
                                                        personne_ids=[2], message_id=42,
                                                        preflight=faux_pf)
                mock_vt.assert_called_once()
                self.assertNotEqual(res.get("sample_size"), 777)

    def test_shared_new_mail_channel_reuses_only_the_given_preflight(self):
        # `mail-nouveau` is shared by every new mail: another preflight's or a proposition's
        # cache there must never be reused (recipients and their styles differ per preflight).
        self.con.execute("INSERT INTO canal (id, systeme, type, ref_externe, titre, espace_id) "
                         "VALUES (9, 'demo', 'conversation_mail', 'mail-nouveau', 'New mails', 1)")
        canal_nouveau = depot.un(self.con, "SELECT * FROM canal WHERE id=9")
        cached = cached_marker()
        self._proposition(ALERT_TEXT, json.dumps(cached), canal_id=9, message_id=None)
        self._preflight_confirme(ALERT_TEXT, dict(cached, sample_size=888), canal_id=9)
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, canal_nouveau, message_id=None)
        mock_vt.assert_called_once()
        self.assertNotIn(res["sample_size"], (777, 888))

        faux_pf = {"texte_sha256": pf.hash_texte(ALERT_TEXT),
                   "contexte": {"tone_check": cached}, "confirme_le": CACHED_AT}
        with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
            res = ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, canal_nouveau,
                                                message_id=None, preflight=faux_pf)
        mock_vt.assert_not_called()
        self.assertEqual(res, cached)

    def test_notes_agenda_and_no_channel_skip_everything(self):
        for canal in (None, {"id": 7, "type": "notes", "espace_id": 1},
                      {"id": 7, "type": "agenda", "espace_id": 1}):
            with patch.object(ss, "verifier_ton", wraps=_VERIFIER_TON_ORIGINAL) as mock_vt:
                self.assertIsNone(ss.verifier_ton_ou_reutiliser(self.con, ALERT_TEXT, canal))
            mock_vt.assert_not_called()


def _ligne_confirm(**kw):
    ligne = {
        "id": 9, "action": "message", "canal_id": 7,
        "destinataires": [{"personne_id": 2, "nom": "Nadia Test"}],
        "message_id": 42, "engagement": "non", "etat": "ouvert",
        "cree_le": "2026-12-08T10:00:00Z", "expire_le": "2026-12-08T10:20:00Z",
        "texte_sha256": None, "envoi_id": None,
        "contexte": {"alertes": [], "style": []},
        "mode": {"envoi": "proposition", "marque": "ninja"},
        "mail_operation": None,
    }
    ligne.update(kw)
    return ligne


def _confirmer(ligne, texte, ctx, tous=None, tous_side=None, engagement=False, verifier_ton_side=None):
    """`preflight confirm` under the same mocks as `test_tone` (no database, no connector)."""
    fake_con = MagicMock()
    fake_con.execute.return_value.rowcount = 1
    with ExitStack() as stack:
        stack.enter_context(patch.object(sp, "charger", return_value=ligne))
        stack.enter_context(patch.object(sp, "engagement_du_mandat", return_value=engagement))
        stack.enter_context(patch.object(sp, "controle_bouge",
                                         return_value={"nouveaux": [], "refus": [], "decision": "ok"}))
        stack.enter_context(patch.object(sp, "membres_a_confirmer", return_value=False))
        stack.enter_context(patch.object(se, "_connecteur", return_value=MagicMock()))
        stack.enter_context(patch.object(depot, "un", return_value=CANAL))
        if tous_side is not None:
            stack.enter_context(patch.object(depot, "tous", side_effect=tous_side))
        else:
            stack.enter_context(patch.object(depot, "tous", return_value=tous or []))
        stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
        if verifier_ton_side is not None:
            stack.enter_context(patch.object(ss, "verifier_ton", side_effect=verifier_ton_side))
        return sp.cmd_confirmer(fake_con, {"reference": "PF-9", "texte": texte}, ctx)


class TestChaineRapideEtCablee(_LangueEN):
    def test_preflight_open_passes_fast_a_savoir_and_never_searches(self):
        con = sqlite3.connect(":memory:", isolation_level=None)
        con.row_factory = sqlite3.Row
        depot.migrer(con)
        self.addCleanup(con.close)
        _base(con)
        with patch.object(services_brief, "a_savoir", return_value=({}, [])) as mock_savoir, \
             patch.object(srec, "chercher") as mock_chercher, \
             patch.object(sapp, "a_verifier") as mock_a_verifier:
            out = sp.cmd_ouvrir(con, {"canal": "7", "destinataire": ["nadia-test"],
                                      "sujet": "weekly sync", "engagement": "non"}, _ctx())
        self.assertTrue(out["reference"].startswith("PF-"))
        self.assertIs(mock_savoir.call_args.kwargs["utile"], False)
        self.assertIs(mock_savoir.call_args.kwargs["a_verifier"], False)
        mock_chercher.assert_not_called()
        mock_a_verifier.assert_not_called()

    def test_propose_message_passes_fast_a_savoir_and_never_searches(self):
        ctx = _ctx()
        stored = {}

        def fake_inserer(_con, table, valeurs, **_kw):
            stored[table] = dict(valeurs)
            return 12

        def fake_un(_con, sql, _params=()):
            if "FROM proposition WHERE message_id" in sql:
                return None
            if "FROM proposition WHERE id" in sql:
                return dict(id=12, **stored.get("proposition", {}))
            return None

        with ExitStack() as stack:
            stack.enter_context(patch.object(se, "_message", return_value=(MSG, CANAL)))
            stack.enter_context(patch.object(se, "rafale_de", return_value=(MSG, [], None)))
            stack.enter_context(patch.object(se, "_mode", return_value=MODE))
            stack.enter_context(patch.object(se, "reactions_titulaire", return_value=[]))
            stack.enter_context(patch.object(se, "_pieces", return_value=[]))
            stack.enter_context(patch.object(se, "_destinataires", return_value="Nadia Test"))
            stack.enter_context(patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2, "groupes": []}]))
            stack.enter_context(patch.object(ss, "textes_titulaire_canal_type", return_value=OWNER_HISTORY))
            stack.enter_context(patch.object(ss, "resoudre_pour", return_value={"validation": "aucun", "style": {}}))
            mock_savoir = stack.enter_context(patch.object(se.services_brief, "a_savoir",
                                                           wraps=services_brief.a_savoir))
            mock_chercher = stack.enter_context(patch.object(srec, "chercher"))
            mock_a_verifier = stack.enter_context(patch.object(sapp, "a_verifier"))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
            stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
            stack.enter_context(patch.object(depot, "ajouter_etat"))
            out = se.cmd_proposer(None, {"message": 42, "texte": ALERT_TEXT,
                                         "jugement": "non", "raison": "needs review"}, ctx)
        self.assertTrue(out["tone_check"]["alert"])
        self.assertIs(mock_savoir.call_args.kwargs["utile"], False)
        self.assertIs(mock_savoir.call_args.kwargs["a_verifier"], False)
        mock_chercher.assert_not_called()
        mock_a_verifier.assert_not_called()

    def test_propose_person_passes_fast_a_savoir_and_never_searches(self):
        personne = {"id": 2, "nom": "Nadia Test"}
        ctx = _ctx()
        with ExitStack() as stack:
            stack.enter_context(patch.object(sch, "cible_proposer",
                                             return_value=([personne], CANAL, {"groupe": False, "canal": CANAL})))
            stack.enter_context(patch.object(sch, "mode_personnes", return_value=MODE))
            stack.enter_context(patch.object(sch, "rendu_resolution", return_value={"etat": "existant"}))
            stack.enter_context(patch.object(ss, "verifier_ton", return_value=None))
            mock_savoir = stack.enter_context(patch.object(sch.services_brief, "a_savoir",
                                                           return_value=({}, [])))
            mock_chercher = stack.enter_context(patch.object(srec, "chercher"))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "inserer", return_value=15))
            stack.enter_context(patch.object(se, "_proposition", return_value={"id": 15}))
            out = sch.cmd_proposer(None, {"personne": ["nadia-test"], "texte": "Hello Nadia.",
                                          "jugement": "non", "raison": "first ping"}, ctx)
        self.assertEqual(out["proposition"]["id"], 15)
        self.assertIs(mock_savoir.call_args.kwargs["utile"], False)
        self.assertIs(mock_savoir.call_args.kwargs["a_verifier"], False)
        mock_chercher.assert_not_called()

    def test_propose_then_confirm_reuses_tone_check_one_computation(self):
        appels = []

        def compter(*args, **kwargs):
            appels.append(1)
            return _VERIFIER_TON_ORIGINAL(*args, **kwargs)

        ctx = _ctx()
        stored = {}

        def fake_inserer(_con, table, valeurs, **_kw):
            stored[table] = dict(valeurs)
            return 12

        def fake_un(_con, sql, _params=()):
            if "FROM proposition WHERE message_id" in sql:
                return None
            if "FROM proposition WHERE id" in sql:
                return dict(id=12, **stored.get("proposition", {}))
            return None

        with ExitStack() as stack:
            stack.enter_context(patch.object(se, "_message", return_value=(MSG, CANAL)))
            stack.enter_context(patch.object(se, "rafale_de", return_value=(MSG, [], None)))
            stack.enter_context(patch.object(se, "_mode", return_value=MODE))
            stack.enter_context(patch.object(se, "reactions_titulaire", return_value=[]))
            stack.enter_context(patch.object(se, "_pieces", return_value=[]))
            stack.enter_context(patch.object(se, "_destinataires", return_value="Nadia Test"))
            stack.enter_context(patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2, "groupes": []}]))
            stack.enter_context(patch.object(ss, "verifier_ton", side_effect=compter))
            stack.enter_context(patch.object(ss, "textes_titulaire_canal_type", return_value=OWNER_HISTORY))
            stack.enter_context(patch.object(ss, "resoudre_pour", return_value={"validation": "aucun", "style": {}}))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
            stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
            stack.enter_context(patch.object(depot, "ajouter_etat"))
            out_propose = se.cmd_proposer(None, {"message": 42, "texte": ALERT_TEXT,
                                                 "jugement": "non", "raison": "needs review"}, ctx)
        self.assertEqual(len(appels), 1)
        self.assertTrue(out_propose["tone_check"]["alert"])

        ligne_prop = {"id": 12, "canal_id": 7, "message_id": 42, "texte": stored["proposition"]["texte"],
                      "tone_check": stored["proposition"]["tone_check"], "cree_le": "2026-12-08T10:04:00Z"}

        def fake_tous(_con, sql, _params=()):
            if "FROM proposition" in sql:
                return [ligne_prop]
            if "FROM preflight" in sql:
                return []
            return [{"corps_texte": t} for t in OWNER_HISTORY]

        ctx_confirm = _ctx("2026-12-08T10:06:00Z")
        out_confirm = _confirmer(_ligne_confirm(), ALERT_TEXT, ctx_confirm,
                                 tous_side=fake_tous, verifier_ton_side=compter)
        self.assertEqual(len(appels), 1)   # the confirm reused the proposition's tone_check
        self.assertEqual(out_confirm["tone_check"], out_propose["tone_check"])
        self.assertTrue(out_confirm["tone_check"]["alert"])
        self.assertTrue(any("tone alert" in w for w in ctx_confirm.avertissements))

    def test_confirm_then_propose_reuses_tone_check_one_computation(self):
        appels = []

        def compter(*args, **kwargs):
            appels.append(1)
            return _VERIFIER_TON_ORIGINAL(*args, **kwargs)

        ctx_confirm = _ctx()
        out_confirm = _confirmer(_ligne_confirm(), ALERT_TEXT, ctx_confirm,
                                 tous=[{"corps_texte": t} for t in OWNER_HISTORY],
                                 verifier_ton_side=compter)
        self.assertEqual(len(appels), 1)
        self.assertTrue(out_confirm["tone_check"]["alert"])

        ctx = _ctx("2026-12-08T10:06:00Z")
        stored = {}

        def fake_inserer(_con, table, valeurs, **_kw):
            stored[table] = dict(valeurs)
            return 12

        def fake_un(_con, sql, _params=()):
            if "FROM proposition WHERE message_id" in sql:
                return None
            if "FROM proposition WHERE id" in sql:
                return dict(id=12, **stored.get("proposition", {}))
            return None

        def fake_tous(_con, sql, _params=()):
            if "FROM proposition WHERE canal_id" in sql:
                return []
            if "FROM preflight" in sql:
                return [{"id": 9, "canal_id": 7, "texte_sha256": pf.hash_texte(ALERT_TEXT),
                         "etat": "confirme", "confirme_le": "2026-12-08T10:04:00Z",
                         "cree_le": "2026-12-08T10:00:00Z",
                         "contexte": json.dumps({"tone_check": out_confirm["tone_check"]})}]
            return []

        con = MagicMock()
        with ExitStack() as stack:
            stack.enter_context(patch.object(se, "_message", return_value=(MSG, CANAL)))
            stack.enter_context(patch.object(se, "rafale_de", return_value=(MSG, [], None)))
            stack.enter_context(patch.object(se, "_mode", return_value=MODE))
            stack.enter_context(patch.object(se, "reactions_titulaire", return_value=[]))
            stack.enter_context(patch.object(se, "_pieces", return_value=[]))
            stack.enter_context(patch.object(se, "_destinataires", return_value="Nadia Test"))
            stack.enter_context(patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2, "groupes": []}]))
            stack.enter_context(patch.object(ss, "verifier_ton", side_effect=compter))
            stack.enter_context(patch.object(depot, "tous", side_effect=fake_tous))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
            stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
            stack.enter_context(patch.object(depot, "ajouter_etat"))
            out_propose = se.cmd_proposer(con, {"message": 42, "texte": ALERT_TEXT,
                                                "jugement": "non", "raison": "needs review"}, ctx)
        self.assertEqual(len(appels), 1)   # the propose reused the confirmed preflight's tone_check
        self.assertEqual(out_propose["tone_check"], out_confirm["tone_check"])
        self.assertTrue(any("tone alert" in w for w in ctx.avertissements))


class TestPreflightVerifierLigneEtGardeFous(_LangueEN):
    def _ligne_pf(self):
        return {"id": 3, "action": "message", "canal_id": 7,
                "destinataires": [{"personne_id": 5, "nom": "Anne Test"}],
                "message_id": 40, "engagement": "non", "etat": "confirme",
                "expire_le": "2026-12-08T12:15:00Z", "texte_sha256": pf.hash_texte("Bonjour"),
                "envoi_id": None}

    def _demande(self, **kw):
        d = {"action": "message", "canal_id": 7, "texte_sha256": pf.hash_texte("Bonjour"),
             "destinataires_ids": [5], "ignorer_ids": [1], "message_id": 40,
             "mandat_engagement": False, "maintenant": NOW}
        d.update(kw)
        return d

    def test_verifier_with_ligne_never_reloads(self):
        ligne = self._ligne_pf()
        with patch.object(sp, "charger", side_effect=AssertionError("must not reload")) as mock_charger:
            trouvee, refus = sp.verifier(None, "PF-3", self._demande(), ligne=ligne)
        mock_charger.assert_not_called()
        self.assertIs(trouvee, ligne)
        self.assertEqual(refus, [])

    def test_verifier_without_ligne_loads_once_as_before(self):
        ligne = self._ligne_pf()
        with patch.object(sp, "charger", return_value=ligne) as mock_charger:
            trouvee, refus = sp.verifier(None, "PF-3", self._demande())
        mock_charger.assert_called_once_with(None, "PF-3")
        self.assertIs(trouvee, ligne)
        self.assertEqual(refus, [])

    def test_different_text_still_refused_with_ligne(self):
        ligne = self._ligne_pf()
        trouvee, refus = sp.verifier(None, "PF-3",
                                     self._demande(texte_sha256=pf.hash_texte("Bonjour !")), ligne=ligne)
        self.assertIs(trouvee, ligne)
        self.assertEqual([r["code"] for r in refus], ["preflight_texte_different"])

    def test_cmd_envoyer_loads_the_preflight_once(self):
        prop = {"id": 7, "message_id": 42, "canal_id": 7, "texte": "Hello Nadia",
                "etat": "decidee", "action": "propose", "cree_le": "2026-12-08T10:00:00Z"}
        msg = dict(MSG, statut="propose", auteur_personne_id=2)
        msg.update({"a_pieces": 0, "objet": None, "corps_texte": "ping", "de_titulaire": 0})
        canal = {"id": 7, "systeme": "m365", "type": "chat_1a1", "ref_externe": "chat-7",
                 "titre": "Nadia Test", "espace_id": 1, "compte_id": None, "outil": None}
        mode = {"envoi": "proposition", "marque": "ninja", "texte_marque": None,
                "regle_mode_id": None, "mandat_id": None, "explication": []}
        declare = {"id": 1, "etat": "confirme", "canal_id": 7, "cree_le": "2026-12-08T11:55:00Z",
                   "expire_le": "2026-12-08T12:15:00Z", "sujet_id": None, "contexte": {},
                   "pieces_jointes": None}

        class _Conn:
            def moi(self):
                return {"mail": "owner@example.com"}

            def membres_chat(self, _ref):
                return [{"mail": "nadia@example.com"}, {"mail": "owner@example.com"}]

        def fake_un(_con, sql, _params=()):
            if "reponse_titulaire" in sql:
                return {"id": 1, "proposition_id": 7, "reponse": "valide_tel_quel",
                        "texte_final": "Hello Nadia", "parole_id": 5}
            if "FROM parole" in sql:
                return {"id": 5, "statut_verif": "verifiee", "source": "declaree",
                        "citation": "ok", "canal_fil": 0, "canal_msg": 0}
            if "FROM personne" in sql:
                return {"est_titulaire": 0}
            return None

        conf = configparser.ConfigParser()
        conf.read_dict(config.DEFAUTS)
        ctx = Contexte(conf, par="assistant", maintenant=lambda: NOW)
        con = MagicMock()
        with ExitStack() as stack:
            mock_charger = stack.enter_context(patch.object(sp, "charger", return_value=declare))
            mock_verifier = stack.enter_context(patch.object(sp, "verifier", return_value=(declare, [])))
            for cm in (
                patch.object(se, "_connecteur", return_value=_Conn()),
                patch.object(se, "_proposition", return_value=prop),
                patch.object(se, "_message", return_value=(msg, canal)),
                patch.object(se, "_mode", return_value=mode),
                patch.object(se, "_types_garde", return_value=set()),
                patch.object(se, "_garde", return_value=(["nadia@example.com"], [])),
                patch.object(se, "_pieces", return_value=[]),
                patch.object(se, "_destinataires", return_value="Nadia Test"),
                patch.object(depot, "un", side_effect=fake_un),
                patch.object(depot, "tous", return_value=[{"id": 1}]),
                patch.object(depot, "reglage", return_value="0"),
                patch.object(se.paroles, "verification", return_value="none"),
                patch.object(registre, "systeme", return_value="m365"),
                patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2}]),
                patch.object(sp, "engagement_du_mandat", return_value=False),
            ):
                stack.enter_context(cm)
            res = se.cmd_envoyer(con, {"proposition": 7, "preflight": "PF-1", "simuler": True}, ctx)
        self.assertIn("preflight", res)
        self.assertEqual(mock_charger.call_count, 1)
        self.assertIs(mock_verifier.call_args.kwargs["ligne"], declare)

    def test_commitment_without_way_out_still_refused_at_confirm(self):
        ligne = _ligne_confirm(engagement="oui", mode={"envoi": "jamais", "marque": "ninja"})
        with self.assertRaises(Refus) as cm:
            _confirmer(ligne, "Hello Nadia", _ctx(), tous=[])
        self.assertEqual(cm.exception.code, "engagement_sans_mandat")

    def test_blocking_content_still_refused_at_confirm_without_override(self):
        with self.assertRaises(Refus) as cm:
            _confirmer(_ligne_confirm(), r"Bonjour {name}\nMerci.", _ctx(), tous=[])
        self.assertEqual(cm.exception.code, "contenu_bloque")
        self.assertTrue(cm.exception.refus[0]["code"].startswith("contenu_bloque:"))


if __name__ == "__main__":
    unittest.main()
