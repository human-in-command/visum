"""Reading an item again goes to its own account (visum#159). Pure: no database, no network."""
import configparser
import contextlib
import types
import unittest
from unittest.mock import patch

from assistant import connecteurs, services_agenda, services_mail
from assistant.connecteurs import registre
from assistant.erreurs import ErreurExterne
from assistant.noyau import agenda as ag, depot, espaces


def _conf(*comptes):
    c = configparser.ConfigParser()
    for slug, provider in comptes:
        c.read_dict({"compte." + slug: {"provider": provider, "espace": "e"}})
    return c


DEUX = _conf(("work", "m365"), ("home", "gmail"))
BASE = {1: {"id": 1, "slug": "work", "provider": "m365", "espace_id": 10},
        3: {"id": 3, "slug": "home", "provider": "gmail", "espace_id": 20}}


def _un(_con, sql, params=()):
    if "FROM compte WHERE id=?" in sql:
        return BASE.get(params[0])
    if "FROM compte WHERE slug=?" in sql:
        return next((x for x in BASE.values() if x["slug"] == params[0]), None)
    if "FROM canal WHERE id=?" in sql:
        return {"systeme": "gmail", "compte_id": 3}
    raise AssertionError(sql)


class TestCompteVise(unittest.TestCase):
    A, B, G = ({"slug": s, "provider": p} for s, p in (("a", "m365"), ("b", "m365"), ("g", "gmail")))

    def test_par_le_nom(self):
        self.assertIs(espaces.compte_vise([self.A, self.B], "m365", "b"), self.B)

    def test_seul_du_provider(self):
        self.assertIs(espaces.compte_vise([self.A, self.G], "gmail"), self.G)

    def test_plusieurs_ou_aucun(self):
        self.assertIsNone(espaces.compte_vise([self.A, self.B], "m365"))
        self.assertIsNone(espaces.compte_vise([self.A, self.B], "m365", "ancien"))
        self.assertIsNone(espaces.compte_vise([self.A], "gmail", "a"))


class TestSource(unittest.TestCase):
    def source(self, conf, *objet):
        with patch.object(depot, "un", side_effect=_un), patch.object(registre, "systeme", return_value="m365"), \
             patch.object(registre, "charger", side_effect=lambda nom: nom):
            conn, compte = connecteurs.source(None, conf, *objet)
        return conn, compte and (compte["slug"], compte["id"], compte["espace_id"])

    def test_compte_de_l_element(self):
        self.assertEqual(self.source(DEUX, "gmail", 3), ("gmail", ("home", 3, 20)))
        self.assertEqual(self.source(DEUX, None, 3), ("gmail", ("home", 3, 20)))

    def test_sans_compte_note_le_seul_de_son_systeme(self):
        self.assertEqual(self.source(DEUX, "gmail"), ("gmail", ("home", 3, 20)))

    def test_compte_par_defaut(self):
        self.assertEqual(self.source(DEUX), ("m365", ("work", 1, 10)))
        self.assertEqual(self.source(_conf(("home", "gmail")), "m365"), ("m365", None))

    def test_compte_inconnu_rien_n_est_lu(self):
        for conf, objet in ((_conf(("work", "m365")), ("gmail", None)),
                            (_conf(("x", "gmail"), ("y", "gmail")), ("gmail", None)),
                            (_conf(("x", "gmail"), ("y", "gmail")), ("gmail", 3)),
                            (_conf(("x", "m365"), ("y", "m365")), ("m365", None))):
            with self.subTest(objet=objet), self.assertRaises(ErreurExterne) as cm:
                self.source(conf, *objet)
            self.assertEqual(cm.exception.code_erreur, "compte_inconnu")


class TestMailRetrouve(unittest.TestCase):
    def test_le_rattrapage_passe_par_le_meme_connecteur(self):
        class Perime(Exception):
            pass

        appels = []
        conn = types.SimpleNamespace(
            NOM="gmail", id_perime=lambda e: isinstance(e, Perime), mail_retrouve=lambda bruts: bruts[0],
            retrouver_mail=lambda iid: appels.append(iid) or [{"id": "neuf"}], lire_mail=lambda ref: {"ref_message": ref})

        def lecture(ref):
            if ref == "vieux":
                raise Perime()
            return "lu " + ref

        @contextlib.contextmanager
        def transaction(_con):
            yield

        m = {"id": 5, "ref_message": "vieux", "internet_message_id": "<a@exemple.test>"}
        with patch.object(registre, "actif", side_effect=AssertionError("default connector")), \
             patch.object(depot, "transaction", transaction), \
             patch.object(services_mail.collecte, "_deplacer_mail") as deplacer, \
             patch.object(depot, "un", return_value=dict(m, ref_message="neuf")):
            lu, ligne = services_mail.lire_mail_avec_rattrapage(
                None, types.SimpleNamespace(maintenant=lambda: "2026-12-10T10:00:00Z"), m, conn, lecture)
        self.assertEqual((lu, ligne["ref_message"], appels), ("lu neuf", "neuf", ["<a@exemple.test>"]))
        deplacer.assert_called_once()


class TestEvenementRelu(unittest.TestCase):
    EV = {"ref_evenement": "cal::ev", "debut": "2027-02-01T09:00:00Z"}

    def lire(self, ligne):
        appels = []
        conn = types.SimpleNamespace(
            NOM="gmail", FILTRE_AGENDAS=True,
            lire_evenement=lambda ref, filtre=None: appels.append((ref, filtre)) or [self.EV],
            lire_agenda=lambda debut, fin, filtre=None: appels.append(("jour", filtre)) or ([], False))
        ctx = types.SimpleNamespace(conf=DEUX, maintenant=lambda: "2026-12-10T10:00:00Z")
        compte = {"slug": "home", "provider": "gmail", "agendas": "Team", "id": 3, "espace_id": 20}
        with patch.object(depot, "un", side_effect=_un), \
             patch.object(connecteurs, "source", return_value=(conn, compte)) as source, \
             patch.object(services_agenda, "importer_depuis_connecteur", return_value=1) as importer, \
             patch.object(ag, "jour_de", return_value=("a", "b")):
            services_agenda.lire_a_la_demande(None, ctx, "42", ligne)
        return source.call_args.args[2:], appels, importer.call_args.args[4:]

    def test_par_son_compte_et_son_identifiant_distant(self):
        ligne = {"id": 42, "canal_id": 2, "compte_id": None, "ref_evenement": "cal::ev"}
        source, appels, versement = self.lire(ligne)
        self.assertEqual(source, ("gmail", 3))
        self.assertEqual(appels, [("cal::ev", "Team"), ("jour", "Team")])
        self.assertEqual(versement, ("gmail", 3, 20))

    def test_absent_de_la_base(self):
        source, appels, _ = self.lire(None)
        self.assertEqual(source, (None, None))
        self.assertEqual(appels[0], ("42", "Team"))


if __name__ == "__main__":
    unittest.main()
