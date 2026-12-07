"""`visum demo` : le connecteur d'essai n'écrit rien et n'a pas de réseau ; le verrou d'une base d'essai refuse
tout connecteur réel. Tests purs : aucune base, aucun réseau."""
import unittest

from assistant.connecteurs import registre
from assistant.connecteurs.base import ErreurConnecteur
from assistant.connecteurs.demo import connecteur as conn_demo
from assistant.erreurs import ErreurUsage


def _lire(chemin):
    with open(chemin, encoding="utf-8") as f:
        return f.read()


def _lever_verrou():
    registre.verrouiller(None)
    registre.configurer(None)


class TestBaseDEssai(unittest.TestCase):
    def setUp(self):
        self.addCleanup(_lever_verrou)

    def test_le_connecteur_d_essai_n_ecrit_rien_et_n_a_pas_de_reseau(self):
        for nom in ("envoyer_chat", "envoyer_mail_titulaire", "reagir", "creer_mail", "repondre_mail",
                    "transferer_mail", "repondre_evenement", "creer_evenement", "modifier_evenement",
                    "supprimer_evenement"):
            with self.assertRaises(ErreurConnecteur, msg=nom):
                getattr(conn_demo, nom)("x", "y")
        source = _lire(conn_demo.__file__)
        for interdit in ("urllib", "http", "socket", "requests", "smtplib", "imaplib", "subprocess"):
            self.assertNotIn(interdit, source)

    def test_le_verrou_refuse_tout_connecteur_reel(self):
        registre.verrouiller("demo")
        registre.configurer("m365")
        self.assertEqual(registre.systeme(), "demo")
        for nom in ("m365", "gmail", "imap"):
            with self.assertRaises(ErreurUsage):
                registre.charger(nom)


if __name__ == "__main__":
    unittest.main()
