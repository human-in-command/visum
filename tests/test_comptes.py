"""The account and the system a row comes from (visum#135). Pure: no database, no network."""
import types
import unittest
from unittest.mock import patch

from assistant import collecte, services_agenda, services_comptes
from assistant.erreurs import ErreurUsage
from assistant.noyau import comptes as cpt, depot

M365 = {"id": 1, "provider": "m365", "espace_id": 10}
GMAIL = {"id": 3, "provider": "gmail", "espace_id": 20}


def _canal(i, systeme, compte_id=None, ref=None):
    espace = {1: 10, 3: 20}.get(compte_id)
    return {"id": i, "systeme": systeme, "ref_externe": ref or "r%d" % i, "compte_id": compte_id, "espace_id": espace}


def _ligne(i, canal_id, compte_id=None, espace_id=None):
    return {"id": i, "canal_id": canal_id, "compte_id": compte_id, "espace_id": espace_id}


def _lien(i, systeme, canal_id, table="message", type_="message_id", valeur=None, objet_id=None):
    return {"id": i, "objet_table": table, "objet_id": objet_id or i, "type": type_, "valeur": valeur or "v%d" % i,
            "systeme": systeme, "canal_id": canal_id}


CANAUX = [_canal(1, "m365", 1), _canal(2, "gmail", 3)]


class TestComptesCertains(unittest.TestCase):
    def certains(self, comptes, canaux):
        return {i: c["id"] for i, c in cpt.comptes_certains(comptes, canaux).items()}

    def test_seul_compte_du_systeme(self):
        self.assertEqual(self.certains([M365, GMAIL], CANAUX + [_canal(5, "m365")]), {5: 1})

    def test_deux_comptes_du_meme_systeme(self):
        autre = dict(M365, id=2)
        self.assertEqual(self.certains([M365, autre], [_canal(5, "m365")]), {})

    def test_systeme_sans_compte(self):
        self.assertEqual(self.certains([GMAIL], [_canal(5, "m365")]), {})

    def test_un_canal_du_systeme_vient_d_un_autre_compte(self):
        self.assertEqual(self.certains([M365], [_canal(1, "m365", 9), _canal(5, "m365")]), {})

    def test_le_meme_canal_existe_deja_pour_ce_compte(self):
        self.assertEqual(self.certains([M365], [_canal(1, "m365", 1, "x"), _canal(5, "m365", None, "x")]), {})


class TestPlan(unittest.TestCase):
    def plan(self, canaux=CANAUX, evenements=(), envois=(), liens=()):
        return cpt.plan_reprise([M365, GMAIL], canaux, list(evenements), list(envois), list(liens))

    def test_rien_a_corriger(self):
        p = self.plan(evenements=[_ligne(1, 1, 1, 10)], envois=[_ligne(1, 2, 3, 20)], liens=[_lien(1, "m365", 1)])
        self.assertEqual((p["canaux"], p["evenements"], p["envois"], p["liens"]), ({}, {}, {}, {}))
        self.assertEqual(p["sans_compte"], {"canaux": 0, "evenements": 0, "envois": 0})

    def test_evenement_et_envoi_prennent_le_compte_de_leur_canal(self):
        p = self.plan(evenements=[_ligne(4, 2)], envois=[_ligne(6, 1)])
        self.assertEqual(p["evenements"], {4: {"compte_id": 3, "espace_id": 20}})
        self.assertEqual(p["envois"], {6: {"compte_id": 1, "espace_id": 10}})

    def test_un_compte_deja_note_reste(self):
        self.assertEqual(self.plan(evenements=[_ligne(4, 2, 1, 10)])["evenements"], {})

    def test_par_un_canal_lui_meme_corrige(self):
        p = self.plan(canaux=CANAUX + [_canal(5, "gmail")], envois=[_ligne(6, 5)])
        self.assertEqual(p["canaux"], {5: {"compte_id": 3, "espace_id": 20}})
        self.assertEqual(p["envois"], {6: {"compte_id": 3, "espace_id": 20}})

    def test_sans_canal_le_compte_reste_vide(self):
        p = self.plan(envois=[_ligne(6, None), _ligne(7, 1)])
        self.assertEqual(list(p["envois"]), [7])
        self.assertEqual(p["sans_compte"]["envois"], 1)

    def test_lien_au_systeme_du_canal(self):
        p = self.plan(liens=[_lien(1, "m365", 2), _lien(2, "m365", 1), _lien(3, "m365", 2, "envoi", "message")])
        self.assertEqual(p["liens"], {1: "gmail", 3: "gmail"})

    def test_lien_en_double_retire(self):
        liens = [_lien(1, "m365", 2, valeur="v", objet_id=8), _lien(2, "gmail", 2, valeur="v", objet_id=8)]
        self.assertEqual(self.plan(liens=liens)["liens"], {1: None})

    def test_liens_ajoutes_a_la_main_intacts(self):
        p = self.plan(liens=[_lien(1, "tracker", 2), _lien(2, "m365", 2, type_="issue"),
                             _lien(3, "bridge", 2, "envoi", "compte_rendu"), _lien(4, "m365", None, "envoi", "message")])
        self.assertEqual(p["liens"], {})


class TestCommande(unittest.TestCase):
    def test_a_sec_ou_ecrire(self):
        with self.assertRaises(ErreurUsage):
            services_comptes.comptes_reprendre(None, {"a_sec": True, "appliquer": True}, None)

    def test_a_sec_par_defaut_n_ecrit_rien(self):
        plan = cpt.plan_reprise([M365, GMAIL], CANAUX, [_ligne(4, 2)], [], [_lien(1, "m365", 2)])
        with patch.object(services_comptes, "_plan", return_value=plan), \
             patch.object(services_comptes, "_ecrire") as ecrire:
            r = services_comptes.comptes_reprendre(None, {}, None)
        ecrire.assert_not_called()
        self.assertTrue(r["a_sec"])
        self.assertEqual(r["corriges"], {"canaux": 0, "evenements": 1, "envois": 0, "liens": 1})


class TestBoucleDeConversation(unittest.TestCase):
    def test_les_chats_du_compte_seulement(self):
        canaux = [_canal(1, "m365", 1), _canal(2, "m365", 9), _canal(3, "m365"), _canal(4, "gmail", 3)]
        self.assertEqual([c["id"] for c in collecte.canaux_du_compte(canaux, "m365", 1)], [1, 3])
        self.assertEqual([c["id"] for c in collecte.canaux_du_compte(canaux, "m365")], [1, 2, 3])
        self.assertEqual([c["id"] for c in collecte.canaux_du_compte(canaux, "gmail", 3)], [4])

    def test_le_lot_porte_le_compte(self):
        connecteur = types.SimpleNamespace(NOM="m365", lire_chat=lambda ref, apres: [])
        with patch.object(depot, "tous", return_value=[]), patch.object(depot, "un", return_value=None), \
             patch.object(collecte, "_transaction_lot", return_value=({}, [])) as lot:
            collecte._lot_conversation(None, None, connecteur, None, "reel", False, 7, lambda: "2026-12-10T10:00:00Z",
                                       ["chat-1"], compte_id=1, espace_id=10)
        self.assertEqual(lot.call_args.kwargs, {"compte_id": 1, "espace_id": 10})


class TestAgendaLuHorsPasse(unittest.TestCase):
    def test_compte_du_connecteur_lu(self):
        ctx = types.SimpleNamespace(conf=None)
        with patch.object(collecte, "compte_actif", return_value=3) as actif, \
             patch.object(depot, "un", return_value={"id": 3, "espace_id": 20}):
            self.assertEqual(services_agenda._source(None, ctx, types.SimpleNamespace(NOM="gmail")), ("gmail", 3, 20))
        self.assertEqual(actif.call_args.args[2], "gmail")

    def test_aucun_compte_en_base(self):
        with patch.object(collecte, "compte_actif", return_value=0), patch.object(depot, "un", return_value=None):
            self.assertEqual(collecte.compte_lu(None, None, "m365"), (None, None))


if __name__ == "__main__":
    unittest.main()
