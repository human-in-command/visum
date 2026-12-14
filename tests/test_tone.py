"""Pure unit tests for draft tone check (visum#20): no database, no server, no network."""
import configparser
import json
import os
import unittest
from contextlib import ExitStack
from unittest.mock import MagicMock, patch

from assistant import i18n, services_envoi as se, services_preflight as sp, services_regles as sr
from assistant import services_style as ss, sortie
from assistant.cli import Contexte
from assistant.noyau import depot, schema, tone

OWNER_CHAT_HISTORY = [
    "Oui ca marche pour moi, on fait comme ca",
    "Ok merci",
    "Je regarde ca en debut d'apres-midi",
    "Tu peux me renvoyer le lien ?",
    "Parfait, a demain 10h",
    "Pas de souci, tiens-moi au courant",
    "Vu, je m'en occupe",
    "On se dit jeudi matin si ca te va",
    "Bien recu merci Nadia",
    "J'arrive dans 5 min",
    "Oui c'est bon pour moi",
    "Merci pour le retour",
    "Je fais un point avec Daniel tout a l'heure",
    "Top merci",
    "Ok on valide cette option",
    "Je te redis en fin de journee",
    "C'est note",
    "Oui on peut decaler a 14h",
    "Nickel, merci Marc",
    "Je regarde et je te dis",
]

OWNER_MAIL_HISTORY = [
    "Bonjour Nadia,\n\nVoici les points de suivi :\n- Validation du lot A terminee.\n"
    "- Revue du lot B prevue jeudi matin.\n- Livraison des livrables vendredi.\n\n"
    "Merci pour ton retour.\n\nCordialement,\nPaul",
    "Bonjour Daniel,\n\nSuite a notre echange, voici le resume :\n- Le budget est cale.\n"
    "- L'equipe demarre lundi prochain.\n- Un premier point aura lieu mercredi.\n\n"
    "N'hesite pas si tu as des questions.\n\nBien cordialement,\nPaul",
    "Bonjour Claire,\n\nPour preparer la reunion de demain :\n- Merci de verifier les chiffres.\n"
    "- Je partagerai la version mise a jour avant 16h.\n\nCordialement,\nPaul",
    "Bonjour Marc,\n\nVoici les elements demandes :\n- **Lot 1** : termine.\n"
    "- **Lot 2** : en cours de verification.\n\nCordialement,\nPaul",
    "Bonjour Sofia,\n\nComme convenu, je te transmets le recapitulatif :\n- Echenance maintenue.\n"
    "- Validation attendue d'ici vendredi.\n\nBien cordialement,\nPaul",
    "Bonjour Henri,\n\nMerci pour ton message. Voici mes retours :\n- Ok sur le perimetre.\n"
    "- A ajuster sur le planning.\n\nCordialement,\nPaul",
]

OFF_TONE_MODERATE = (
    "Bonjour Nadia,\n\n"
    "Voici les elements demandes pour le suivi :\n"
    "- Le deploiement est prevu jeudi matin sur l'environnement cible\n"
    "- Les verifications fonctionnelles sont terminees et conformes\n"
    "- Le compte rendu complet sera transmis des la mise en ligne\n\n"
    "N'hesite pas si tu as la moindre question !"
)

OFF_TONE_STRONG = (
    "## Point d'avancement\n\n"
    "Bonjour Nadia,\n\n"
    "Voici le resume de la situation :\n"
    "- **Lot A** : termine et valide ; mise en production prevue demain.\n"
    "- **Lot B** : en cours d'analyse ; retour attendu vendredi.\n"
    "- **Lot C** : en attente de confirmation des parties prenantes.\n\n"
    "Merci de confirmer si cela te convient !"
)


class _LangueEN(unittest.TestCase):
    def setUp(self):
        self._env = patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(self._env.stop)


class TestExtractionTraits(unittest.TestCase):
    def test_empty_and_none(self):
        for texte in (None, "", "   \n\t  "):
            tr = tone.extraire_traits(texte)
            self.assertEqual(tr["length"], 0)
            for feat in tone.BINARY_FEATURES:
                self.assertFalse(tr[feat], (texte, feat))

    def test_bullets_and_non_bullets(self):
        self.assertTrue(tone.extraire_traits("- first item\n- second item")["bullets"])
        self.assertTrue(tone.extraire_traits("* first item")["bullets"])
        self.assertTrue(tone.extraire_traits("• point one")["bullets"])
        self.assertTrue(tone.extraire_traits("1. first\n2. second")["bullets"])
        self.assertTrue(tone.extraire_traits("1) first\n2) second")["bullets"])
        self.assertFalse(tone.extraire_traits("Temperature is -5 today")["bullets"])
        self.assertFalse(tone.extraire_traits("---\nseparator")["bullets"])
        self.assertFalse(tone.extraire_traits("**bold** and *italic*")["bullets"])
        self.assertFalse(tone.extraire_traits("1. single line without colon")["bullets"])

    def test_colon_list(self):
        self.assertTrue(tone.extraire_traits("Points:\n- one\n- two")["colon_list"])
        self.assertTrue(tone.extraire_traits("Points :\n\n- one")["colon_list"])
        self.assertTrue(tone.extraire_traits("Steps:\n1. first")["colon_list"])
        self.assertTrue(tone.extraire_traits("Steps:\n1. first")["bullets"])
        self.assertFalse(tone.extraire_traits("Meeting at 14:30 tomorrow")["colon_list"])
        self.assertFalse(tone.extraire_traits("Note:\nLooks good to me")["colon_list"])

    def test_bold_and_headings(self):
        self.assertTrue(tone.extraire_traits("This is **important** now")["bold"])
        self.assertTrue(tone.extraire_traits("This is __important__ now")["bold"])
        self.assertFalse(tone.extraire_traits("snake__case__identifier")["bold"])
        self.assertFalse(tone.extraire_traits("only *italic* here")["bold"])
        self.assertTrue(tone.extraire_traits("## Summary\nAll done")["headings"])
        self.assertTrue(tone.extraire_traits("# Title")["headings"])
        self.assertFalse(tone.extraire_traits("See issue #20 and #general")["headings"])

    def test_semicolons_exclamation_and_urls(self):
        self.assertTrue(tone.extraire_traits("Done; next step tomorrow")["semicolons"])
        self.assertFalse(tone.extraire_traits("See you tomorrow ;)")["semicolons"])
        self.assertFalse(tone.extraire_traits("A &amp; B &nbsp; C")["semicolons"])
        self.assertFalse(tone.extraire_traits("Link https://example.com/a;b?x=1!y")["semicolons"])
        self.assertFalse(tone.extraire_traits("Link https://example.com/a;b?x=1!y")["exclamation"])
        self.assertTrue(tone.extraire_traits("Looks good!")["exclamation"])
        self.assertFalse(tone.extraire_traits("Check x != y before merging")["exclamation"])

    def test_emoji_detection_ignores_normal_punctuation(self):
        for s in ("Thanks 👍", "Congrats 🎉", "Done ✅", "Bonjour 🇫🇷", "🚀"):
            self.assertTrue(tone.extraire_traits(s)["emoji"], s)
        for s in ("Café — résumé • 100 € → suite… « oui »", "Simple ASCII text."):
            self.assertFalse(tone.extraire_traits(s)["emoji"], s)


class TestReferenceEtScoring(unittest.TestCase):
    def test_threshold_constant_is_documented_and_in_range(self):
        self.assertIsInstance(tone.ALERT_THRESHOLD, float)
        self.assertGreater(tone.ALERT_THRESHOLD, 0.0)
        self.assertLess(tone.ALERT_THRESHOLD, 1.0)

    def test_good_casual_draft_scores_zero(self):
        res = tone.evaluer_ton(
            "Oui ca marche pour moi, on se dit demain matin vers 10h.",
            canal_type="chat_1a1",
            historique=OWNER_CHAT_HISTORY,
        )
        self.assertEqual(res["score"], 0.0)
        self.assertFalse(res["alert"])
        self.assertEqual(res["features"], [])
        self.assertEqual(res["contributions"], {})
        self.assertEqual(res["sample_size"], len(OWNER_CHAT_HISTORY))

    def test_single_minor_feature_does_not_false_alert(self):
        for draft in (
            "Super, merci beaucoup !",
            "Top merci 👍",
            "On peut regarder ca demain matin avec Daniel et Nadia si tout le monde est disponible, "
            "je te confirme l'horaire des que j'ai leur retour.",
        ):
            res = tone.evaluer_ton(draft, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY)
            self.assertFalse(res["alert"], (draft, res))
            self.assertLess(res["score"], tone.ALERT_THRESHOLD)

    def test_off_tone_drafts_in_casual_chat_alert_in_expected_band(self):
        mod = tone.evaluer_ton(OFF_TONE_MODERATE, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY)
        strong = tone.evaluer_ton(OFF_TONE_STRONG, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY)
        self.assertTrue(mod["alert"], mod)
        self.assertTrue(strong["alert"], strong)
        self.assertGreater(mod["score"], tone.ALERT_THRESHOLD)
        self.assertGreater(strong["score"], mod["score"])
        self.assertIn("bullets", mod["features"])
        self.assertIn("colon_list", mod["features"])
        self.assertIn("relative_length", mod["features"])
        self.assertIn("bold", strong["features"])
        self.assertIn("headings", strong["features"])
        # features are ordered by descending contribution
        vals = [strong["contributions"][f] for f in strong["features"]]
        self.assertEqual(vals, sorted(vals, reverse=True))

    def test_bullet_list_alone_in_one_to_one_chat_alerts(self):
        draft = "Voici les points :\n- lot A valide\n- lot B demain"
        res = tone.evaluer_ton(draft, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY)
        self.assertTrue(res["alert"], res)
        self.assertGreaterEqual(res["score"], tone.ALERT_THRESHOLD)
        self.assertEqual(set(res["features"]), {"bullets", "colon_list"})

    def test_same_structured_draft_in_email_does_not_alert_when_owner_uses_bullets(self):
        res = tone.evaluer_ton(
            OFF_TONE_MODERATE,
            canal_type="conversation_mail",
            historique=OWNER_MAIL_HISTORY,
        )
        self.assertFalse(res["alert"], res)
        self.assertLess(res["score"], tone.ALERT_THRESHOLD)

    def test_bayesian_fallback_when_history_is_empty_or_thin(self):
        empty_good = tone.evaluer_ton("Ok thanks Daniel", canal_type="chat_1a1", historique=[])
        empty_bad = tone.evaluer_ton(OFF_TONE_STRONG, canal_type="chat_1a1", historique=[])
        self.assertEqual(empty_good["sample_size"], 0)
        self.assertEqual(empty_good["score"], 0.0)
        self.assertFalse(empty_good["alert"])
        self.assertTrue(empty_bad["alert"])

        # One bullet message out of 1 in history does not immediately erase the chat prior
        ref_thin = tone.construire_reference(["- one\n- two"], canal_type="chat_1a1")
        ref_rich = tone.construire_reference(["- one\n- two"] * 30, canal_type="chat_1a1")
        self.assertLess(ref_thin["rates"]["bullets"], 0.25)
        self.assertGreater(ref_rich["rates"]["bullets"], tone.HABITUAL_RATE)

        # When owner habitually uses bullets in chat, a bulleted draft is not penalized for bullets
        habitual = tone.evaluer_ton(
            "Points:\n- first\n- second",
            canal_type="chat_1a1",
            historique=["Notes:\n- item one\n- item two"] * 30,
        )
        self.assertNotIn("bullets", habitual["features"])
        self.assertNotIn("colon_list", habitual["features"])
        self.assertFalse(habitual["alert"])

    def test_validated_style_rules_adjust_reference_unvalidated_ignored(self):
        emoji_history = ["Top merci 👍"] * 25
        # Owner normally uses emojis in chat -> 0 emoji contribution
        base = tone.evaluer_ton("Merci 👍", canal_type="chat_1a1", historique=emoji_history)
        self.assertEqual(base["score"], 0.0)

        # Unvalidated style rule saying emojis=never must NOT take effect
        proposed_only = tone.evaluer_ton(
            "Merci 👍",
            canal_type="chat_1a1",
            historique=emoji_history,
            styles=[{"validation": "non_validee", "emojis": "jamais"}],
        )
        self.assertEqual(proposed_only["score"], 0.0)

        # Validated style rule saying emojis=never drives emoji rate to 0 (both flat and nested shapes)
        for style_arg in (
            [{"validation": "valide", "emojis": "jamais"}],
            {"validation": "valide", "style": {"emojis": "jamais", "longueur": "courte"}},
        ):
            validated = tone.evaluer_ton(
                "Merci 👍",
                canal_type="chat_1a1",
                historique=emoji_history,
                styles=style_arg,
            )
            self.assertIn("emoji", validated["features"])
            self.assertGreater(validated["score"], 0.0)

    def test_language_agnostic_english_and_german(self):
        en_history = ["Sounds good", "Thanks Claire", "Let's sync at 2pm", "Sure, on it"] * 5
        en_ok = tone.evaluer_ton("Sure, I can check that tomorrow morning.", canal_type="chat_1a1", historique=en_history)
        en_off = tone.evaluer_ton(
            "## Status Update\n\nHi Claire,\n\nHere are the items:\n"
            "- **Task A**: completed; deployed to staging.\n"
            "- **Task B**: in progress; review planned for Friday.\n\n"
            "Let me know if anything is unclear!",
            canal_type="chat_1a1",
            historique=en_history,
        )
        self.assertFalse(en_ok["alert"])
        self.assertTrue(en_off["alert"])

        de_off = tone.evaluer_ton(
            "## Zusammenfassung\n\nHallo Marc,\n\nHier sind die Punkte:\n"
            "- **Punkt 1**: erledigt; bereit fur morgen.\n"
            "- **Punkt 2**: in Arbeit; Ruckmeldung folgt.\n\nVielen Dank!",
            canal_type="chat_1a1",
            historique=en_history,
        )
        self.assertTrue(de_off["alert"])

    def test_custom_threshold(self):
        res = tone.evaluer_ton(OFF_TONE_MODERATE, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY, seuil=0.90)
        self.assertEqual(res["threshold"], 0.9)
        self.assertFalse(res["alert"])


class TestHistoriqueAplati(unittest.TestCase):
    """visum#67 : un message de référence long sans retour à la ligne (corps Microsoft 365 aplati) a une structure
    inconnue ; il sort des taux de structure, pas de la longueur ni des autres traits."""

    APLATI = "Bonjour Nadia, " + "voici le point sur le dossier et les suites a donner cette semaine ; " * 4 + "Paul !"

    def test_seuil_nomme(self):
        self.assertEqual(tone.FLATTENED_MIN_LENGTH, 200)
        self.assertTrue(tone.structure_inconnue("x" * 201))
        self.assertFalse(tone.structure_inconnue("x" * 200))
        self.assertFalse(tone.structure_inconnue("x" * 150 + "\n" + "x" * 150))

    def test_aplatis_exclus_des_taux_de_structure(self):
        self.assertGreater(len(self.APLATI), tone.FLATTENED_MIN_LENGTH)
        prior = tone.CHANNEL_PRIORS["conversation_mail"]
        ref = tone.construire_reference([self.APLATI] * 30, canal_type="conversation_mail")
        for feat in tone.STRUCTURAL_FEATURES:
            self.assertAlmostEqual(ref["rates"][feat], prior[feat])        # repli sur le prior du canal
        self.assertGreater(ref["rates"]["semicolons"], tone.HABITUAL_RATE)  # les autres traits comptent
        self.assertGreater(ref["rates"]["exclamation"], tone.HABITUAL_RATE)
        self.assertEqual(ref["sample_size"], 30)

    def test_longueur_compte_tout(self):
        ref = tone.construire_reference([self.APLATI] * 30, canal_type="conversation_mail")
        attendu = (30 * len(self.APLATI) + tone.PRIOR_STRENGTH * 350.0) / (30 + tone.PRIOR_STRENGTH)
        self.assertAlmostEqual(ref["length"], attendu)

    def test_message_court_sans_ligne_reste_compte(self):
        ref = tone.construire_reference(["Ok merci"] * 30, canal_type="chat_1a1")
        self.assertLess(ref["rates"]["bullets"], tone.CHANNEL_PRIORS["chat_1a1"]["bullets"])

    def test_historique_structure_garde_ses_puces(self):
        structure = "Bonjour Nadia,\n\nVoici le point :\n- un\n- deux\n\nPaul"
        ref = tone.construire_reference([self.APLATI] * 30 + [structure] * 5, canal_type="conversation_mail")
        attendu = (5 + tone.PRIOR_STRENGTH * 0.20) / (5 + tone.PRIOR_STRENGTH)
        self.assertAlmostEqual(ref["rates"]["bullets"], attendu)


class TestAvertissementEtSortie(_LangueEN):
    def test_warning_one_line_en_and_fr(self):
        self.assertIsNone(tone.avertissement(None))
        self.assertIsNone(tone.avertissement({"score": 0.1, "threshold": 0.3, "alert": False, "features": []}))
        res = tone.evaluer_ton(OFF_TONE_STRONG, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY)
        w_en = tone.avertissement(res)
        self.assertIsNotNone(w_en)
        self.assertNotIn("\n", w_en)
        self.assertIn("tone alert", w_en)
        self.assertIn("bullets", w_en)

        with patch.dict(os.environ, {"VISUM_LANG": "fr"}):
            w_fr = tone.avertissement(res)
        self.assertNotIn("\n", w_fr)
        self.assertIn("alerte de ton", w_fr)
        self.assertIn("bullets", w_fr)

    def test_json_output_keys_unchanged_in_english(self):
        res = tone.evaluer_ton(OFF_TONE_STRONG, canal_type="chat_1a1", historique=OWNER_CHAT_HISTORY)
        tr = sortie.traduire({"tone_check": res})
        self.assertEqual(tr["tone_check"], res)


class TestWiringSansBase(_LangueEN):
    def test_verifier_ton_skips_notes_and_agenda(self):
        for ctype in ("notes", "agenda"):
            self.assertIsNone(ss.verifier_ton(None, OFF_TONE_STRONG, {"id": 1, "type": ctype}))
        self.assertIsNone(ss.verifier_ton(None, OFF_TONE_STRONG, None))

    def test_verifier_ton_reads_owner_history_and_never_blocks(self):
        rows = [{"corps_texte": t} for t in OWNER_CHAT_HISTORY]
        with patch.object(depot, "tous", return_value=rows) as mocked_tous:
            res = ss.verifier_ton(None, OFF_TONE_STRONG, {"id": 7, "type": "chat_1a1", "espace_id": 2})
        self.assertTrue(res["alert"])
        sql, params = mocked_tous.call_args[0][1], mocked_tous.call_args[0][2]
        self.assertIn("emetteur='titulaire'", sql)
        self.assertIn("espace_id=?", sql)
        self.assertEqual(params[0], "chat_1a1")
        self.assertEqual(params[1], 2)

    def test_preflight_confirm_returns_tone_check_and_warns_without_blocking(self):
        ligne_pf = {
            "id": 9,
            "action": "message",
            "canal_id": 7,
            "destinataires": [{"personne_id": 2, "nom": "Nadia"}],
            "message_id": 42,
            "engagement": "non",
            "etat": "ouvert",
            "cree_le": "2026-12-08T10:00:00Z",
            "expire_le": "2026-12-08T10:20:00Z",
            "texte_sha256": None,
            "envoi_id": None,
            "contexte": {"alertes": [], "style": []},
            "mode": {"envoi": "proposition", "marque": "ninja"},
            "mail_operation": None,
        }
        canal = {"id": 7, "type": "chat_1a1", "titre": "Nadia", "ref_externe": "chat-nadia", "espace_id": 1}
        ctx = Contexte(configparser.ConfigParser(), par="assistant")
        ctx.maintenant = lambda: "2026-12-08T10:05:00Z"

        fake_con = MagicMock()
        fake_con.execute.return_value.rowcount = 1

        with ExitStack() as stack:
            stack.enter_context(patch.object(sp, "charger", return_value=ligne_pf))
            stack.enter_context(patch.object(sp, "engagement_du_mandat", return_value=False))
            stack.enter_context(patch.object(sp, "controle_bouge", return_value={"nouveaux": [], "refus": [], "decision": "ok"}))
            stack.enter_context(patch.object(sp, "membres_a_confirmer", return_value=False))
            stack.enter_context(patch.object(se, "_connecteur", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "un", return_value=canal))
            stack.enter_context(patch.object(depot, "tous", return_value=[{"corps_texte": t} for t in OWNER_CHAT_HISTORY]))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            out = sp.cmd_confirmer(fake_con, {"reference": "PF-9", "texte": OFF_TONE_STRONG}, ctx)

        self.assertEqual(out["etat"], "confirme")
        self.assertIn("tone_check", out)
        self.assertTrue(out["tone_check"]["alert"])
        self.assertTrue(any("tone alert" in w for w in ctx.avertissements))

    def test_propose_stores_tone_check_and_warns_without_blocking(self):
        msg = {"id": 42, "canal_id": 7, "auteur_nom": "Nadia", "auteur_personne_id": 2,
               "recu_le": "2026-12-08T10:00:00Z", "corps_texte": "Tu peux faire un point ?",
               "a_pieces": 0, "sujet_id": None, "statut": "a_repondre"}
        canal = {"id": 7, "type": "chat_1a1", "titre": "Nadia", "ref_externe": "chat-nadia", "espace_id": 1}
        mode = {"envoi": "proposition", "marque": "ninja", "regle_mode_id": 1, "explication": []}
        ctx = Contexte(configparser.ConfigParser(), par="assistant")
        ctx.maintenant = lambda: "2026-12-08T10:05:00Z"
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
            stack.enter_context(patch.object(se, "_message", return_value=(msg, canal)))
            stack.enter_context(patch.object(se, "rafale_de", return_value=(msg, [], None)))
            stack.enter_context(patch.object(se, "_mode", return_value=mode))
            stack.enter_context(patch.object(se, "reactions_titulaire", return_value=[]))
            stack.enter_context(patch.object(se, "_pieces", return_value=[]))
            stack.enter_context(patch.object(se, "_destinataires", return_value="Nadia"))
            stack.enter_context(patch.object(sr, "interlocuteurs", return_value=[{"personne_id": 2, "groupes": []}]))
            stack.enter_context(patch.object(ss, "textes_titulaire_canal_type", return_value=OWNER_CHAT_HISTORY))
            stack.enter_context(patch.object(ss, "resoudre_pour", return_value={"validation": "aucun", "style": {}}))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
            stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
            stack.enter_context(patch.object(depot, "ajouter_etat"))
            out = se.cmd_proposer(
                None,
                {"message": 42, "texte": OFF_TONE_STRONG, "jugement": "non", "raison": "needs review"},
                ctx,
            )

        self.assertIsNone(out["bridge"])
        self.assertIn("tone_check", out)
        self.assertTrue(out["tone_check"]["alert"])
        self.assertTrue(any("tone alert" in w for w in ctx.avertissements))
        # Stored as valid JSON on proposition.tone_check and decoded on read back
        raw_stored = stored["proposition"]["tone_check"]
        self.assertIsInstance(raw_stored, str)
        self.assertEqual(json.loads(raw_stored), out["tone_check"])
        self.assertEqual(out["proposition"]["tone_check"], out["tone_check"])

    def test_migration_27_adds_column_and_is_idempotent(self):
        class FakeCon:
            def __init__(self, cols):
                self.cols = list(cols)
                self.executed = []

            def execute(self, sql, _params=()):
                self.executed.append(sql)
                if sql.upper().startswith("PRAGMA TABLE_INFO(PROPOSITION)"):
                    rows = [(i, c, "", 0, None, 0) for i, c in enumerate(self.cols)]
                    return MagicMock(fetchall=lambda: rows)
                if "ADD COLUMN tone_check" in sql:
                    self.cols.append("tone_check")
                return MagicMock()

        con = FakeCon(["id", "texte", "etat"])
        schema._migration_27(con)
        self.assertIn("tone_check", con.cols)
        self.assertEqual(sum(1 for s in con.executed if "ALTER TABLE proposition" in s), 1)

        # Second run is a clean no-op
        schema._migration_27(con)
        self.assertEqual(sum(1 for s in con.executed if "ALTER TABLE proposition" in s), 1)


class TestPeutReutiliserCache(unittest.TestCase):
    """visum#319: pure freshness gate for a cached `tone_check` (no database)."""

    def cached(self, **kw):
        tc = {"score": 0.42, "threshold": 0.30, "alert": True, "features": ["bullets"],
              "contributions": {"bullets": 0.18}, "sample_size": 12}
        tc.update(kw)
        return tc

    def test_valid_cache_without_newer_bounds_is_reusable(self):
        at = "2026-12-08T10:00:00Z"
        self.assertTrue(tone.peut_reutiliser_cache(self.cached(), at))
        self.assertTrue(tone.peut_reutiliser_cache(
            self.cached(), at, derniere_modif_style="2026-12-08T09:00:00Z",
            dernier_msg_titulaire="2026-12-08T09:30:00Z"))
        # A bound exactly at the computation instant does not invalidate it (strictly after only).
        self.assertTrue(tone.peut_reutiliser_cache(self.cached(), at, derniere_modif_style=at))

    def test_newer_style_or_owner_message_invalidates(self):
        at = "2026-12-08T10:00:00Z"
        self.assertFalse(tone.peut_reutiliser_cache(
            self.cached(), at, derniere_modif_style="2026-12-08T10:00:01Z"))
        self.assertFalse(tone.peut_reutiliser_cache(
            self.cached(), at, dernier_msg_titulaire="2026-12-08T11:00:00Z"))

    def test_missing_or_corrupt_cache_is_never_reusable(self):
        at = "2026-12-08T10:00:00Z"
        for mauvais in (None, {}, [], "tone_check", {"score": 0.42},
                        self.cached(score="high"), self.cached(alert="yes"),
                        self.cached(features="bullets"), self.cached(contributions=[]),
                        self.cached(sample_size=-1)):
            self.assertFalse(tone.peut_reutiliser_cache(mauvais, at), mauvais)
        for marque in (None, "", "   "):
            self.assertFalse(tone.peut_reutiliser_cache(self.cached(), marque), marque)

    def test_verifier_ton_ou_reutiliser_skips_notes_agenda_and_no_channel_without_db(self):
        for ctype in ("notes", "agenda"):
            self.assertIsNone(ss.verifier_ton_ou_reutiliser(None, OFF_TONE_STRONG, {"id": 1, "type": ctype}))
        self.assertIsNone(ss.verifier_ton_ou_reutiliser(None, OFF_TONE_STRONG, None))


if __name__ == "__main__":
    unittest.main()
