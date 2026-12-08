"""Pure unit tests for the stored source classification (visum#27, visum#90): the connector parsers, the value written
at collection, its use in triage, and the read-only backfill `message refetch-source-class` (account selection,
message selection, loop, and per-account grouping). No database, no server, no network: the provider calls are doubles."""
import configparser
import types
import unittest
from unittest import mock

from assistant import cli, collecte, services_mail as sm, sortie
from assistant.connecteurs.gmail import analyse as ga, connecteur as gc
from assistant.connecteurs.m365 import analyse as ma, connecteur as mc
from assistant.erreurs import ErreurUsage
from assistant.noyau import triage

NADIA, KOFI = 11, 13        # invented people; Nadia is known, Kofi is not


class TestGmail(unittest.TestCase):
    def test_category_tab_other_than_primary_is_other(self):
        for libelle in ("CATEGORY_PROMOTIONS", "CATEGORY_SOCIAL", "CATEGORY_UPDATES", "CATEGORY_FORUMS"):
            self.assertEqual(ga.classe_source(["INBOX", libelle]), "other", libelle)

    def test_otherwise_primary(self):
        self.assertEqual(ga.classe_source(["INBOX", "CATEGORY_PERSONAL"]), "primary")
        self.assertEqual(ga.classe_source(["SENT"]), "primary")
        self.assertEqual(ga.classe_source([]), "primary")
        self.assertEqual(ga.classe_source(None), "primary")

    def test_refetch_reads_labels_only(self):
        with mock.patch.object(gc.api, "obtenir", return_value={"id": "g1", "labelIds": ["CATEGORY_SOCIAL"]}) as o:
            self.assertEqual(gc.lire_classe_source("g1"), "other")
        self.assertEqual(o.call_args.kwargs.get("format"), "minimal")


class TestMicrosoft365(unittest.TestCase):
    def test_inference_classification(self):
        self.assertEqual(ma.classe_source("other"), "other")
        self.assertEqual(ma.classe_source("focused"), "primary")
        self.assertEqual(ma.classe_source("Focused"), "primary")
        self.assertIsNone(ma.classe_source(None))
        self.assertIsNone(ma.classe_source("unknown"))

    def test_parsed_mail_carries_it(self):
        raw = {"id": "1", "receivedDateTime": "2026-12-08T10:00:00Z", "from": {"emailAddress": {"address": "a@b.fr"}},
               "inferenceClassification": "other"}
        moi = {"adresses": ["daniel@x.fr"], "compte_id": None, "mail": "daniel@x.fr"}
        self.assertEqual(ma.analyser_mail(raw, moi)["classe_source"], "other")
        raw["inferenceClassification"] = "focused"
        self.assertEqual(ma.analyser_mail(raw, moi)["classe_source"], "primary")

    def test_refetch_selects_the_field_only(self):
        with mock.patch.object(mc.graph, "obtenir", return_value={"inferenceClassification": "other"}) as o:
            self.assertEqual(mc.lire_classe_source("AAMk1"), "other")
        self.assertIn("$select=inferenceClassification", o.call_args.args[0])


class TestCollecte(unittest.TestCase):
    def test_only_known_values_are_stored(self):
        self.assertEqual(collecte.classe_source_stockee("other"), "other")
        self.assertEqual(collecte.classe_source_stockee("primary"), "primary")
        for v in (None, "", "focused", "Other"):
            self.assertIsNone(collecte.classe_source_stockee(v), v)


def _m(auteur):
    return {"id": 1, "recu_le": "2026-12-08T10:00:00Z", "cree_le": "2026-12-08T10:00:00Z", "statut": "nouveau",
            "statut_par": "code", "statut_raison": "collecte", "statut_le": "2026-12-08T10:00:00Z",
            "emetteur": "autrui", "de_titulaire": 0, "auteur_personne_id": auteur, "auteur_nom": "Nadia",
            "auteur_mail": "nadia@example.com", "auteur_nature": "humain", "urgence": "aucune", "dossier_id": None,
            "dossier_etat": None, "role_titulaire": "to", "canal_id": 10}


def _etat(auteur, classe, urgence="aucune"):
    m = dict(_m(auteur), urgence=urgence)
    return triage.processing_state(m, (), {"canal_type": "conversation_mail", "connus": {NADIA},
                                           "titulaire_participe": True, "phrases": (), "niveau": None,
                                           "classe_source": classe})


class TestTriage(unittest.TestCase):
    def test_other_from_unknown_sender_is_informational(self):
        self.assertEqual((_etat(KOFI, "other")["state"], _etat(KOFI, "other")["cause"]), ("informational", "promotion"))

    def test_other_from_known_sender_is_never_hidden(self):
        self.assertEqual(_etat(NADIA, "other")["state"], "to_handle")

    def test_primary_or_null_changes_nothing(self):
        self.assertEqual(_etat(KOFI, "primary")["cause"], "first_contact")
        self.assertEqual(_etat(KOFI, None)["cause"], "first_contact")

    def test_urgency_wins(self):
        self.assertEqual(_etat(KOFI, "other", urgence="immediate")["state"], "to_handle")


def _ligne(i, recu_le, classe=None, ref="ref"):
    return {"id": i, "ref_message": ref and "%s%d" % (ref, i), "recu_le": recu_le, "source_class": classe}


class TestSelection(unittest.TestCase):
    def test_only_null_rows_with_a_source_id_most_recent_first(self):
        lignes = [_ligne(1, "2026-10-01T08:00:00Z"), _ligne(2, "2026-11-01T08:00:00Z", classe="other"),
                  _ligne(3, "2026-12-01T08:00:00Z"), _ligne(4, "2026-12-02T08:00:00Z", ref=None)]
        self.assertEqual([x["id"] for x in sm.selection_classe_a_relire(lignes)], [3, 1])

    def test_since_and_limit(self):
        lignes = [_ligne(i, "2026-%02d-01T08:00:00Z" % (8 + i)) for i in range(1, 5)]
        self.assertEqual([x["id"] for x in sm.selection_classe_a_relire(lignes, "2026-10-01T00:00:00Z")], [4, 3, 2])
        self.assertEqual([x["id"] for x in sm.selection_classe_a_relire(lignes, limite=2)], [4, 3])


class ErreurFausse(Exception):
    def __init__(self, statut, perime=False, retry_after=None):
        super().__init__(statut)
        self.statut, self.perime, self.retry_after = statut, perime, retry_after


def _parcourir(choisis, reponses):
    lots, pauses = [], []

    def lire(ref):
        r = reponses[ref].pop(0)
        if isinstance(r, Exception):
            raise r
        return r

    bilan = sm.parcourir_classes(choisis, lire, lambda e: getattr(e, "perime", False), lots.append, pauses.append)
    return bilan, [x for lot in lots for x in lot], pauses


class TestParcours(unittest.TestCase):
    def test_counts_writes_and_skips(self):
        choisis = [_ligne(i, "2026-12-0%dT08:00:00Z" % i) for i in range(1, 6)]
        bilan, ecrits, pauses = _parcourir(choisis, {
            "ref1": ["other"], "ref2": ["primary"], "ref3": [None], "ref4": [ErreurFausse(404, perime=True)],
            "ref5": [ErreurFausse(500)]})
        self.assertEqual(ecrits, [("other", 1), ("primary", 2)])
        self.assertEqual((bilan["remplis"], bilan["par_classe"], bilan["sans_classe"]),
                         (2, {"primary": 1, "other": 1}, 1))
        self.assertEqual((bilan["introuvables"], bilan["ids_introuvables"], bilan["erreurs"], bilan["reste"]),
                         (1, [4], 1, 0))
        self.assertEqual(len(pauses), 4)       # one pause between two reads

    def test_a_second_429_stops_the_pass(self):
        choisis = [_ligne(1, "2026-12-01T08:00:00Z"), _ligne(2, "2026-12-02T08:00:00Z")]
        bilan, ecrits, _ = _parcourir(choisis, {"ref1": [ErreurFausse(429, retry_after=1), ErreurFausse(429)],
                                                "ref2": ["other"]})
        self.assertEqual((bilan["arret"], bilan["remplis"], bilan["reste"], ecrits), ("limite_429", 0, 2, []))

    def test_output_holds_no_message_text(self):
        bilan, _, _ = _parcourir([_ligne(1, "2026-12-01T08:00:00Z")], {"ref1": ["other"]})
        self.assertEqual(set(bilan), {"remplis", "par_classe", "sans_classe", "introuvables", "ids_introuvables",
                                      "erreurs", "echecs", "arret", "reste"})


def _conf_ini(texte):
    conf = configparser.ConfigParser()
    conf.read_string(texte)
    return conf


def _faux_connecteur(nom, avec_classe=True):
    attrs = {"NOM": nom}
    if avec_classe:
        attrs["lire_classe_source"] = lambda ref: "primary"
    return types.SimpleNamespace(**attrs)


class TestComptes(unittest.TestCase):
    INI_MULTI = """
[espace.travail]
categorie = pro

[espace.perso]
categorie = perso

[compte.pro]
espace = travail
provider = m365
identifiant = nadia@example.com

[compte.perso]
espace = perso
provider = gmail
identifiant = nadia.perso@example.com

[compte.archive]
espace = perso
provider = imap

[compte.inactif]
espace = perso
provider = gmail
actif = 0
"""

    def _charger(self, nom):
        return _faux_connecteur(nom, avec_classe=nom in ("m365", "gmail"))

    def test_default_covers_all_supported_accounts_and_lists_skipped(self):
        retenus, sautes = sm.selection_comptes_classe(_conf_ini(self.INI_MULTI), charger_connecteur=self._charger)
        self.assertEqual([(c["slug"], c["provider"]) for c, _ in retenus], [("pro", "m365"), ("perso", "gmail")])
        self.assertEqual(len(sautes), 1)
        self.assertEqual((sautes[0]["compte"], sautes[0]["connecteur"]), ("archive", "imap"))
        self.assertTrue(sautes[0]["raison"])

    def test_account_option_restricts_to_one_account(self):
        retenus, sautes = sm.selection_comptes_classe(_conf_ini(self.INI_MULTI), compte="perso",
                                                      charger_connecteur=self._charger)
        self.assertEqual([(c["slug"], c["provider"]) for c, _ in retenus], [("perso", "gmail")])
        self.assertEqual(sautes, [])

    def test_account_option_on_unsupported_connector_lists_it_as_skipped(self):
        retenus, sautes = sm.selection_comptes_classe(_conf_ini(self.INI_MULTI), compte="archive",
                                                      charger_connecteur=self._charger)
        self.assertEqual(retenus, [])
        self.assertEqual([(s["compte"], s["connecteur"]) for s in sautes], [("archive", "imap")])

    def test_unknown_account_is_refused_as_not_found(self):
        with self.assertRaises(ErreurUsage) as cm:
            sm.selection_comptes_classe(_conf_ini(self.INI_MULTI), compte="inexistant",
                                        charger_connecteur=self._charger)
        self.assertEqual(cm.exception.code_erreur, "introuvable")

    def test_legacy_multi_connector_config_covers_each_provider(self):
        conf = _conf_ini("[connecteurs]\nactifs = m365, gmail, imap\n")
        retenus, sautes = sm.selection_comptes_classe(conf, charger_connecteur=self._charger)
        self.assertEqual([c["slug"] for c, _ in retenus], ["m365", "gmail"])
        self.assertEqual([s["compte"] for s in sautes], ["imap"])

    def test_cli_accepts_account_option(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        ns = parseur.parse_args(["message", "refetch-source-class", "--account", "perso", "--limit", "10"])
        self.assertEqual((ns.compte, ns.limite), ("perso", 10))


class TestAgregation(unittest.TestCase):
    def test_groups_counts_per_account_and_translates_to_english(self):
        b1, _, _ = _parcourir([_ligne(1, "2026-12-01T08:00:00Z"), _ligne(2, "2026-12-02T08:00:00Z")],
                              {"ref1": ["other"], "ref2": [None]})
        b2, _, _ = _parcourir([_ligne(3, "2026-12-03T08:00:00Z")], {"ref3": ["primary"]})
        par_compte = [
            {"compte": "pro", "connecteur": "m365", "selectionnes": 2, **b1},
            {"compte": "perso", "connecteur": "gmail", "selectionnes": 1, **b2},
        ]
        sautes = [{"compte": "archive", "connecteur": "imap", "raison": "unsupported"}]
        synthese = sm.agreger_bilans_classe(par_compte, sautes)
        self.assertEqual((synthese["selectionnes"], synthese["remplis"], synthese["sans_classe"]), (3, 2, 1))
        self.assertEqual(synthese["par_classe"], {"primary": 1, "other": 1})
        self.assertEqual([c["compte"] for c in synthese["par_compte"]], ["pro", "perso"])
        self.assertEqual(synthese["skipped"], sautes)

        rendu = sortie.traduire(synthese)
        self.assertEqual(rendu["selected"], 3)
        self.assertEqual(rendu["filled"], 2)
        self.assertEqual(rendu["by_class"], {"primary": 1, "other": 1})
        self.assertEqual([(c["account"], c["connector"], c["filled"]) for c in rendu["by_account"]],
                         [("pro", "m365", 1), ("perso", "gmail", 1)])
        self.assertEqual(rendu["skipped"], [{"account": "archive", "connector": "imap", "reason": "unsupported"}])


if __name__ == "__main__":
    unittest.main()
