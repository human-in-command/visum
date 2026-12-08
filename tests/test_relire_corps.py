"""Tests purs de `mail refetch-bodies` (visum#70) : sélection des mails stockés à plat, décision de réécriture et boucle de
lecture (pauses, 429, mails introuvables) avec un faux lecteur. Ni base, ni serveur, ni réseau."""
import unittest

from assistant import services_mail as sm
from assistant.connecteurs.base import CORPS_MAX
from assistant.connecteurs.m365 import analyse as a


def ligne(i, corps, recu="2026-10-01T08:00:00Z", ref="AAMk%d"):
    return {"id": i, "corps_texte": corps, "recu_le": recu, "ref_message": ref % i if ref else None}


HTML = {"contentType": "html",
        "content": "<div>Bonjour Nadia,</div><div><br></div><div>Points :</div><ul><li>un</li><li>deux</li></ul>"
                   "<div>Paul</div>"}
A_PLAT = "Bonjour Nadia, Points : un deux Paul"


class TestSelection(unittest.TestCase):
    def test_garde_les_corps_a_plat_seulement(self):
        lignes = [ligne(1, A_PLAT), ligne(2, "Bonjour\nPaul"), ligne(3, ""), ligne(4, None), ligne(5, "   "),
                  ligne(6, "ok", ref=None)]
        self.assertEqual([x["id"] for x in sm.selection_corps_a_relire(lignes)], [1])

    def test_corps_coupe_ecarte(self):
        lignes = [ligne(1, "x" * CORPS_MAX), ligne(2, "x" * (CORPS_MAX - 1))]
        self.assertEqual([x["id"] for x in sm.selection_corps_a_relire(lignes)], [2])

    def test_plus_recents_d_abord_depuis_et_limite(self):
        lignes = [ligne(1, "a", "2026-08-01T00:00:00Z"), ligne(2, "b", "2026-10-02T00:00:00Z"),
                  ligne(3, "c", "2026-09-15T00:00:00Z"), ligne(4, "d", "2026-09-01T00:00:00Z")]
        self.assertEqual([x["id"] for x in sm.selection_corps_a_relire(lignes)], [2, 3, 4, 1])
        self.assertEqual([x["id"] for x in sm.selection_corps_a_relire(lignes, depuis="2026-09-01T00:00:00Z")], [2, 3, 4])
        self.assertEqual([x["id"] for x in sm.selection_corps_a_relire(lignes, limite=2)], [2, 3])


class TestDecision(unittest.TestCase):
    def test_structure_seule_reecrite(self):
        self.assertEqual(a.decision_corps_relu(A_PLAT, HTML),
                         ("reecrit", "Bonjour Nadia,\n\nPoints :\n- un\n- deux\nPaul"))

    def test_texte_identique_inchange(self):
        self.assertEqual(a.decision_corps_relu("Merci Paul", {"contentType": "html", "content": "<p>Merci Paul</p>"}),
                         ("inchange", None))

    def test_contenu_change_a_la_source_jamais_reecrit(self):
        self.assertEqual(a.decision_corps_relu("Bonjour Nadia, Points : un trois Paul", HTML),
                         ("modifie_a_la_source", None))

    def test_repere_d_image_retrouve(self):
        body = {"contentType": "html", "content": '<p>voici</p><p><img src="cid:i1@x"> la capture</p>'}
        self.assertEqual(a.decision_corps_relu("voici [image 1] la capture", body),
                         ("reecrit", "voici\n[image 1] la capture"))
        self.assertEqual(a.decision_corps_relu("voici la capture", body), ("reecrit", "voici\nla capture"))

    def test_texte_brut(self):
        body = {"contentType": "text", "content": "Bonjour,\r\n\r\n- un\r\n- deux"}
        self.assertEqual(a.decision_corps_relu("Bonjour, - un - deux", body), ("reecrit", "Bonjour,\n\n- un\n- deux"))


class ErreurFausse(Exception):
    def __init__(self, statut, retry_after=None, perime=False):
        super().__init__("HTTP %s" % statut)
        self.statut, self.retry_after, self.perime = statut, retry_after, perime


def sortie_vide():
    return {"reecrits": 0, "inchanges": 0, "modifies_a_la_source": 0, "introuvables": 0, "erreurs": 0,
            "ids_modifies_a_la_source": [], "ids_introuvables": [], "echecs": [], "arret": None}


def parcourir(choisis, reponses):
    """`reponses` : ref -> liste de réponses successives (un body, ou une exception à lever)."""
    pauses, lots, lus = [], [], []

    def lire(ref):
        lus.append(ref)
        r = reponses[ref].pop(0)
        if isinstance(r, Exception):
            raise r
        return r

    sortie = sm.parcourir_corps(choisis, lire, lambda e: getattr(e, "perime", False), a.decision_corps_relu,
                                sortie_vide(), lots.append, pauses.append)
    return sortie, lots, pauses, lus


class TestParcours(unittest.TestCase):
    def test_classe_chaque_mail_et_ecrit_par_lot(self):
        choisis = [ligne(1, A_PLAT), ligne(2, "Merci Paul"), ligne(3, "autre chose"), ligne(4, "x"), ligne(5, "y")]
        merci = {"contentType": "html", "content": "<p>Merci Paul</p>"}
        sortie, lots, pauses, _ = parcourir(choisis, {
            "AAMk1": [HTML], "AAMk2": [merci], "AAMk3": [HTML], "AAMk4": [ErreurFausse(404, perime=True)],
            "AAMk5": [ErreurFausse(500)]})
        self.assertEqual((sortie["reecrits"], sortie["inchanges"], sortie["modifies_a_la_source"],
                          sortie["introuvables"], sortie["erreurs"]), (1, 1, 1, 1, 1))
        self.assertEqual((sortie["ids_modifies_a_la_source"], sortie["ids_introuvables"]), ([3], [4]))
        self.assertEqual(sortie["echecs"], [{"id": 5, "statut": 500}])
        self.assertEqual(lots, [[("Bonjour Nadia,\n\nPoints :\n- un\n- deux\nPaul", 1, A_PLAT)]])
        self.assertEqual(pauses, [sm.RELIRE_PAUSE_S] * 4)          # entre deux lectures, pas avant la première
        self.assertIsNone(sortie["arret"])

    def test_429_respecte_retry_after_puis_reprend(self):
        sortie, lots, pauses, lus = parcourir([ligne(1, A_PLAT)], {"AAMk1": [ErreurFausse(429, retry_after=90), HTML]})
        self.assertEqual(lus, ["AAMk1", "AAMk1"])
        self.assertEqual(pauses, [90.0, sm.RELIRE_PAUSE_S])
        self.assertEqual(sortie["reecrits"], 1)

    def test_429_court_attend_au_moins_le_plancher(self):
        _, _, pauses, _ = parcourir([ligne(1, A_PLAT)], {"AAMk1": [ErreurFausse(429, retry_after=2), HTML]})
        self.assertEqual(pauses[0], sm.RELIRE_PAUSE_429_S)

    def test_429_persistant_arrete_la_passe_sans_boucle(self):
        choisis = [ligne(1, A_PLAT), ligne(2, A_PLAT)]
        sortie, lots, _, lus = parcourir(choisis, {"AAMk1": [ErreurFausse(429), ErreurFausse(429)], "AAMk2": [HTML]})
        self.assertEqual(sortie["arret"], "limite_429")
        self.assertEqual(lus, ["AAMk1", "AAMk1"])
        self.assertEqual(sortie["reecrits"], 0)
        self.assertEqual(lots, [[]])

    def test_lots_ecrits_au_fil_de_l_eau_avant_un_arret(self):
        n = sm.RELIRE_LOT + 1
        choisis = [ligne(i, A_PLAT) for i in range(1, n + 1)]
        reponses = {"AAMk%d" % i: [HTML] for i in range(1, n)}
        reponses["AAMk%d" % n] = [ErreurFausse(429), ErreurFausse(429)]
        sortie, lots, _, _ = parcourir(choisis, reponses)
        self.assertEqual([len(x) for x in lots], [sm.RELIRE_LOT, 0])   # le premier lot est écrit avant l'arrêt
        self.assertEqual(sortie["arret"], "limite_429")

    def test_erreurs_de_suite_arretent(self):
        choisis = [ligne(i, A_PLAT) for i in range(1, sm.RELIRE_ECHECS_MAX + 3)]
        sortie, _, _, lus = parcourir(choisis, {x["ref_message"]: [ErreurFausse(None)] for x in choisis})
        self.assertEqual(sortie["arret"], "echecs")
        self.assertEqual(len(lus), sm.RELIRE_ECHECS_MAX)


if __name__ == "__main__":
    unittest.main()
