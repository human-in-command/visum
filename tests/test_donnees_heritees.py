"""Data written under an older name stays usable: the project column of `sujet` and the link systems.

Pure: a fake connection answers the few queries involved; no database.
"""
import unittest

from assistant import services_memoire as sm
from assistant.erreurs import ErreurUsage


class _Curseur:
    def __init__(self, lignes):
        self.lignes = lignes

    def fetchall(self):
        return self.lignes

    def fetchone(self):
        return self.lignes[0] if self.lignes else None


class FausseBase:
    """`sujet` columns and the `(systeme, type)` of the stored links."""

    def __init__(self, colonnes=(), liens=()):
        self.colonnes, self.liens, self.requetes = list(colonnes), list(liens), []

    def execute(self, sql, params=()):
        self.requetes.append(sql)
        if sql.startswith("PRAGMA table_info(sujet)"):
            return _Curseur([(i, c) for i, c in enumerate(self.colonnes)])
        if sql.startswith("SELECT 1 FROM lien WHERE systeme=?"):
            return _Curseur([{"1": 1}] if any(s == params[0] for s, _ in self.liens) else [])
        raise AssertionError("unexpected query: " + sql)


class TestColonneProjet(unittest.TestCase):
    def test_nom_actuel_puis_nom_ancien(self):
        self.assertEqual(sm._colonne_projet(FausseBase(["id", "slug", "projet_tracker"])), "projet_tracker")
        self.assertEqual(sm._colonne_projet(FausseBase(["id", "slug", "projet_ancien", "mots_cles"])), "projet_ancien")
        self.assertEqual(sm._colonne_projet(FausseBase(["id", "projet_ancien", "projet_tracker"])), "projet_tracker")
        self.assertEqual(sm._colonne_projet(FausseBase(["id", "slug"])), "projet_tracker")


class TestSystemesDeLien(unittest.TestCase):
    def test_systeme_connu_sans_base(self):
        self.assertEqual(sm.exiger_systeme_lien("tracker"), "tracker")

    def test_systeme_ancien_accepte_s_il_est_dans_la_base(self):
        base = FausseBase(liens=[("ancien-suivi", "ticket")])
        self.assertEqual(sm.exiger_systeme_lien("ancien-suivi", base), "ancien-suivi")
        with self.assertRaises(ErreurUsage):
            sm.exiger_systeme_lien("ancien-suivi")                     # sans base : inconnu
        with self.assertRaises(ErreurUsage):
            sm.exiger_systeme_lien("jamais-vu", base)


if __name__ == "__main__":
    unittest.main()
