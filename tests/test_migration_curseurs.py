"""visum#1: migration 26 deletes a legacy cursor row (`compte_id` = 0) only when a row of an active account holds the
same (`systeme`, `cle`); it never selects an account row.

Pure: `schema.curseurs_supplantes` takes tuples and returns ids; `_migration_26` runs against a fake connection that
records its statements. No database is opened.
"""
import unittest

from assistant.noyau import schema


class TestCurseursSupplantes(unittest.TestCase):
    def test_ligne_heritee_supplantee_par_un_compte_actif(self):
        lignes = [(1, "m365", "etat", 0), (2, "m365", "etat", 7)]
        self.assertEqual(schema.curseurs_supplantes(lignes, {7}), [1])

    def test_compte_inactif_ou_inconnu_ne_supplante_pas(self):
        lignes = [(1, "m365", "etat", 0), (2, "m365", "etat", 7), (3, "m365", "etat", 9)]
        self.assertEqual(schema.curseurs_supplantes(lignes, set()), [])
        self.assertEqual(schema.curseurs_supplantes(lignes, {8}), [])

    def test_sans_ligne_de_compte_la_ligne_heritee_reste(self):
        # no account row yet: the legacy row stays the fallback of `collecte.lire_curseurs`
        lignes = [(1, "m365", "etat", 0), (4, "assistant", "point_clos", 0), (5, "reactions", "48:c", 0)]
        self.assertEqual(schema.curseurs_supplantes(lignes, {7}), [])

    def test_base_sans_ligne_heritee(self):
        self.assertEqual(schema.curseurs_supplantes([(2, "m365", "etat", 7), (3, "gmail", "etat", 8)], {7, 8}), [])
        self.assertEqual(schema.curseurs_supplantes([], {7}), [])

    def test_autre_cle_ou_autre_systeme(self):
        lignes = [(1, "m365", "etat", 0), (2, "m365", "autre", 7), (3, "gmail", "etat", 7)]
        self.assertEqual(schema.curseurs_supplantes(lignes, {7}), [])
        lignes.append((4, "gmail", "etat", 0))
        self.assertEqual(schema.curseurs_supplantes(lignes, {7}), [4])

    def test_jamais_une_ligne_de_compte(self):
        lignes = [(i, s, c, cid) for i, (s, c, cid) in enumerate(
            [("m365", "etat", 0), ("m365", "etat", 7), ("m365", "etat", 8), ("gmail", "etat", 0),
             ("gmail", "etat", 8), ("m365", "x", 7), ("m365", "x", 9)], start=1)]
        for actifs in (set(), {7}, {8}, {7, 8}, {7, 8, 9}):
            supprimees = schema.curseurs_supplantes(lignes, actifs)
            self.assertTrue(all(lignes[i - 1][3] == 0 for i in supprimees), actifs)
        self.assertEqual(schema.curseurs_supplantes(lignes, {7, 8}), [1, 4])

    def test_idempotente(self):
        lignes = [(1, "m365", "etat", 0), (2, "m365", "etat", 7)]
        restantes = [l for l in lignes if l[0] not in schema.curseurs_supplantes(lignes, {7})]
        self.assertEqual(schema.curseurs_supplantes(restantes, {7}), [])


class _Resultat:
    def __init__(self, lignes=()):
        self.lignes = list(lignes)

    def fetchall(self):
        return list(self.lignes)


class _Connexion:
    """Answers the two reads of migration 26 and records every statement."""

    def __init__(self, curseurs, comptes_actifs):
        self.curseurs, self.comptes_actifs, self.journal = curseurs, comptes_actifs, []

    def execute(self, sql, params=()):
        self.journal.append((sql, tuple(params)))
        if sql.startswith("SELECT id, systeme, cle, compte_id FROM curseur"):
            return _Resultat(self.curseurs)
        if sql.startswith("SELECT id FROM compte WHERE actif = 1"):
            return _Resultat((i,) for i in self.comptes_actifs)
        if sql.startswith("DELETE FROM curseur WHERE id = ? AND compte_id = 0"):
            return _Resultat()
        raise AssertionError("unexpected statement: %s" % sql)


class TestMigration26(unittest.TestCase):
    def suppressions(self, con):
        return [p for sql, p in con.journal if sql.startswith("DELETE")]

    def test_supprime_seulement_les_lignes_supplantees(self):
        con = _Connexion([(1, "m365", "etat", 0), (2, "m365", "etat", 7), (3, "gmail", "etat", 0)], [7])
        schema.MIGRATIONS[26](con)
        self.assertEqual(self.suppressions(con), [(1,)])

    def test_base_sans_ligne_heritee_ni_curseur(self):
        for curseurs in ([], [(2, "m365", "etat", 7)]):
            con = _Connexion(curseurs, [7])
            schema.MIGRATIONS[26](con)
            self.assertEqual(self.suppressions(con), [])


if __name__ == "__main__":
    unittest.main()
