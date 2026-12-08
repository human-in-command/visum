"""visum#35: every `ON CONFLICT(...)` upsert on `curseur` targets a unique constraint of the `curseur` schema.

SQLite rejects an `ON CONFLICT` target that matches no unique constraint (OperationalError at run time): the reactions
upsert kept `(systeme, cle)` after `curseur` became unique on `(systeme, compte_id, cle)`, and every pass lost its
reactions. Pure: reads the source of `assistant/` and the SQL text of `schema.MIGRATIONS`; no database.
"""
import os
import re
import unittest

from assistant.noyau import schema

RACINE = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "assistant")
_INSERT = re.compile(r"INSERT\s+(?:OR\s+\w+\s+)?INTO\s+\"?curseur\"?\b", re.I)
_CONFLIT = re.compile(r"ON\s+CONFLICT\s*\(([^)]*)\)", re.I)
_FENETRE = 400      # an INSERT and its ON CONFLICT sit in the same statement, a few concatenated lines apart


def colonnes(liste):
    return frozenset(c.strip().strip('"').lower() for c in liste.split(",") if c.strip())


def contraintes_curseur():
    """Column sets of the unique constraints of `curseur`, read from the SQL migrations."""
    uniques = {frozenset({"id"})}
    for sql in schema.MIGRATIONS.values():
        if not isinstance(sql, str):
            continue
        for m in re.finditer(r"CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?\"?curseur\"?\s*\((.*?)\n\s*\);", sql,
                             re.I | re.S):
            uniques |= {colonnes(u) for u in re.findall(r"UNIQUE\s*\(([^)]*)\)", m.group(1), re.I)}
        uniques |= {colonnes(u) for u in re.findall(
            r"CREATE\s+UNIQUE\s+INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?\w+\s+ON\s+\"?curseur\"?\s*\(([^)]*)\)", sql, re.I)}
    return uniques


def cibles_upsert():
    """(file, line, columns) of every `ON CONFLICT(...)` that follows an `INSERT INTO curseur` in `assistant/`."""
    out = []
    for dossier, _, fichiers in os.walk(RACINE):
        for nom in fichiers:
            if not nom.endswith(".py"):
                continue
            chemin = os.path.join(dossier, nom)
            with open(chemin, encoding="utf-8") as f:
                texte = f.read()
            for m in _INSERT.finditer(texte):
                fenetre = texte[m.end():m.end() + _FENETRE]
                suivant = re.search(r"\bINSERT\b", fenetre, re.I)
                c = _CONFLIT.search(fenetre[:suivant.start()] if suivant else fenetre)
                if c:
                    ligne = texte.count("\n", 0, m.start()) + 1
                    out.append((os.path.relpath(chemin, RACINE), ligne, colonnes(c.group(1))))
    return out


class TestConflitsCurseur(unittest.TestCase):
    def test_contrainte_du_schema(self):
        self.assertIn(frozenset({"systeme", "compte_id", "cle"}), contraintes_curseur())
        self.assertNotIn(frozenset({"systeme", "cle"}), contraintes_curseur())

    def test_chaque_cible_est_une_contrainte_unique(self):
        uniques = contraintes_curseur()
        cibles = cibles_upsert()
        self.assertGreaterEqual(len(cibles), 3, cibles)         # depot.poser_curseur, curseurs and reactions upserts
        for fichier, ligne, cols in cibles:
            self.assertIn(cols, uniques, "%s:%d ON CONFLICT(%s)" % (fichier, ligne, ", ".join(sorted(cols))))

    def test_detecte_l_ancienne_cible(self):
        texte = ("con.execute(\"INSERT INTO curseur (systeme, cle, valeur, maj_le) VALUES ('reactions', ?, ?, ?) \"\n"
                 "            \"ON CONFLICT(systeme, cle) DO UPDATE SET valeur=excluded.valeur\")")
        m = _INSERT.search(texte)
        self.assertNotIn(colonnes(_CONFLIT.search(texte, m.end()).group(1)), contraintes_curseur())


if __name__ == "__main__":
    unittest.main()
