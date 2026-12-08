"""visum#1: `collection state` reads the active account's cursor row, never a stale legacy row (`compte_id` = 0).

Offline: each test builds its own in-memory SQLite database (`:memory:`, no file, no network, no account) through the
real `depot.migrer`, then inserts invented rows. Covers migration 26 (legacy cursor rows superseded by an active
account row) and `services_collecte.cmd_etat`.
"""
import configparser
import json
import sqlite3
import unittest
from unittest import mock

from assistant import collecte, config, services_collecte
from assistant.connecteurs import registre
from assistant.noyau import depot, schema, temps

ANCIEN = {"v": 1, "mails_vus": ["m1"], "chats": {}, "canaux_equipe": {}, "agenda": {},
          "limites_signalees": ["legacy-limit"]}
ACTIF = {"v": 1, "mails_vus": ["m1", "m2", "m3"], "chats": {"c1": ["d", "i"], "c2": ["d", "i"]},
         "canaux_equipe": {"t1": ["d", "i"]}, "agenda": {"e1": "s", "e2": "s"},
         "limites_signalees": ["active-limit-a", "active-limit-b"]}
MAJ_ANCIEN = "2026-01-05T08:00:00Z"
MAJ_ACTIF = "2026-12-08T11:58:00Z"


def base(version=None):
    """A database at the latest migration (or brought back to `version`, to replay the migrations above it)."""
    con = sqlite3.connect(":memory:", isolation_level=None)
    con.row_factory = sqlite3.Row
    con.execute("PRAGMA foreign_keys=ON")
    depot.migrer(con)
    if version is not None:
        con.execute("PRAGMA user_version=%d" % version)
    return con


def compte(con, slug, actif=1, provider="m365"):
    esp = con.execute("SELECT id FROM espace WHERE slug='pro'").fetchone()
    eid = esp[0] if esp else con.execute("INSERT INTO espace (slug, nom) VALUES ('pro', 'Pro')").lastrowid
    return con.execute("INSERT INTO compte (slug, espace_id, provider, actif) VALUES (?, ?, ?, ?)",
                       (slug, eid, provider, actif)).lastrowid


def curseur(con, compte_id, valeur, maj_le, systeme="m365", cle="etat"):
    return con.execute("INSERT INTO curseur (systeme, compte_id, cle, valeur, maj_le) VALUES (?, ?, ?, ?, ?)",
                       (systeme, compte_id, cle, json.dumps(valeur), maj_le)).lastrowid


def lignes(con):
    return [tuple(r) for r in con.execute("SELECT id, systeme, compte_id, cle, valeur, maj_le FROM curseur ORDER BY id")]


class TestMigration26(unittest.TestCase):
    def test_supprime_la_ligne_heritee_supplantee_seulement(self):
        con = base(version=25)
        actif = compte(con, "work")
        inactif = compte(con, "old", actif=0)
        perime = curseur(con, 0, ANCIEN, MAJ_ANCIEN)
        curseur(con, actif, ACTIF, MAJ_ACTIF)
        curseur(con, 0, {"x": 1}, MAJ_ANCIEN, systeme="gmail")             # no account row: kept
        curseur(con, inactif, {"x": 2}, MAJ_ACTIF, systeme="gmail")        # inactive account: supersedes nothing
        curseur(con, 0, None, MAJ_ANCIEN, systeme="assistant", cle="point_clos")
        avant = lignes(con)
        depot.migrer(con)
        self.assertEqual(con.execute("PRAGMA user_version").fetchone()[0], max(schema.MIGRATIONS))
        self.assertEqual(lignes(con), [l for l in avant if l[0] != perime])
        self.assertEqual(con.execute("PRAGMA foreign_key_check").fetchall(), [])

    def test_ne_touche_jamais_une_ligne_de_compte(self):
        con = base(version=25)
        a, b = compte(con, "work"), compte(con, "home", provider="gmail")
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)
        curseur(con, 0, ANCIEN, MAJ_ANCIEN, systeme="gmail")
        curseur(con, a, ACTIF, MAJ_ACTIF)
        curseur(con, b, ACTIF, MAJ_ANCIEN, systeme="gmail")     # older than the legacy row: still the account's row
        comptes_avant = [l for l in lignes(con) if l[2] != 0]
        depot.migrer(con)
        self.assertEqual(lignes(con), comptes_avant)

    def test_base_sans_ligne_heritee_inchangee(self):
        con = base(version=25)
        a = compte(con, "work")
        curseur(con, a, ACTIF, MAJ_ACTIF)
        avant = lignes(con)
        depot.migrer(con)
        self.assertEqual(lignes(con), avant)

    def test_base_vide(self):
        con = base(version=25)
        depot.migrer(con)
        self.assertEqual(lignes(con), [])
        self.assertEqual(con.execute("PRAGMA user_version").fetchone()[0], max(schema.MIGRATIONS))

    def test_idempotente(self):
        con = base(version=25)
        a = compte(con, "work")
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)
        curseur(con, a, ACTIF, MAJ_ACTIF)
        depot.migrer(con)
        apres = lignes(con)
        schema.MIGRATIONS[26](con)          # replayed by hand: nothing more to delete
        con.execute("PRAGMA user_version=25")
        depot.migrer(con)
        self.assertEqual(lignes(con), apres)


class _Ctx:
    def __init__(self, conf, maintenant="2026-12-08T12:00:00Z"):
        self.conf, self._maintenant = conf, maintenant

    def maintenant(self):
        return self._maintenant


def conf_comptes(*sections):
    c = configparser.ConfigParser()
    c.read_dict(config.DEFAUTS)
    for slug, provider, actif in sections:
        c.read_dict({"compte." + slug: {"espace": "pro", "provider": provider, "actif": actif}})
    return c


class TestEtatCollecte(unittest.TestCase):
    """`cmd_etat` before migration 26 has run (both rows present) and after it."""

    def etat(self, con, conf):
        with mock.patch.object(registre, "systeme", return_value="m365"):
            return services_collecte.cmd_etat(con, {}, _Ctx(conf))["curseurs"]

    def attendu_actif(self, r):
        self.assertEqual((r["mails_vus"], r["chats"], r["canaux_equipe"], r["evenements"]), (3, 2, 1, 2))
        self.assertEqual(r["limites_signalees"], ACTIF["limites_signalees"])
        self.assertEqual(r["maj"], temps.heure_locale(MAJ_ACTIF))

    def test_compte_actif_et_ligne_heritee(self):
        con = base()
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)            # legacy row first: the lowest id, what the old query returned
        a = compte(con, "work")
        curseur(con, a, ACTIF, MAJ_ACTIF)
        self.attendu_actif(self.etat(con, conf_comptes(("work", "m365", "1"))))

    def test_premier_compte_actif_du_systeme(self):
        con = base()
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)
        inactif, gmail, actif = compte(con, "old"), compte(con, "home", provider="gmail"), compte(con, "work")
        curseur(con, inactif, ANCIEN, MAJ_ANCIEN)
        curseur(con, gmail, ANCIEN, MAJ_ANCIEN, systeme="gmail")
        curseur(con, actif, ACTIF, MAJ_ACTIF)
        conf = conf_comptes(("old", "m365", "0"), ("home", "gmail", "1"), ("work", "m365", "1"))
        self.attendu_actif(self.etat(con, conf))

    def test_repli_sur_la_ligne_heritee_sans_ligne_de_compte(self):
        con = base()
        compte(con, "work")
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)
        r = self.etat(con, conf_comptes(("work", "m365", "1")))
        self.assertEqual((r["mails_vus"], r["limites_signalees"]), (1, ANCIEN["limites_signalees"]))
        self.assertEqual(r["maj"], temps.heure_locale(MAJ_ANCIEN))

    def test_aucun_curseur(self):
        con = base()
        compte(con, "work")
        r = self.etat(con, conf_comptes(("work", "m365", "1")))
        self.assertEqual((r["mails_vus"], r["limites_signalees"], r["maj"]), (0, [], None))

    def test_lecture_seule(self):
        con = base()
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)
        avant = (lignes(con), con.total_changes)
        self.etat(con, conf_comptes(("work", "m365", "1")))      # account configured, not yet synchronised
        self.assertEqual((lignes(con), con.total_changes), avant)
        self.assertEqual(con.execute("SELECT COUNT(*) FROM compte").fetchone()[0], 0)


class TestLectureCurseursParCompte(unittest.TestCase):
    """The collection loop (notes chats) reads the cursor of the account it collects for."""

    def test_canaux_notes_du_compte(self):
        con = base()
        a = compte(con, "work")
        curseur(con, a, {"notes": {"48:notes": ["d", "i"]}}, MAJ_ACTIF)
        con.execute("INSERT INTO canal (systeme, type, ref_externe, compte_id) VALUES ('m365', 'notes', '48:notes', ?)",
                    (a,))
        conf = conf_comptes(("work", "m365", "1"))
        conf.set("collecte", "chats_notes", "48:notes")
        self.assertEqual(collecte.canaux_notes(con, conf, "m365", compte_id=a), ["48:notes"])
        self.assertEqual(collecte.canaux_notes(con, conf, "m365"), [])     # no legacy row left to read

    def test_etat_notes_lit_le_compte_actif(self):
        from assistant import services_etat
        con = base()
        curseur(con, 0, ANCIEN, MAJ_ANCIEN)                                 # legacy row without the notes section
        a = compte(con, "work")
        curseur(con, a, {"notes": {"48:notes": ["d", "i"]}}, MAJ_ACTIF)
        conf = conf_comptes(("work", "m365", "1"))
        conf.set("collecte", "chats_notes", "48:notes")
        with mock.patch.object(registre, "systeme", return_value="m365"):
            r = services_etat.etat_notes(con, conf)
        self.assertEqual([l["section_amorcee"] for l in r], [True])


if __name__ == "__main__":
    unittest.main()
