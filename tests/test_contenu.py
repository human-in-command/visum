"""Pure unit tests for draft content check (visum#110): no database, no server, no network."""
import configparser
import contextlib
import io
import json
import os
import unittest
from contextlib import ExitStack
from unittest.mock import MagicMock, patch

from assistant import cli, erreurs, i18n, services_chat as sch, services_envoi as se
from assistant import services_preflight as sp, services_regles as sr, services_style as ss, sortie
from assistant.cli import Contexte
from assistant.noyau import contenu, depot


class _LangueEN(unittest.TestCase):
    def setUp(self):
        self._env = patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(self._env.stop)


class TestEchappements(unittest.TestCase):
    def test_detects_literal_escapes_with_exact_offsets(self):
        for sample, needle in (
            (r"Bonjour Nadia,\nJe reviens vers toi demain.", r"\n"),
            (r"Col 1\tCol 2", r"\t"),
            (r"Line 1\r\nLine 2", r"\r"),
            (r'He said \"yes\" yesterday.', r'\"'),
            (r"It\'s ready for Marc.", r"\'"),
            (r"Caf\u00e9 demain matin ?", r"\u00e9"),
        ):
            with self.subTest(sample=sample):
                res = contenu.controler_contenu(sample, cible=contenu.CIBLE_TEAMS)
                hits = [c for c in res if c["code"] == contenu.CODE_ECHAPPEMENT]
                self.assertTrue(hits, res)
                self.assertTrue(all(c["blocking"] for c in hits))
                self.assertEqual(hits[0]["position"], sample.index(needle))
                self.assertIn(needle, hits[0]["excerpt"])

    def test_false_positives_code_and_windows_paths_are_not_flagged(self):
        cases = [
            r"In Python, split lines with `\n` and tabs with `\t`.",
            "Here is the snippet:\n```python\nprint(\"hello\\nworld\\t!\")\n```\nLet me know.",
            r"The report is saved in C:\new\temp\report.txt for Daniel.",
            r"Shared folder: \\fileserver\team\new_notes\summary.docx",
            r"Config folder: %LOCALAPPDATA%\temp\notes.txt",
            "Escaped markdown stars \\*not italic\\* and \\_not bold\\_.",
            "Clean message for Nadia.\nReal newline here, no problem.",
        ]
        for sample in cases:
            with self.subTest(sample=sample):
                res = contenu.controler_contenu(sample, cible=contenu.CIBLE_TEAMS)
                hits = [c for c in res if c["code"] == contenu.CODE_ECHAPPEMENT]
                self.assertEqual(hits, [], (sample, hits))


class TestVariablesModele(unittest.TestCase):
    def test_detects_en_and_fr_unfilled_placeholders(self):
        cases = [
            "Hello {name}, thanks for the update.",
            "Bonjour {{first_name}}, merci pour le retour.",
            "Hi <NAME>, please see the attached slides.",
            "Bonjour <FIRST_NAME>, on se voit demain.",
            "Budget confirmed for [TO COMPLETE].",
            "Merci de valider le point [À COMPLÉTER] avant jeudi.",
            "Date retenue : [A COMPLETER].",
            "On confirme le montant [À CONFIRMER] avec Claire.",
            "Please add [INSERT LINK] before sending.",
            "Contact: [YOUR NAME] from the team.",
            "Bonjour [PRÉNOM], bien reçu.",
            "Réunion prévue le [DATE] avec Paul.",
            "Draft for Daniel: TODO add the final numbers.",
            "Schedule is TBD for next week.",
            "FIXME check the figure with Sofia.",
            "See <to complete> for details.",
            "Voir <à compléter> avant demain.",
        ]
        for sample in cases:
            with self.subTest(sample=sample):
                res = contenu.controler_contenu(sample, cible=contenu.CIBLE_TEAMS)
                hits = [c for c in res if c["code"] == contenu.CODE_VARIABLE]
                self.assertTrue(hits, (sample, res))
                self.assertTrue(all(c["blocking"] for c in hits))
                self.assertEqual(set(hits[0]), {"code", "excerpt", "position", "blocking"})

    def test_visum_markers_and_legitimate_braces_are_never_flagged(self):
        cases = [
            "Hi Marc,\n\nHere is the chart:\n[image: chart.png]\n\nThanks.",
            "Updated graph: [IMAGE:  kofi.gif ] ready for review.",
            "[Bloc assistant] Focus block for Priya.",
            "🤖 Assistant\nBonjour Claire, je reviens vers toi.",
            'The payload is {"status": "ok", "count": 3} as expected.',
            "Allowed values are {1, 2, 3} or empty {}.",
            "Endpoint path is users/{userId}/messages in the API.",
            "Template syntax uses `{name}` and `[TO COMPLETE]` inside backticks.",
            "```\nHello {name}, TODO fill <DATE>\n```",
            "See the [date](https://example.com/calendar) for details.",
            "Send to <nadia@example.com> or check <https://example.com>.",
            "Je note ça dans ma todo list pour demain.",
        ]
        for sample in cases:
            with self.subTest(sample=sample):
                res = contenu.controler_contenu(sample, cible=contenu.CIBLE_MAIL_HTML)
                hits = [c for c in res if c["code"] == contenu.CODE_VARIABLE]
                self.assertEqual(hits, [], (sample, hits))

    def test_custom_signature_mark_in_brackets_is_not_flagged(self):
        text = "[Assistant]\nBonjour Henri, bien reçu."
        res = contenu.controler_contenu(text, cible=contenu.CIBLE_TEAMS, marque="[Assistant]")
        self.assertEqual(res, [])

    def test_uppercase_html_tags_are_markup_warnings_not_blocking_placeholders(self):
        res = contenu.controler_contenu("Line one<BR>Line two<DIV>test</DIV>", cible=contenu.CIBLE_TEAMS)
        codes = [(c["code"], c["blocking"]) for c in res]
        self.assertIn((contenu.CODE_BALISAGE, False), codes)
        self.assertNotIn((contenu.CODE_VARIABLE, True), codes)


class TestBalisageParCible(unittest.TestCase):
    def test_cible_de_mapping(self):
        self.assertEqual(contenu.cible_de("chat_1a1"), contenu.CIBLE_TEAMS)
        self.assertEqual(contenu.cible_de("chat_groupe"), contenu.CIBLE_TEAMS)
        self.assertEqual(contenu.cible_de("notes"), contenu.CIBLE_TEAMS)
        self.assertEqual(contenu.cible_de("conversation_mail", mail_operation=True), contenu.CIBLE_MAIL_HTML)
        self.assertEqual(contenu.cible_de("conversation_mail", mail_operation=False), contenu.CIBLE_TEXTE_BRUT)

    def test_teams_rendering_table(self):
        rendered_ok = (
            "## Summary\n\n"
            "Hello Nadia, **bold** and *italic* and [site](https://example.com).\n\n"
            "> Quoted point\n\n"
            "| A | B |\n|---|---|\n| 1 | 2 |"
        )
        self.assertEqual(
            [c for c in contenu.controler_contenu(rendered_ok, cible=contenu.CIBLE_TEAMS)
             if c["code"] == contenu.CODE_BALISAGE],
            [],
        )
        for sample in (
            "Hello <b>Nadia</b>",
            "Check `config.ini` please.",
            "```\nsome code\n```",
            "This is __bold__ text.",
            "This is ~~old~~ text.",
        ):
            with self.subTest(sample=sample):
                hits = [c for c in contenu.controler_contenu(sample, cible=contenu.CIBLE_TEAMS)
                        if c["code"] == contenu.CODE_BALISAGE]
                self.assertTrue(hits, sample)
                self.assertTrue(all(not c["blocking"] for c in hits))

    def test_mail_html_rendering_table(self):
        rendered_ok = (
            "Hello Daniel,\n\n"
            "Here is the **summary** with *emphasis* and [link](https://example.com):\n"
            "- first item\n"
            "- second item\n\n"
            "Thanks."
        )
        self.assertEqual(
            [c for c in contenu.controler_contenu(rendered_ok, cible=contenu.CIBLE_MAIL_HTML)
             if c["code"] == contenu.CODE_BALISAGE],
            [],
        )
        for sample in (
            "Hello <br>Daniel",
            "## Section title\nBody text.",
            "| Col1 | Col2 |\n|---|---|\n| 1 | 2 |",
            "> Quoted line in mail",
            "Run `visum state` now.",
            "This is __bold__ and ~~struck~~.",
        ):
            with self.subTest(sample=sample):
                hits = [c for c in contenu.controler_contenu(sample, cible=contenu.CIBLE_MAIL_HTML)
                        if c["code"] == contenu.CODE_BALISAGE]
                self.assertTrue(hits, sample)
                self.assertTrue(all(not c["blocking"] for c in hits))

    def test_plain_text_mail_rendering_table(self):
        for sample in (
            "Hello **Paul**",
            "See *important* note",
            "Open [report](https://example.com)",
            "Hello <p>Paul</p>",
            "## Heading\nText",
            "Use `flag` here.",
        ):
            with self.subTest(sample=sample):
                hits = [c for c in contenu.controler_contenu(sample, cible=contenu.CIBLE_TEXTE_BRUT)
                        if c["code"] == contenu.CODE_BALISAGE]
                self.assertTrue(hits, sample)
                self.assertTrue(all(not c["blocking"] for c in hits))
        self.assertEqual(
            contenu.controler_contenu("Bonjour Paul, bien reçu merci.", cible=contenu.CIBLE_TEXTE_BRUT),
            [],
        )


class TestTroncature(unittest.TestCase):
    def test_detects_unbalanced_delimiters_and_cut_endings(self):
        cases = [
            "Bonjour Nadia (je confirme demain",
            "Voici les détails [voir pièce jointe",
            'Marc a dit "on valide demain',
            "Il a répondu « on regarde",
            "Bonjour Claire,",
            "Point validé ;",
            "I will send the document to",
            "Je reviens vers toi avec",
            "Je transmets le dossier à",
            "On regarde ensemble l'",
        ]
        for sample in cases:
            with self.subTest(sample=sample):
                res = contenu.controler_contenu(sample, cible=contenu.CIBLE_TEAMS)
                hits = [c for c in res if c["code"] == contenu.CODE_TRONQUE]
                self.assertTrue(hits, (sample, res))
                self.assertTrue(all(not c["blocking"] for c in hits))

    def test_complete_messages_smileys_lists_and_inches_are_not_flagged(self):
        cases = [
            "Oui ça marche pour moi, à demain :)",
            "Super merci ;-)",
            "1) Premier point\n2) Deuxième point",
            'The screen is 15" wide and works well.',
            "L'équipe n'a pas d'objection, c'est validé.",
            "Don't worry, it's already done.",
            "Bonjour Marc, voici [image: chart.png] pour la réunion.",
            "Use `foo(` inside code without closing it.",
            "Ok",
        ]
        for sample in cases:
            with self.subTest(sample=sample):
                res = contenu.controler_contenu(sample, cible=contenu.CIBLE_TEAMS)
                hits = [c for c in res if c["code"] == contenu.CODE_TRONQUE]
                self.assertEqual(hits, [], (sample, hits))


class TestHelpersEtSurface(_LangueEN):
    def test_normaliser_contournements_and_partitionner(self):
        valides, inconnus = contenu.normaliser_contournements(["literal_escape", "unfilled_placeholder,literal_escape"])
        self.assertEqual(valides, ["literal_escape", "unfilled_placeholder"])
        self.assertEqual(inconnus, [])

        valides, inconnus = contenu.normaliser_contournements(["literal_escape", "bogus", "truncated_text"])
        self.assertEqual(valides, ["literal_escape"])
        self.assertEqual(inconnus, ["bogus", "truncated_text"])

        constats = contenu.controler_contenu(r"Hi {name}\nSee <b>this</b>", cible=contenu.CIBLE_TEAMS)
        restants, utilises = contenu.partitionner_blocages(constats, ["literal_escape"])
        self.assertEqual([c["code"] for c in restants], ["unfilled_placeholder"])
        self.assertEqual(utilises, ["literal_escape"])

    def test_sortie_preserves_finding_keys_and_error_block_has_subcode(self):
        constats = contenu.controler_contenu(r"Bonjour\nNadia", cible=contenu.CIBLE_TEAMS)
        translated = sortie.traduire({"content_check": constats, "content_overrides": ["literal_escape"]})
        self.assertEqual(translated["content_check"], constats)
        self.assertEqual(translated["content_overrides"], ["literal_escape"])

        bloc = erreurs.bloc_erreur("contenu_bloque:literal_escape", "blocked")
        self.assertEqual(
            (bloc["code"], bloc["subcode"], bloc["exit"], bloc["family"]),
            ("content_blocked", "literal_escape", 3, "guardrail"),
        )

    def test_cli_parses_repeatable_despite_content_and_refuses_french(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        ns = parseur.parse_args([
            "preflight", "confirm", "PF-9", "--text", "ok",
            "--despite-content", "literal_escape",
            "--despite-content", "unfilled_placeholder",
        ])
        self.assertEqual(ns.malgre_contenu, ["literal_escape", "unfilled_placeholder"])

        with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaises(SystemExit) as cm:
                parseur.parse_args(["preflight", "confirm", "PF-9", "--text", "ok", "--malgre-contenu", "literal_escape"])
        self.assertEqual(cm.exception.code, 2)


class TestIntegrationPreflightEtPropose(_LangueEN):
    def _ligne_pf(self, action="message", mail_operation=None, canal_type="chat_1a1"):
        return {
            "id": 9,
            "action": action,
            "canal_id": 7,
            "destinataires": [{"personne_id": 2, "nom": "Nadia"}],
            "message_id": 42,
            "engagement": "non",
            "etat": "ouvert",
            "cree_le": "2026-12-08T10:00:00Z",
            "expire_le": "2026-12-08T10:20:00Z",
            "texte_sha256": None,
            "envoi_id": None,
            "contexte": {"alertes": [], "style": [], "canal": {"id": 7, "type": canal_type}},
            "mode": {"envoi": "proposition", "marque": "ninja"},
            "mail_operation": mail_operation,
        }

    def _run_confirm(self, args, ligne_pf, canal_type="chat_1a1"):
        canal = {"id": 7, "type": canal_type, "titre": "Nadia", "ref_externe": "chat-nadia", "espace_id": 1}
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
            stack.enter_context(patch.object(depot, "tous", return_value=[]))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            if ligne_pf.get("mail_operation"):
                from assistant import services_mail as sm
                stack.enter_context(patch.object(
                    sm, "preparer_confirmation",
                    return_value=({"objet_confirme": "Subject", "pieces_jointes": "[]", "mail_sha256": "abc"}, {"objet": "Subject"}),
                ))
            out = sp.cmd_confirmer(fake_con, dict({"reference": "PF-9"}, **args), ctx)
        return out, ctx, fake_con

    def test_preflight_confirm_blocks_on_literal_escape_and_placeholder(self):
        with self.assertRaises(erreurs.Refus) as cm:
            self._run_confirm({"texte": r"Bonjour Nadia,\nJe confirme demain."}, self._ligne_pf())
        self.assertEqual(cm.exception.code, "contenu_bloque")
        self.assertEqual(erreurs.code_de(cm.exception), "contenu_bloque:literal_escape")
        self.assertEqual(erreurs.sortie(erreurs.code_de(cm.exception)), 3)

        with self.assertRaises(erreurs.Refus) as cm2:
            self._run_confirm({"texte": "Bonjour [À COMPLÉTER], merci."}, self._ligne_pf())
        self.assertEqual(erreurs.code_de(cm2.exception), "contenu_bloque:unfilled_placeholder")
        self.assertEqual(erreurs.sortie(erreurs.code_de(cm2.exception)), 3)

    def test_preflight_confirm_allows_with_despite_content_and_traces_override(self):
        # Partial override (two blocking codes, only one overridden) still refuses
        with self.assertRaises(erreurs.Refus) as cm:
            self._run_confirm(
                {"texte": r"Hi {name}\nThanks.", "malgre_contenu": ["literal_escape"]},
                self._ligne_pf(),
            )
        self.assertEqual(erreurs.code_de(cm.exception), "contenu_bloque:unfilled_placeholder")

        # Overriding both blocking codes succeeds and persists audit trace in preflight.contexte
        out, ctx, fake_con = self._run_confirm(
            {"texte": r"Hi {name}\nThanks.", "malgre_contenu": ["literal_escape", "unfilled_placeholder"]},
            self._ligne_pf(),
        )
        self.assertEqual(out["etat"], "confirme")
        self.assertEqual(out["content_overrides"], ["literal_escape", "unfilled_placeholder"])
        self.assertEqual({c["code"] for c in out["content_check"]}, {"literal_escape", "unfilled_placeholder"})
        self.assertTrue(any("despite blocking content" in w for w in ctx.avertissements))

        # Check persisted context JSON in UPDATE preflight
        update_params = fake_con.execute.call_args[0][1]
        persisted_ctx = json.loads(update_params[3])
        self.assertEqual(persisted_ctx["content_overrides"], ["literal_escape", "unfilled_placeholder"])
        self.assertEqual(persisted_ctx["content_check"], out["content_check"])

    def test_preflight_confirm_rejects_unknown_despite_content_code(self):
        with self.assertRaises(erreurs.ErreurUsage) as cm:
            self._run_confirm({"texte": "Ok merci.", "malgre_contenu": ["bogus_code"]}, self._ligne_pf())
        self.assertEqual(erreurs.sortie(cm.exception.code_erreur), 2)

    def test_preflight_confirm_warns_without_blocking_on_advisory_findings(self):
        out, ctx, _ = self._run_confirm({"texte": "Hello <b>Nadia</b>, ready"}, self._ligne_pf())
        self.assertEqual(out["etat"], "confirme")
        self.assertEqual([c["code"] for c in out["content_check"]], ["unrendered_markup"])
        self.assertFalse(out["content_check"][0]["blocking"])
        self.assertTrue(any("unrendered_markup" in w for w in ctx.avertissements))

    def test_preflight_confirm_mail_target_distinguishes_html_vs_plain_text(self):
        # Mail to third party (mail_operation set) uses markdown_vers_html: **bold** ok, ## heading warns
        out_html, _, _ = self._run_confirm(
            {"texte": "Hello **Daniel**, all good."},
            self._ligne_pf(action="mail", mail_operation="repondre", canal_type="conversation_mail"),
            canal_type="conversation_mail",
        )
        self.assertEqual(out_html["content_check"], [])

        out_heading, _, _ = self._run_confirm(
            {"texte": "## Summary\nAll good."},
            self._ligne_pf(action="mail", mail_operation="repondre", canal_type="conversation_mail"),
            canal_type="conversation_mail",
        )
        self.assertEqual([c["code"] for c in out_heading["content_check"]], ["unrendered_markup"])

        # Mail to owner (no mail_operation) is plain text: **bold** warns
        out_plain, _, _ = self._run_confirm(
            {"texte": "Hello **Daniel**, all good."},
            self._ligne_pf(action="mail", mail_operation=None, canal_type="conversation_mail"),
            canal_type="conversation_mail",
        )
        self.assertEqual([c["code"] for c in out_plain["content_check"]], ["unrendered_markup"])

    def test_propose_message_returns_content_check_and_warns_without_blocking(self):
        for canal_type in ("chat_1a1", "conversation_mail"):
            with self.subTest(canal_type=canal_type):
                msg = {"id": 42, "canal_id": 7, "auteur_nom": "Nadia", "auteur_personne_id": 2,
                       "recu_le": "2026-12-08T10:00:00Z", "corps_texte": "On fait le point ?",
                       "a_pieces": 0, "sujet_id": None, "statut": "a_repondre"}
                canal = {"id": 7, "type": canal_type, "titre": "Nadia", "ref_externe": "chat-nadia", "espace_id": 1}
                mode = {"envoi": "proposition", "marque": "ninja", "regle_mode_id": 1, "explication": []}
                ctx = Contexte(configparser.ConfigParser(), par="assistant")
                ctx.maintenant = lambda: "2026-12-08T10:05:00Z"
                stored = {}

                def fake_inserer(_con, table, valeurs, **_kw):
                    stored[table] = dict(valeurs)
                    return 12

                def fake_un(_con, sql, _params=()):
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
                    stack.enter_context(patch.object(ss, "verifier_ton", return_value=None))
                    stack.enter_context(patch.object(se.services_brief, "a_savoir", return_value=({}, [])))
                    stack.enter_context(patch.object(se.services_brief, "carte", return_value="card"))
                    stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
                    stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
                    stack.enter_context(patch.object(depot, "un", side_effect=fake_un))
                    stack.enter_context(patch.object(depot, "ajouter_etat"))
                    out = se.cmd_proposer(
                        None,
                        {"message": 42, "texte": r"Bonjour {name}\nMerci.", "jugement": "non", "raison": "needs review"},
                        ctx,
                    )

                self.assertEqual({c["code"] for c in out["content_check"]}, {"literal_escape", "unfilled_placeholder"})
                self.assertTrue(any("literal_escape" in w for w in ctx.avertissements))
                self.assertTrue(any("unfilled_placeholder" in w for w in ctx.avertissements))

    def test_propose_person_chat_returns_content_check_without_blocking(self):
        personne = {"id": 2, "nom": "Marc"}
        canal = {"id": 8, "type": "chat_1a1", "titre": "Marc", "ref_externe": "chat-marc", "espace_id": 1}
        mode = {"envoi": "proposition", "marque": "ninja", "regle_mode_id": 1, "explication": []}
        ctx = Contexte(configparser.ConfigParser(), par="assistant")
        ctx.maintenant = lambda: "2026-12-08T10:05:00Z"
        stored = {}

        def fake_inserer(_con, table, valeurs, **_kw):
            stored[table] = dict(valeurs)
            return 15

        with ExitStack() as stack:
            stack.enter_context(patch.object(sch, "cible_proposer", return_value=([personne], canal, {"groupe": False, "canal": canal})))
            stack.enter_context(patch.object(sch, "mode_personnes", return_value=mode))
            stack.enter_context(patch.object(sch, "rendu_resolution", return_value={"etat": "existant"}))
            stack.enter_context(patch.object(sch.services_brief, "a_savoir", return_value=({}, [])))
            stack.enter_context(patch.object(ss, "verifier_ton", return_value=None))
            stack.enter_context(patch.object(depot, "transaction", return_value=MagicMock()))
            stack.enter_context(patch.object(depot, "inserer", side_effect=fake_inserer))
            stack.enter_context(patch.object(se, "_proposition", return_value={"id": 15}))
            out = sch.cmd_proposer(
                None,
                {"personne": ["Marc"], "texte": r"Salut Marc\nOn se voit ?", "jugement": "non", "raison": "first ping"},
                ctx,
            )

        self.assertEqual([c["code"] for c in out["content_check"]], ["literal_escape"])
        self.assertTrue(any("literal_escape" in w for w in ctx.avertissements))


if __name__ == "__main__":
    unittest.main()
