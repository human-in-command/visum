"""Tests purs du pre-flight d'écriture : règles, empreinte, refus à la consommation, alertes, autorisation."""
import unittest

from assistant import services_accueil, services_preflight as sp
from assistant.connecteurs import base
from assistant.connecteurs.m365 import connecteur
from assistant.noyau import preflight as pf
from assistant.erreurs import Refus

T0 = "2026-10-16T10:00:00Z"


def ligne(**kw):
    l = {"id": 3, "action": "message", "canal_id": 7, "destinataires": [{"personne_id": 5, "nom": "Anne"}],
         "message_id": None, "engagement": "non", "etat": "confirme", "expire_le": "2026-10-16T10:20:00Z",
         "texte_sha256": pf.hash_texte("Bonjour"), "envoi_id": None}
    l.update(kw)
    return l


def demande(**kw):
    d = {"action": "message", "canal_id": 7, "texte_sha256": pf.hash_texte("Bonjour"), "destinataires_ids": [5],
         "ignorer_ids": [1], "message_id": 40, "mandat_engagement": False}
    d.update(kw)
    return d


def codes(refus):
    return sorted(r["code"] for r in refus)


class TestHash(unittest.TestCase):
    def test_stable_et_normalise(self):
        self.assertEqual(pf.hash_texte("a\r\nb "), pf.hash_texte("\na\nb"))
        self.assertNotEqual(pf.hash_texte("a"), pf.hash_texte("b"))
        self.assertEqual(len(pf.hash_texte("")), 64)

    def test_reaction_lie_le_sens(self):
        self.assertNotEqual(pf.hash_texte(pf.texte_de_reaction("👍")), pf.hash_texte(pf.texte_de_reaction("👍", True)))


class TestExpiration(unittest.TestCase):
    def test_vingt_minutes(self):
        self.assertEqual(pf.calculer_expiration(T0), "2026-10-16T10:20:00Z")
        self.assertEqual(pf.calculer_expiration(T0, minutes=5), "2026-10-16T10:05:00Z")

    def test_etat_effectif(self):
        l = ligne(etat="confirme")
        self.assertEqual(pf.etat_effectif(l, T0), "confirme")
        self.assertEqual(pf.etat_effectif(l, "2026-10-16T10:20:00Z"), "expire")
        self.assertEqual(pf.etat_effectif(ligne(etat="consomme"), "2030-01-01T00:00:00Z"), "consomme")


class TestDeclaration(unittest.TestCase):
    base = {"canal": "48:notes", "destinataires": ["titulaire"], "sujet": "code", "engagement": "non", "action": "message",
            "sujet_connu": True}

    def test_complete(self):
        self.assertEqual(pf.valider_declaration(self.base), ([], []))

    def test_obligatoires(self):
        e, _ = pf.valider_declaration({"action": "message"})
        self.assertEqual(len(e), 4)   # canal, destinataire, sujet, engagement

    def test_sujet_libre_accepte_mais_signale(self):
        e, w = pf.valider_declaration(dict(self.base, sujet="un truc", sujet_connu=False))
        self.assertEqual(e, [])
        self.assertIn("needs framing", w[0])

    def test_engagement_invalide(self):
        e, _ = pf.valider_declaration(dict(self.base, engagement="peut-etre"))
        self.assertTrue(any("--commitment yes|no" in x for x in e))

    def test_reaction_exige_message(self):
        e, _ = pf.valider_declaration(dict(self.base, action="reaction"))
        self.assertTrue(any("--message" in x for x in e))


class TestConsommation(unittest.TestCase):
    v = staticmethod(pf.verifier_consommation)

    def test_nominal(self):
        self.assertEqual(self.v(ligne(), demande(), T0), [])

    def test_absent(self):
        self.assertEqual(codes(self.v(None, demande(), T0)), ["preflight_absent"])

    def test_non_confirme(self):
        self.assertEqual(codes(self.v(ligne(etat="ouvert", texte_sha256=None), demande(), T0)), ["preflight_non_confirme"])
        self.assertIn("preflight_non_confirme", codes(self.v(ligne(etat="annule"), demande(), T0)))

    def test_expire(self):
        self.assertEqual(codes(self.v(ligne(), demande(), "2026-10-16T10:21:00Z")), ["preflight_expire"])

    def test_deja_utilise(self):
        self.assertIn("preflight_deja_utilise", codes(self.v(ligne(etat="consomme", envoi_id=9), demande(), T0)))

    def test_texte_different(self):
        self.assertEqual(codes(self.v(ligne(), demande(texte_sha256=pf.hash_texte("Bonjour !")), T0)),
                         ["preflight_texte_different"])

    def test_canal_action_differents(self):
        self.assertEqual(codes(self.v(ligne(), demande(canal_id=8), T0)), ["preflight_canal_different"])
        self.assertEqual(codes(self.v(ligne(), demande(action="mail"), T0)), ["preflight_action_differente"])

    def test_destinataires(self):
        self.assertEqual(codes(self.v(ligne(), demande(destinataires_ids=[5, 6]), T0)), ["preflight_destinataires_differents"])
        self.assertEqual(codes(self.v(ligne(), demande(destinataires_ids=[6]), T0)), ["preflight_destinataires_differents"])

    def test_titulaire_ignore_et_non_identifie(self):
        self.assertEqual(self.v(ligne(), demande(destinataires_ids=[5, 1]), T0), [])
        self.assertEqual(self.v(ligne(), demande(destinataires_ids=[]), T0), [])   # non vérifiable : le canal fait foi

    def test_message_different(self):
        self.assertEqual(codes(self.v(ligne(message_id=41), demande(message_id=40), T0)), ["preflight_message_different"])

    def test_engagement_oui_sans_mandat_refuse(self):
        self.assertEqual(codes(self.v(ligne(engagement="oui"), demande(), T0)), ["engagement_sans_mandat"])
        self.assertEqual(self.v(ligne(engagement="oui"), demande(mandat_engagement=True), T0), [])

    def test_plusieurs_refus_ensemble(self):
        r = self.v(ligne(), demande(canal_id=9, texte_sha256="x"), "2026-10-16T11:00:00Z")
        self.assertEqual(codes(r), ["preflight_canal_different", "preflight_expire", "preflight_texte_different"])


class TestEngagement(unittest.TestCase):
    def test_controle(self):
        self.assertEqual(pf.controler_engagement("non", False), [])
        self.assertEqual(pf.controler_engagement("oui", True), [])
        self.assertEqual(pf.controler_engagement("oui", False)[0]["code"], "engagement_sans_mandat")
        self.assertIn("mandat", pf.RAPPEL_ENGAGEMENT)

    def test_engagement_du_mandat_suit_le_mandat_porteur(self):
        from unittest.mock import patch
        from assistant.noyau import depot

        vus = []

        def fake_un(_con, _sql, params):
            vus.append(params[0])
            return {3: {"engagement": 1}, 7: {"engagement": 0}}.get(params[0])

        with patch.object(depot, "un", side_effect=fake_un):
            # Winner is mandate #7 (no commitment), broader matching rule carries mandate #3 (commitment=1)
            mode = {"envoi": "proposition", "mandat_id": 7, "engagement_mandat_id": 3, "engagement_regle_mode_id": 10}
            self.assertTrue(sp.engagement_du_mandat(None, mode))
            self.assertEqual(vus[-1], 3)

            # Winner says `jamais`: refused even if engagement_mandat_id is set
            self.assertFalse(sp.engagement_du_mandat(None, dict(mode, envoi="jamais")))

            # Explicit None does not fall back to winning mandat_id
            self.assertFalse(sp.engagement_du_mandat(None, {"envoi": "proposition", "mandat_id": 3,
                                                            "engagement_mandat_id": None}))

            # Revoked commitment mandate (absent from active query) is refused
            self.assertFalse(sp.engagement_du_mandat(None, {"envoi": "proposition", "mandat_id": 7,
                                                            "engagement_mandat_id": 99}))

            # Legacy mode dict without engagement_mandat_id falls back to mandat_id
            self.assertTrue(sp.engagement_du_mandat(None, {"envoi": "proposition", "mandat_id": 3}))
            self.assertFalse(sp.engagement_du_mandat(None, {"envoi": "proposition", "mandat_id": 7}))


class TestAlertes(unittest.TestCase):
    def al(self, **kw):
        a = dict(mode={"envoi": "proposition"}, sujet=None, sujet_libre=None, personnes=[], dossiers=[], message=None,
                 action="message", canal_type="chat_1a1", destinataires_ecart={}, auto_suspendu=False)
        a.update(kw)
        alertes, q = pf.assembler_alertes(**a)
        return {x["code"]: x for x in alertes}, q

    def test_mode_jamais_bloquant(self):
        a, _ = self.al(mode={"envoi": "jamais"})
        self.assertEqual(a["mode_jamais"]["gravite"], "bloquant")

    def test_sujets_de_perimetre(self):
        a, _ = self.al(sujet={"libelle": "Northwind Logistics", "perimetre": "ne_pas_traiter"})
        self.assertEqual(a["sujet_ne_pas_traiter"]["gravite"], "bloquant")
        a, _ = self.al(sujet={"libelle": "x", "perimetre": "titulaire_seul"})
        self.assertIn("sujet_titulaire_seul", a)

    def test_sujet_libre_a_cadrer(self):
        a, q = self.al(sujet_libre="un truc")
        self.assertIn("sujet_a_cadrer", a)
        self.assertTrue(q)

    def test_confiance_et_style(self):
        a, q = self.al(personnes=[{"nom": "Anne", "est_titulaire": False, "confiance": "a_qualifier",
                                   "style_validation": "non_validee", "faits_non_certains": ["x=y (suppose)"]}])
        for c in ("confiance_a_qualifier", "style_non_valide", "faits_non_certains"):
            self.assertIn(c, a)
        self.assertEqual(len(q), 2)

    def test_titulaire_exclu_des_questions(self):
        a, q = self.al(personnes=[{"nom": "Camille", "est_titulaire": True, "confiance": None, "style_validation": None,
                                   "faits_non_certains": []}])
        self.assertNotIn("confiance_a_qualifier", a)
        self.assertEqual(q, [])

    def test_dossier_ne_jamais_relancer(self):
        a, _ = self.al(dossiers=[{"id": 2, "titre": "CIR", "etat": "ouvert", "ne_jamais_relancer": 1},
                                 {"id": 3, "titre": "vieux", "etat": "clos", "ne_jamais_relancer": 1}])
        self.assertIn("dossier_ne_jamais_relancer", a)
        self.assertIn("#2", a["dossier_ne_jamais_relancer"]["texte"])

    def test_mail_hors_titulaire_et_ecart(self):
        a, _ = self.al(action="mail", personnes=[{"nom": "Anne", "est_titulaire": False, "confiance": "haute",
                                                  "style_validation": "valide", "faits_non_certains": []}],
                       destinataires_ecart={"en_trop": ["Anne"], "manquants": []})
        self.assertEqual(a["mail_hors_titulaire"]["gravite"], "bloquant")
        self.assertEqual(a["destinataires_incoherents"]["gravite"], "bloquant")

    def test_bloquants_en_premier(self):
        alertes, _ = pf.assembler_alertes({"envoi": "jamais"}, None, "libre", [], [], None, "message", "notes", {}, True)
        self.assertEqual(alertes[0]["gravite"], "bloquant")


class TestFaitsDits(unittest.TestCase):
    """Ce que le titulaire a dit d'un destinataire : consignes mot pour mot, autres faits en bref (pur)."""

    def f(self, attribut, valeur, source="dit_titulaire"):
        return {"attribut": attribut, "valeur": valeur, "source": source}

    def test_consigne_reconnue_a_son_attribut_mot_pour_mot(self):
        long = "x " * 200
        r = pf.faits_dits([self.f("consigne", long), self.f("regles_assistant", "R2")])
        self.assertEqual(r["consignes"], [long, "R2"])
        self.assertNotIn("faits_dits", r)

    def test_les_mots_ne_font_pas_la_consigne(self):
        r = pf.faits_dits([self.f("contexte", "jamais sans moi")])
        self.assertNotIn("consignes", r)
        self.assertEqual(r["faits_dits"], ["contexte: jamais sans moi"])

    def test_autres_faits_courts_plafonnes_et_sans_doublon_de_style(self):
        faits = [self.f("contexte", "a" * (pf.MAX_CHARS_FAIT_DIT + 1)), self.f("style_ton", "chaleureux"), self.f("style_tutoiement", "tu"),
                 self.f("fonction", "CTO"), self.f("organisation", "ACME")]
        faits += [self.f("k%d" % i, "v") for i in range(20)]
        r = pf.faits_dits(faits, slug="anne")
        self.assertEqual(len(r["faits_dits"]), pf.MAX_FAITS_DITS + 1)
        self.assertEqual(r["faits_dits"][0], "contexte: " + "a" * (pf.MAX_CHARS_FAIT_DIT - 1) + "…")
        self.assertFalse(any(x.startswith(("style_", "fonction", "organisation")) for x in r["faits_dits"][:-1]))
        self.assertIn("21", r["faits_dits"][-1])
        self.assertIn("person show anne", r["faits_dits"][-1])

    def test_lien_et_entite_restent_visibles(self):
        r = pf.faits_dits([self.f("lien_titulaire", "ami"), self.f("entite", "Nord")])
        self.assertEqual(r["faits_dits"], ["owner_link: ami", "entity: Nord"])

    def test_faits_sous_le_plafond_sans_total(self):
        r = pf.faits_dits([self.f("k%d" % i, "v") for i in range(pf.MAX_FAITS_DITS)])
        self.assertEqual(len(r["faits_dits"]), pf.MAX_FAITS_DITS)

    def test_seulement_dit_par_le_titulaire(self):
        self.assertEqual(pf.faits_dits([self.f("consigne", "x", "suppose"), self.f("contexte", "y", "observe")]), {})

    def test_titulaire_et_rien_a_dire(self):
        self.assertEqual(pf.faits_dits([self.f("consigne", "x")], est_titulaire=True), {})
        self.assertEqual(pf.faits_dits([]), {})
        self.assertEqual(pf.faits_dits([self.f("consigne", "  ")]), {})

    def test_attribut_consigne_connu_en_entree(self):
        from assistant import services_memoire as sm
        self.assertEqual(sm.attribut_interne("instruction"), "consigne")
        self.assertEqual(sm.attribut_interne("assistant_rules"), "regles_assistant")


class TestAudit(unittest.TestCase):
    def test_comparaison(self):
        lignes = ["2026-10-16 09:00:00Z\tteams-chat\tx\tp\t10 car.", "2026-10-10 09:00:00Z\tteams\tx\tp\t3 car.", "bruit"]
        self.assertTrue(pf.comparer_journal_envois(lignes, 1, "2026-10-15T00:00:00Z")["coherent"])
        r = pf.comparer_journal_envois(lignes, 0, "2026-10-15T00:00:00Z")
        self.assertEqual((r["lignes_journal"], r["ecart"], r["coherent"]), (1, 1, False))


class TestAutorisation(unittest.TestCase):
    def conf(self, **kw):
        l = {"id": 1, "action": "message", "etat": "confirme", "expire_le": "2999-01-01T00:00:00Z"}
        l.update(kw)
        return l

    def test_creation_exige_confirme(self):
        self.assertIsNotNone(sp.autorisation_envoi(self.conf(), "c", T0))
        for mauvais in (self.conf(etat="ouvert"), self.conf(etat="consomme"), self.conf(expire_le="2020-01-01T00:00:00Z"), None):
            with self.assertRaises(Refus):
                sp.autorisation_envoi(mauvais, "c", T0)

    def test_connecteur_refuse_sans_autorisation(self):
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_chat("c", "x")
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_mail_titulaire("s", "t")
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.reagir("c", "m", "👍")
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_chat("c", "x", autorisation="oui")

    def test_connecteur_refuse_mauvaise_action_ou_canal(self):
        a = sp.autorisation_envoi(self.conf(action="reaction"), "c", T0)
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_chat("c", "x", autorisation=a)
        b = sp.autorisation_envoi(self.conf(), "c", T0)
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_chat("autre", "x", autorisation=b)

    def test_pas_de_fabrication_directe(self):
        with self.assertRaises(base.ErreurAutorisation):
            base.Autorisation(object(), 1, "message", "c")


class TestMigrationEtAccueil(unittest.TestCase):

    def test_phrase_ligne(self):
        from assistant import i18n
        try:
            i18n.configurer("en")
            t = services_accueil.phrase_ligne({"canal": "Chat de notes", "envoi": "auto", "marque": "marquee"})
            self.assertIn("ALONE", t)
            self.assertIn("Assistant", t)
            self.assertIn("everywhere", services_accueil.phrase_ligne({"envoi": "proposition", "marque": "ninja"}))
            i18n.configurer("fr")
            t = services_accueil.phrase_ligne({"canal": "Chat de notes", "envoi": "auto", "marque": "marquee"})
            self.assertIn("SEUL", t)
            self.assertIn("Assistant", t)
            self.assertIn("partout", services_accueil.phrase_ligne({"envoi": "proposition", "marque": "ninja"}))
        finally:
            i18n.reinitialiser()


if __name__ == "__main__":
    unittest.main()
