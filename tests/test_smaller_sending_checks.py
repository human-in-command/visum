"""Pure unit tests for the smaller sending checks (visum#138): `--file`, `mandate set` without `--send`, the re-check of an
automatic reaction, an image missing from the approved text. No database, no network."""
import os
import tempfile
import unittest
from unittest.mock import patch

from assistant import services_envoi as se, services_mail as sm, services_preflight as sp, services_reaction as sre
from assistant import services_regles as sr
from assistant.erreurs import ErreurUsage, Refus


class TestFile(unittest.TestCase):
    def setUp(self):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        self.home = os.path.realpath(d.name)
        p = patch.object(os.path, "expanduser", side_effect=lambda x: self.home if x == "~" else x)
        p.start()
        self.addCleanup(p.stop)

    def _ecrire(self, chemin, octets):
        absolu = os.path.join(self.home, chemin)
        os.makedirs(os.path.dirname(absolu), exist_ok=True)
        with open(absolu, "wb") as f:
            f.write(octets)
        return absolu

    def test_an_ordinary_file_is_read(self):
        f = self._ecrire("draft.txt", "Très bien.\r\nÀ demain.\n".encode())
        self.assertEqual(se._texte_arg({"fichier": f}), "Très bien.\nÀ demain.")
        self.assertEqual(sp._texte({"fichier": f}), "Très bien.\nÀ demain.\n")

    def test_the_attachment_path_rules_apply(self):
        interdits = [self._ecrire(os.path.join(".ssh", "note.txt"), b"x")]
        if hasattr(os, "symlink") and os.name != "nt":
            lien = os.path.join(self.home, "link.txt")
            os.symlink(self._ecrire("real.txt", b"x"), lien)
            interdits.append(lien)
        for f in interdits:
            for lire in (se._texte_arg, sp._texte):
                with self.assertRaises(Refus) as cm:
                    lire({"fichier": f})
                self.assertEqual(cm.exception.refus[0]["code"], "piece_interdite", f)

    def test_missing_or_not_utf8_is_a_usage_error(self):
        for f in (os.path.join(self.home, "nothing.txt"), self._ecrire("latin.txt", b"\xe9t\xe9")):
            for lire in (se._texte_arg, sp._texte):
                with self.assertRaises(ErreurUsage):
                    lire({"fichier": f})


class TestMandateSet(unittest.TestCase):
    def test_a_scope_or_a_mark_without_send_is_refused(self):
        for k in ("canal", "canal_type", "personne", "groupe", "sujet", "marque", "texte_marque"):
            for extra in ({}, {"ligne": ["canal=1;envoi=auto"]}):
                with self.assertRaises(ErreurUsage, msg=k):
                    sr.controler_options_mandat(dict({k: "x"}, **extra))

    def test_names_the_option(self):
        with self.assertRaises(ErreurUsage) as cm:
            sr.controler_options_mandat({"canal_type": "chat_1a1"})
        self.assertIn("--channel-type", str(cm.exception))

    def test_accepted(self):
        sr.controler_options_mandat({"canal": "1", "envoi": "auto"})
        sr.controler_options_mandat({"ligne": ["canal=1;envoi=auto"]})


class TestReaction(unittest.TestCase):
    MESSAGE = {"id": 5, "recu_le": "2026-12-10T08:00:00Z", "ref_message": "m"}
    CANAL = {"id": 1, "type": "chat_1a1", "ref_externe": "c", "systeme": "m365", "titre": "Nadia"}

    def _reponse_a(self, envoi="auto", suspendu="0", parole=None):
        with patch.object(sre.registre, "capacite", return_value=lambda r: r), \
             patch.object(se, "_connecteur"), patch.object(se, "_message", return_value=(self.MESSAGE, self.CANAL)), \
             patch.object(se, "_mode", return_value={"envoi": envoi, "mandat_id": None, "explication": []}), \
             patch.object(se, "_garde", return_value=([], [])), \
             patch.object(se, "membres_du_chat", return_value=([], [])), \
             patch.object(sre.depot, "reglage", return_value=suspendu), \
             patch.object(sre.depot, "un", return_value=None), patch.object(sre.depot, "tous", return_value=[]), \
             patch.object(sre.paroles, "verification", return_value="none"), \
             patch.object(sre.paroles, "exiger_ligne", return_value=parole), \
             patch.object(sre.regles, "controler_reaction", return_value=[]), \
             patch.object(sre, "controles_locaux_reaction", return_value=[]), \
             patch.object(sre.sr, "interlocuteurs", return_value=[]), \
             patch.object(sp, "engagement_du_mandat", return_value=False), \
             patch.object(sp, "verifier", return_value=({"id": 1, "cree_le": "2026-12-10T08:05:00Z"}, [])), \
             patch.object(sre.pfl, "etat_effectif", return_value="confirme"), \
             patch.object(sp, "controle_bouge", return_value={"refus": [], "nouveaux": []}) as bouge:
            ctx = type("Ctx", (), {"conf": None, "par": "assistant", "maintenant": lambda s: "2026-12-10T08:06:00Z"})()
            sre.cmd_reagir(None, {"message": 5, "reaction": "like", "preflight": "PF-1", "simuler": True,
                                  "parole": "notes 1" if parole else None}, ctx)
        return bouge.call_args.kwargs["reponse_a"]

    def test_an_automatic_reaction_checks_what_the_owner_wrote_after_the_message(self):
        self.assertEqual(self._reponse_a(), self.MESSAGE["recu_le"])

    def test_not_otherwise(self):
        self.assertIsNone(self._reponse_a(envoi="proposition"))
        self.assertIsNone(self._reponse_a(suspendu="1"))
        self.assertIsNone(self._reponse_a(parole={"id": 3}))


class TestImages(unittest.TestCase):
    def test_an_image_the_approved_text_does_not_cite_never_leaves(self):
        prop = {"id": 7, "message_id": 5, "texte": "Approved text.", "etat": "decidee"}
        with patch.object(se, "_connecteur"), patch.object(se, "_proposition", return_value=prop), \
             patch.object(se, "_message", return_value=({"id": 5}, {"id": 1, "type": "chat_1a1"})), \
             patch.object(se.depot, "un", return_value=None), patch.object(sm, "inspecter_images") as lues:
            with self.assertRaises(ErreurUsage) as cm:
                se.cmd_envoyer(None, {"proposition": 7, "inline": ["chart.png=/tmp/chart.png"]}, None)
        self.assertEqual(cm.exception.code_erreur, "image_refusee")
        lues.assert_not_called()


if __name__ == "__main__":
    unittest.main()
