"""People known by stable identifiers (visum#144): attribution, suggestions, links made by name alone, chat members,
guards written with a name, accounts of the identities. Pure: no database, no network."""
import unittest

from assistant import collecte, i18n
from assistant.noyau import chat, fusion, identites as idn, membres, noms, regles, schema


def _personne(i, nom, nature="humain", confiance="a_qualifier"):
    return {"id": i, "slug": "p%d" % i, "nom": nom, "nature": nature, "est_titulaire": 0, "confiance": confiance}


class TestRattachement(unittest.TestCase):
    d = staticmethod(collecte.decider_rattachement)

    def test_identifiant_connu(self):
        self.assertEqual(self.d([("mail", "anne@exemple.fr", 5)]), ("identite", 5, []))

    def test_identifiant_inconnu_rejoint_celui_qui_est_connu(self):
        """The source gives both for one account: the known one identifies, the other is added."""
        self.assertEqual(self.d([("compte_id", "c1", None), ("mail", "anne@exemple.fr", 5)]),
                         ("identite", 5, [("compte_id", "c1")]))

    def test_deux_personnes_ne_se_melangent_pas(self):
        self.assertEqual(self.d([("compte_id", "c1", 7), ("mail", "anne@exemple.fr", 5)]), ("identite", 7, []))

    def test_aucun_identifiant_connu_personne_distincte(self):
        self.assertEqual(self.d([("compte_id", "c1", None)]), ("creer", None, [("compte_id", "c1")]))

    def test_sans_identifiant_personne(self):
        self.assertEqual(self.d([]), ("inconnu", None, []))

    def test_identifiants(self):
        self.assertEqual(collecte._identifiants(" Anne@Exemple.fr", "c1"), [("compte_id", "c1"), ("mail", "anne@exemple.fr")])
        self.assertEqual(collecte._identifiants(None, None, "app-1"), [("application_id", "app-1")])
        self.assertEqual(collecte._identifiants("", None), [])


class TestSuggestions(unittest.TestCase):
    def _raisons(self, personnes, **options):
        return {(c["a"]["id"], c["b"]["id"]): fusion.raisons_suggestion(c)
                for c in fusion.candidats_doublons(personnes, options.pop("alias", []), options.pop("identites", []), **options)}

    def test_meme_nom(self):
        p = [_personne(1, "Anne Orsel"), _personne(2, "anne orsel")]
        self.assertEqual(self._raisons(p), {(1, 2): ["nom_identique"]})

    def test_natures_differentes_pas_de_suggestion(self):
        p = [_personne(1, "Anne Orsel"), _personne(2, "Anne Orsel", nature="machine")]
        self.assertEqual(self._raisons(p), {(1, 2): []})

    def test_paire_ecartee_ne_revient_pas(self):
        p = [_personne(1, "Anne Orsel"), _personne(2, "Anne Orsel")]
        self.assertEqual(self._raisons(p, distinctes={frozenset((1, 2))}), {})

    def test_paire_ecartee_suit_les_fusions(self):
        self.assertEqual(fusion.distinctes_finales([(1, 2)], {2: 9, 9: 12}), {frozenset((1, 12))})
        self.assertEqual(fusion.distinctes_finales([(1, 2)], {2: 1}), set())
        self.assertEqual(fusion.personne_finale(1, {1: 2, 2: 1}), 1)          # a loop never hangs

    def test_membre_commun(self):
        identites = [{"personne_id": 1, "type": "mail", "valeur": "Anne@exemple.fr"},
                     {"personne_id": 2, "type": "compte_id", "valeur": "c2"}]
        communs = fusion.membres_communs([{"mail": "anne@exemple.fr", "ref_compte": "C2"}], identites)
        self.assertEqual(communs, {frozenset((1, 2))})
        p = [_personne(1, "Anne Orsel"), _personne(2, "Anne O.")]
        self.assertEqual(self._raisons(p, communs=communs), {(1, 2): ["membre_commun"]})

    def test_ordre_de_fusion(self):
        neuve, qualifiee = _personne(1, "A"), _personne(2, "A", confiance="confiance")
        self.assertEqual([p["id"] for p in fusion.ordre_fusion(neuve, qualifiee)], [2, 1])
        self.assertEqual([p["id"] for p in fusion.ordre_fusion(_personne(4, "A"), _personne(3, "A"))], [3, 4])

    def test_colonnes_couvertes(self):
        for colonne in ("personne_distincte.personne_a_id", "personne_distincte.personne_b_id"):
            self.assertIn(colonne, fusion.IGNOREES)


class TestRattacheesParLeNom(unittest.TestCase):
    IDENTITES = [{"id": 10, "personne_id": 1, "type": "compte_id", "cree_le": "2026-10-16T08:00:01Z"},
                 {"id": 11, "personne_id": 1, "type": "mail", "cree_le": "2026-10-16T08:00:01Z"},
                 {"id": 12, "personne_id": 1, "type": "compte_id", "cree_le": "2026-11-16T08:00:00Z"},
                 {"id": 13, "personne_id": 2, "type": "compte_id", "cree_le": "2026-10-16T08:00:00Z"}]

    def _ids(self, apres, ligne_id=1, fusions=None):
        journal = [{"ligne_id": ligne_id, "apres": apres, "le": "2026-10-16T08:00:00Z"}]
        return idn.rattachees_par_le_nom(journal, self.IDENTITES, fusions or {})

    def test_type_personne_et_instant(self):
        self.assertEqual(self._ids("graph:compte_id"), {10})
        self.assertEqual(self._ids("graph:mail"), {11})
        self.assertEqual(self._ids("graph:aad_id"), {10})               # older name of the type
        self.assertEqual(self._ids("graph:mail", ligne_id=2), set())

    def test_a_travers_une_fusion(self):
        self.assertEqual(self._ids("graph:mail", ligne_id=7, fusions={7: 1}), {11})


class TestMembres(unittest.TestCase):
    LIGNES = [{"id": 1, "mail": "anne@exemple.fr", "nom": "Anne Orsel", "ref_compte": None},
              {"id": 2, "mail": None, "nom": "Paul Durand", "ref_compte": "c2"},
              {"id": 3, "mail": None, "nom": "Lea Roche", "ref_compte": None}]

    def _id(self, **membre):
        ligne = membres.ligne_du_membre(self.LIGNES, membre)
        return ligne and ligne["id"]

    def test_par_adresse_puis_compte(self):
        self.assertEqual(self._id(mail="Anne@Exemple.fr", compte_id="c1"), 1)
        self.assertEqual(self._id(nom="Paul D.", compte_id="c2"), 2)

    def test_homonyme_d_un_autre_compte(self):
        self.assertIsNone(self._id(nom="Paul Durand", compte_id="c9"))

    def test_nom_seul_entre_membres_sans_adresse(self):
        self.assertEqual(self._id(nom="lea roche", compte_id="c3"), 3)
        self.assertIsNone(self._id(nom="Lea Roche", mail="lea@exemple.fr", compte_id="c3"))

    def test_chat_avec_un_membre_inconnu_n_est_pas_choisi(self):
        canal = {"id": 4, "type": "chat_1a1", "ref_externe": "19:x", "membres": [7], "dernier": None}
        self.assertEqual(chat.choisir_chat_existant([canal], 7, {1})["canal_id"], 4)
        self.assertIsNone(chat.choisir_chat_existant([dict(canal, membres=[7, 0])], 7, {1})["canal_id"])


class TestGardesParNom(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    GARDE = ["anne@exemple.fr", "Paul Durand (sans adresse)"]
    PAUL, HOMONYME = {"nom": "Paul Durand", "mail": None, "compte_id": "c2"}, {"nom": "Paul Durand", "mail": None, "compte_id": "c9"}

    def test_etiquette(self):
        self.assertEqual(membres.etiquette({"nom": "A", "mail": "a@x.fr", "compte_id": "c"}), "a@x.fr")
        self.assertEqual(membres.etiquette(self.PAUL), "Paul Durand (sans adresse) [c2]")
        self.assertEqual(membres.etiquette({"nom": None}), "? (sans adresse)")

    def test_adresse_non_sure(self):
        autre = {"nom": "A", "mail": "a@x.fr", "compte_id": "c", "mail_certain": False}
        self.assertIsNone(membres.adresse_sure(autre))
        self.assertEqual(membres.etiquette(autre), "a@x.fr (unverified address) [c]")

    def test_refus_clair(self):
        autre = membres.etiquette({"nom": "A", "mail": "a@x.fr", "compte_id": "c", "mail_certain": False})
        demande = {"membres_vus": ["moi@x.fr", autre], "membres_attendus": ["moi@x.fr", "a@x.fr"]}
        refus = regles._refus_membres(demande, "canal_groupe")
        self.assertEqual([r["code"] for r in refus], ["membre_inattendu"])
        self.assertIn("another organization", refus[0]["raison"])
        demande["membres_attendus"] = ["moi@x.fr", autre]            # the whole entry: the account id identifies
        self.assertEqual(regles._refus_membres(demande, "canal_groupe"), [])

    def test_nouveau_chat(self):
        moi = {"compte_id": "c0", "adresses": ["moi@x.fr"], "mail": "moi@x.fr"}
        relus = [{"nom": "Moi", "mail": "moi@x.fr", "compte_id": "c0"},
                 {"nom": "A", "mail": "a@x.fr", "compte_id": "c", "mail_certain": False}]
        self.assertTrue(chat.ecart_membres(relus, moi, {"compte_id": None, "mail": "a@x.fr"}))
        self.assertEqual(chat.ecart_membres(relus, moi, {"compte_id": "c", "mail": "a@x.fr"}), [])

    def _accepte(self, membre, relus, connus=()):
        return membres.etiquette(membre) in membres.gardes_par_compte(self.GARDE, relus, connus)

    def test_membre_seul_de_son_nom(self):
        self.assertTrue(self._accepte(self.PAUL, [self.PAUL]))

    def test_le_compte_note_fait_foi(self):
        connus = [("paul durand", "c2")]
        self.assertTrue(self._accepte(self.PAUL, [self.PAUL], connus))
        self.assertFalse(self._accepte(self.HOMONYME, [self.HOMONYME], connus))        # took the place of the first one
        self.assertFalse(self._accepte(self.HOMONYME, [self.PAUL, self.HOMONYME], connus))

    def test_deux_homonymes_refuses(self):
        deux = [self.PAUL, self.HOMONYME]
        self.assertFalse(self._accepte(self.PAUL, deux) or self._accepte(self.HOMONYME, deux))
        self.assertFalse(self._accepte(self.PAUL, [self.PAUL], [("Paul Durand", "c2"), ("Paul Durand", "c9")]))

    def test_les_adresses_ne_changent_pas(self):
        self.assertEqual(membres.gardes_par_compte(["anne@exemple.fr"], [self.PAUL]), ["anne@exemple.fr"])


class TestNoms(unittest.TestCase):
    def test_homonymes(self):
        porteurs = [{"id": 1, "nom": "Anne Orsel"}, {"id": 2, "nom": "anne ORSEL"}, {"id": 3, "nom": "Paul"}, {"id": 4, "nom": "李"}]
        self.assertEqual(noms.homonymes("Anne Orsel", porteurs, 1), [2])
        self.assertEqual(noms.homonymes("Paul", porteurs, 3), [])
        self.assertEqual(noms.homonymes("王", porteurs), [])


class TestComptesDesIdentites(unittest.TestCase):
    IDENTITES = [(1, 5, "mail", "Anne@exemple.fr"), (2, 5, "compte_id", "c1"), (3, 6, "mail", "paul@exemple.fr")]

    def test_un_seul_compte(self):
        vues = [(("mail", "anne@exemple.fr"), "gmail", 3), (("compte_id", 5), "m365", 1)]
        self.assertEqual(schema.comptes_des_identites(self.IDENTITES, vues), {1: ("gmail", 3), 2: ("m365", 1)})

    def test_plusieurs_comptes_ou_compte_inconnu_laisses(self):
        vues = [(("mail", "anne@exemple.fr"), "gmail", 3), (("mail", "anne@exemple.fr"), "m365", 1),
                (("mail", "paul@exemple.fr"), "m365", None)]
        self.assertEqual(schema.comptes_des_identites(self.IDENTITES, vues), {})


if __name__ == "__main__":
    unittest.main()
