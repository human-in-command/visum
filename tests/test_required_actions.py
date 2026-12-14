"""Compact general rules and the trailing `required_actions` block (visum#322): the pure split, `wakeup show` and
`message qualify` against an in-memory migrated database, `--full-rules`, and the empty cases. Offline, synthetic
fixtures only (invented names, `@example.com` addresses, no account, no network)."""
import configparser
import json
import sqlite3
import unittest

from assistant import cli, i18n, services_etat as se
from assistant.cli import Contexte
from assistant.noyau import a_savoir, actions_requises as ar, depot, rule, temps

NOW = "2026-12-10T10:00:00Z"


def setUpModule():
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


def _cles(objet, acc=None):
    acc = set() if acc is None else acc
    if isinstance(objet, dict):
        for cle, valeur in objet.items():
            acc.add(cle)
            _cles(valeur, acc)
    elif isinstance(objet, (list, tuple)):
        for valeur in objet:
            _cles(valeur, acc)
    return acc


# ---------------------------------------------------------------- pure: the split and the block
def regle(rid, moments=("message_received",), cibles=None):
    return {"id": rid, "texte": "Rule %d" % rid, "moments": list(moments), "cibles": cibles or {},
            "source": "deduit", "fin_le": None, "rang": None, "a_trier": False, "retiree_le": None,
            "remplacee_par_id": None, "origine_table": None, "categorie": None}


class TestSeparation(unittest.TestCase):
    def test_general_means_no_target_on_any_axis(self):
        self.assertTrue(rule.est_generale(regle(1)))
        self.assertTrue(rule.est_generale(regle(2, cibles={"personne": []})))
        self.assertFalse(rule.est_generale(regle(3, cibles={"personne": [5]})))
        self.assertFalse(rule.est_generale(regle(4, cibles={"sujet": [9]})))

    def test_separer_keeps_order_and_gives_the_general_ids(self):
        paires = [(regle(1, cibles={"personne": [5]}), "message_received"), (regle(2), "message_received"),
                  (regle(3, cibles={"espace": [1]}), "closing"), (regle(4), "closing")]
        contextuelles, generales = rule.separer_generales(paires)
        self.assertEqual([(r["id"], m) for r, m in contextuelles], [(1, "message_received"), (3, "closing")])
        self.assertEqual(generales, [2, 4])
        self.assertEqual(rule.separer_generales([]), ([], []))

    def test_assembler_orders_omits_and_never_carries_style(self):
        self.assertEqual(ar.CLES, ("to_qualify", "groups_to_decide", "unread_attachments", "topic_to_frame",
                                   "routing_to_qualify"))
        bloc = ar.assembler(routing_to_qualify=["r"], to_qualify=["q"], topic_to_frame=[])
        self.assertEqual(list(bloc), ["to_qualify", "routing_to_qualify"])
        self.assertIsNone(ar.assembler())
        self.assertIsNone(ar.assembler(to_qualify=(), groups_to_decide=(), unread_attachments=(),
                                        topic_to_frame=(), routing_to_qualify=()))
        self.assertNotIn("style_non_valide", _cles(bloc))

    def test_compact_line(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        self.assertIsNone(a_savoir.ligne_regles_generales([]))
        self.assertIsNone(a_savoir.ligne_regles_generales(None))
        ligne = a_savoir.ligne_regles_generales([12, 15])
        self.assertIn("#12, #15", ligne)
        self.assertIn("--full-rules", ligne)

    def test_part_order(self):
        self.assertEqual(a_savoir.PARTIES.index("general_rules_applied"), a_savoir.PARTIES.index("regles") + 1)
        bloc = a_savoir.assembler({"etat": {"x": 1}, "general_rules_applied": "ids", "regles": [{"id": 1}]})
        self.assertEqual(list(bloc), ["regles", "general_rules_applied", "etat"])


# ---------------------------------------------------------------- database fixtures
class BaseDB(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        self.addCleanup(self.con.close)
        depot.migrer(self.con)
        self.espace = depot.inserer(self.con, "espace", {"slug": "espace-test", "nom": "Espace test"})
        self.compte = depot.inserer(self.con, "compte",
                                    {"slug": "compte-test", "espace_id": self.espace, "provider": "demo",
                                     "identifiant": "titulaire@example.com"})
        self.titulaire = self._personne("titulaire", "Titulaire", est_titulaire=1)
        self.nadia = self._personne("nadia", "Nadia Essai")
        self.canal_groupe = self._canal("chat_groupe", "canal-groupe-1", "Groupe test")
        self.canal_1a1 = self._canal("chat_1a1", "canal-1a1-1", "Echange direct")
        self.ctx = Contexte(configparser.ConfigParser(), maintenant=lambda: NOW)

    def _personne(self, slug, nom, **kw):
        return depot.inserer(self.con, "personne", dict({"slug": slug, "nom": nom}, **kw))

    def _canal(self, type_, ref, titre):
        return depot.inserer(self.con, "canal",
                             {"systeme": "demo", "type": type_, "ref_externe": ref, "titre": titre,
                              "compte_id": self.compte, "espace_id": self.espace})

    def _message(self, canal, ref, auteur=None, sujet=None, **kw):
        valeurs = {"canal_id": canal, "ref_message": ref, "auteur_personne_id": auteur or self.nadia,
                   "auteur_nom": "Nadia Essai", "auteur_mail": "nadia@example.com", "emetteur": "autrui",
                   "recu_le": NOW, "corps_texte": "Bonjour, merci de relire.", "statut": "nouveau"}
        valeurs.update(kw)
        if sujet is not None:
            valeurs["sujet_id"] = sujet
        return depot.inserer(self.con, "message", valeurs)

    def _sujet(self, slug="budget-test"):
        return depot.inserer(self.con, "sujet", {"slug": slug, "libelle": "Budget test"})

    def _depot_non_qualifie(self, sujet, nom="repo-exemple"):
        dep = depot.inserer(self.con, "depot", {"nom": nom, "statut_routage": "a_qualifier"})
        depot.inserer(self.con, "sujet_depot",
                      {"sujet_id": sujet, "depot_id": dep, "rang": 1, "source": "observe", "valide_du": NOW})
        return dep

    def _regle(self, texte, moments, personne=None):
        rid = depot.inserer(self.con, "rule",
                            {"texte": texte, "moments": json.dumps(list(moments)), "source": "deduit"})
        if personne is not None:
            depot.inserer(self.con, "rule_target", {"rule_id": rid, "personne_id": personne})
        return rid

    def _reveil(self, messages):
        rid = depot.inserer(self.con, "reveil", {"le": NOW, "agent": "assistant", "motif": "message_entrant"})
        for mid in messages:
            depot.inserer(self.con, "reveil_message", {"reveil_id": rid, "message_id": mid})
        return rid


class TestReveilVoir(BaseDB):
    def _monter(self):
        """One wake-up carrying every signal: an unqualified author, a group to decide, an unread attachment, a
        message without a topic, a topic whose repository is not qualified, one general and one contextual rule."""
        sujet = self._sujet()
        self._depot_non_qualifie(sujet)
        generale = self._regle("Always confirm with the owner first", ("message_received",))
        contextuelle = self._regle("Answer Nadia concisely", ("message_received",), personne=self.nadia)
        sans_sujet = self._message(self.canal_groupe, "ref-msg-1")
        piece = depot.inserer(self.con, "piece", {"message_id": sans_sujet, "nom": "doc.pdf", "genre": "fichier"})
        avec_sujet = self._message(self.canal_groupe, "ref-msg-2", sujet=sujet)
        reveil = self._reveil([sans_sujet, avec_sujet])
        return reveil, generale, contextuelle, sans_sujet, piece, sujet

    def test_compact_general_rules_trace_and_trailing_block(self):
        reveil, generale, contextuelle, sans_sujet, piece, sujet = self._monter()
        sortie = se.reveil_voir(self.con, {"numero": reveil}, self.ctx)
        self.assertEqual(list(sortie)[-1], "required_actions")
        actions = sortie["required_actions"]
        self.assertEqual(list(actions), list(ar.CLES))
        self.assertEqual(actions["to_qualify"][0]["slug"], "nadia")
        self.assertTrue(any("person trust" in c for c in actions["to_qualify"][0]["commandes_suivantes"]))
        self.assertTrue(any("person fact" in c for c in actions["to_qualify"][0]["commandes_suivantes"]))
        self.assertTrue(actions["groups_to_decide"])
        self.assertEqual(actions["unread_attachments"][0]["pieces"], [piece])
        self.assertEqual(actions["topic_to_frame"][0]["message_id"], sans_sujet)
        self.assertIn("budget-test", actions["topic_to_frame"][0]["sujets"])
        self.assertEqual(actions["routing_to_qualify"][0]["slug"], "budget-test")
        self.assertTrue(actions["routing_to_qualify"][0]["manque"])
        self.assertIn("repo qualify", actions["routing_to_qualify"][0]["commande"])
        self.assertNotIn("style_non_valide", _cles(sortie))
        bloc = sortie["a_savoir"][0]
        self.assertEqual([r["id"] for r in bloc["regles"]], [contextuelle])
        self.assertIn("#%d" % generale, bloc["general_rules_applied"])
        self.assertLess(list(bloc).index("regles"), list(bloc).index("general_rules_applied"))
        montrees = {x["rule_id"] for x in depot.tous(self.con, "SELECT rule_id FROM rule_shown")}
        self.assertEqual(montrees, {generale, contextuelle})

    def test_full_rules_expands_everything(self):
        reveil, generale, contextuelle, *_ = self._monter()
        sortie = se.reveil_voir(self.con, {"numero": reveil, "full_rules": True}, self.ctx)
        bloc = sortie["a_savoir"][0]
        self.assertEqual({r["id"] for r in bloc["regles"]}, {generale, contextuelle})
        self.assertNotIn("general_rules_applied", bloc)
        self.assertEqual(list(sortie)[-1], "required_actions")

    def test_nothing_to_do_no_block_no_compact_line(self):
        depot.inserer(self.con, "confiance",
                      {"personne_id": self.nadia, "niveau": "moyenne", "valide_du": NOW})
        depot.inserer(self.con, "fait_personne",
                      {"personne_id": self.nadia, "attribut": "fonction", "valeur": "Comptable",
                       "source": "dit_titulaire", "valide_du": NOW})
        sujet = self._sujet()
        mid = self._message(self.canal_1a1, "ref-msg-calm", sujet=sujet)
        sortie = se.reveil_voir(self.con, {"numero": self._reveil([mid])}, self.ctx)
        self.assertNotIn("required_actions", sortie)
        self.assertNotIn("style_non_valide", _cles(sortie))
        for bloc in sortie.get("a_savoir") or ():
            self.assertNotIn("general_rules_applied", bloc)
            self.assertNotIn("regles", bloc)


class TestMessageQualifier(BaseDB):
    def test_topic_set_clears_topic_to_frame_and_surfaces_routing(self):
        sujet = self._sujet()
        self._depot_non_qualifie(sujet)
        mid = self._message(self.canal_1a1, "ref-msg-qualif")
        avant = se._actions_requises(self.con, [depot.un(self.con, "SELECT * FROM message WHERE id=?", (mid,))],
                                     se._canaux(self.con))
        self.assertIn("topic_to_frame", avant)
        self.assertNotIn("routing_to_qualify", avant or {})
        sortie = se.message_qualifier(self.con, {"id": mid, "sujet": "budget-test"}, self.ctx)
        self.assertEqual(sortie["sujet_id"], sujet)
        self.assertEqual(list(sortie)[-1], "required_actions")
        actions = sortie["required_actions"]
        self.assertNotIn("topic_to_frame", actions)
        self.assertEqual(actions["routing_to_qualify"][0]["slug"], "budget-test")
        self.assertNotIn("style_non_valide", _cles(sortie))

    def test_ignored_status_needs_no_topic(self):
        mid = self._message(self.canal_1a1, "ref-msg-ignore")
        sortie = se.message_qualifier(self.con, {"id": mid, "statut": "ignore"}, self.ctx)
        self.assertEqual(sortie["statut"], "ignore")
        self.assertNotIn("topic_to_frame", sortie.get("required_actions") or {})

    def test_full_rules_flag_reaches_qualify(self):
        generale = self._regle("Always confirm with the owner first", ("closing",))
        mid = self._message(self.canal_1a1, "ref-msg-full")
        compact = se.message_qualifier(self.con, {"id": mid, "statut": "clos"}, self.ctx)
        self.assertIn("#%d" % generale, compact["general_rules_applied"])
        self.assertNotIn(generale, [r["id"] for r in compact.get("regles") or ()])
        plein = se.message_qualifier(self.con, {"id": mid, "statut": "clos", "full_rules": True}, self.ctx)
        self.assertIn(generale, [r["id"] for r in plein.get("regles") or ()])
        self.assertNotIn("general_rules_applied", plein)


class TestSurface(unittest.TestCase):
    def test_full_rules_parses_on_both_commands(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        self.assertTrue(parseur.parse_args(["wakeup", "show", "3", "--full-rules"]).full_rules)
        self.assertTrue(parseur.parse_args(["message", "qualify", "3", "--full-rules"]).full_rules)
        self.assertFalse(parseur.parse_args(["wakeup", "show", "3"]).full_rules)
        self.assertFalse(parseur.parse_args(["message", "qualify", "3"]).full_rules)
        self.assertEqual(int(parseur.parse_args(["wakeup", "show", "3", "--full-rules"]).numero), 3)


if __name__ == "__main__":
    unittest.main()
