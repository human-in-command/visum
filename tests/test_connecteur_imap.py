"""Tests purs du connecteur IMAP / SMTP (zéro réseau : faux serveurs IMAP/SMTP en mémoire)."""
import email.message
import json
import os
import smtplib
import tempfile
import unittest

from assistant import coffre
from assistant.connecteurs import base, registre
from assistant.connecteurs.imap import analyse, auth, connecteur
from tests.coffre_essai import epingler


def _faire_mail(expediteur, dest, objet, texte, mid="<m1@exemple.test>", irt=None, refs=None, piece=None):
    em = email.message.EmailMessage()
    em["From"] = expediteur
    em["To"] = dest
    em["Subject"] = objet
    em["Date"] = "Fri, 04 Dec 2026 09:30:00 +0000"
    em["Message-ID"] = mid
    if irt:
        em["In-Reply-To"] = irt
    if refs:
        em["References"] = refs
    em.set_content(texte)
    if piece:
        nom, contenu = piece
        em.add_attachment(contenu, maintype="application", subtype="pdf", filename=nom)
    return em.as_bytes()


class FauxIMAP:
    def __init__(self, boites):
        self.boites = {k: dict(v) for k, v in boites.items()}
        self.courant = None
        self.appends = []

    def select(self, dossier, readonly=True):
        if dossier not in self.boites:
            return "NO", [b"missing"]
        self.courant = dossier
        return "OK", [str(len(self.boites[dossier])).encode()]

    def uid(self, cmd, *args):
        boite = self.boites.get(self.courant, {})
        cmd_u = cmd.upper()
        if cmd_u == "SEARCH":
            crit = args[-1]
            if crit == "ALL":
                uids = sorted(boite.keys(), key=int)
            elif crit.startswith('HEADER Message-ID "'):
                cible = crit.split('"', 2)[1]
                uids = [u for u, raw in boite.items() if ("Message-ID: <%s>" % cible).encode() in raw]
            elif crit.startswith('TEXT "'):
                cible = crit.split('"', 2)[1].lower().encode()
                uids = [u for u, raw in boite.items() if cible in raw.lower()]
            else:
                uids = []
            return "OK", [" ".join(uids).encode()]
        if cmd_u == "FETCH":
            uid = str(args[0])
            if uid not in boite:
                return "NO", []
            return "OK", [(b"1 (RFC822)", boite[uid])]
        return "NO", []

    def append(self, dossier, flags, date_time, octets):
        self.appends.append((dossier, flags, octets))
        self.boites.setdefault(dossier, {})[str(len(self.boites.get(dossier, {})) + 1)] = octets
        return "OK", [b"APPENDED"]

    def logout(self):
        return "BYE", []


class FauxSMTP:
    def __init__(self):
        self.envoyes = []

    def sendmail(self, expediteur, destinataires, octets):
        self.envoyes.append((expediteur, list(destinataires), octets))
        return {}

    def quit(self):
        return (221, b"Bye")


class TestConnecteurImap(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        epingler(self)
        self._ecrire_env(envoi="brouillon")
        self.m1 = _faire_mail(
            "Claire <claire@partenaire.test>", "camille@exemple.test",
            "Contrat Q4", "Bonjour, voici le contrat.",
            mid="<m1@partenaire.test>", piece=("contrat.pdf", b"%PDF-1.4 contenu"),
        )
        self.m2 = _faire_mail(
            "camille@exemple.test", "claire@partenaire.test",
            "Re: Contrat Q4", "Bien reçu, je relis demain.",
            mid="<m2@exemple.test>", irt="<m1@partenaire.test>", refs="<m1@partenaire.test>",
        )
        self.faux_imap = FauxIMAP({"INBOX": {"10": self.m1, "11": self.m2}, "Drafts": {}, "Sent": {}})
        self.faux_smtp = FauxSMTP()
        connecteur._fabriques["imap"] = lambda _p: self.faux_imap
        connecteur._fabriques["smtp"] = lambda _p: self.faux_smtp
        connecteur.reinitialiser_statistiques()

    def tearDown(self):
        connecteur._fabriques["imap"] = None
        connecteur._fabriques["smtp"] = None
        self.tmp.cleanup()

    def _ecrire_env(self, envoi="brouillon"):
        coffre.ecrire("imap", "app", {
            "IMAP_HOST": "imap.exemple.test", "IMAP_PORT": "993", "IMAP_USER": "camille@exemple.test",
            "IMAP_PASSWORD": "SUPER-SECRET-IMAP-PASS", "SMTP_HOST": "smtp.exemple.test", "SMTP_PORT": "465",
            "IMAP_SENT_FOLDER": "Sent", "ENVOI": envoi})

    def test_contrat_registre_et_droits_sans_fuite_secret(self):
        mod = registre.charger("imap")
        self.assertEqual(mod.NOM, "imap")
        self.assertEqual(base.manque_au_contrat(mod), [])
        d = connecteur.droits()
        self.assertTrue(d["valide"])
        self.assertEqual(d["envoi"], "brouillon")
        self.assertNotIn("SUPER-SECRET", json.dumps(d))
        cx = connecteur.connexion(etat=False)
        self.assertTrue(cx["connecte"])
        self.assertNotIn("SUPER-SECRET", json.dumps(cx))

    def test_collecter_fils_pieces_et_rejeu_idempotent(self):
        r1 = connecteur.collecter({})
        self.assertTrue(r1["premiere_passe"])
        self.assertEqual(len(r1["messages"]), 2)
        self.assertEqual(len(r1["canaux"]), 1)
        m_entrant = next(m for m in r1["messages"] if not m["de_titulaire"])
        m_sortant = next(m for m in r1["messages"] if m["de_titulaire"])
        self.assertEqual(m_entrant["ref_conversation"], m_sortant["ref_conversation"])
        self.assertTrue(m_entrant["a_pieces"])
        self.assertEqual(m_entrant["pieces"][0]["nom"], "contrat.pdf")

        # Deuxième passe avec curseur : 0 nouveau message
        r2 = connecteur.collecter(r1["curseurs"])
        self.assertFalse(r2["premiere_passe"])
        self.assertEqual(len(r2["messages"]), 0)

        # Téléchargement pièce
        dest = os.path.join(self.tmp.name, "pieces")
        ch = connecteur.telecharger_piece("INBOX:10", m_entrant["pieces"][0]["id"], dest)
        self.assertTrue(os.path.isfile(ch))
        with open(ch, "rb") as f:
            self.assertEqual(f.read(), b"%PDF-1.4 contenu")

    def test_creer_mail_brouillon_defaut_puis_envoi_direct_smtp(self):
        # Sans autorisation -> refus
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.creer_mail(["claire@partenaire.test"], [], "Sujet", "<p>Bonjour</p>")

        auto = base.creer_autorisation("PF-1", "mail", "mail:creer")
        # Mode brouillon par défaut : envoyer=True refusé
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.creer_mail(["claire@partenaire.test"], [], "Sujet", "<p>Bonjour</p>", autorisation=auto, envoyer=True)

        # Brouillon explicite -> APPEND dans Drafts, 0 SMTP
        br = connecteur.creer_mail(["claire@partenaire.test"], [], "Sujet", "<p>Bonjour</p>", autorisation=auto, envoyer=False)
        self.assertEqual(br["http"], 200)
        self.assertEqual(len(self.faux_smtp.envoyes), 0)
        self.assertEqual(len(self.faux_imap.appends), 1)
        self.assertEqual(self.faux_imap.appends[0][0], "Drafts")

        # Envoi direct activé -> SMTP + copie Sent
        self._ecrire_env(envoi="direct")
        env = connecteur.creer_mail(
            ["claire@partenaire.test"], ["marc@partenaire.test"], "Sujet direct", "<p>OK</p>",
            autorisation=auto,
            pieces=[{"nom": "note.txt", "mime": "text/plain", "contenu": b"hello"}],
            envoyer=True,
        )
        self.assertEqual(env["http"], 200)
        self.assertEqual(len(self.faux_smtp.envoyes), 1)
        self.assertEqual(self.faux_smtp.envoyes[0][1], ["claire@partenaire.test", "marc@partenaire.test"])
        self.assertEqual(env["verification"]["pieces"], [{"nom": "note.txt", "taille": 5}])
        self.assertEqual(self.faux_imap.appends[-1][0], "Sent")

    def test_copie_cachee_dans_l_enveloppe_jamais_dans_le_mail_remis(self):
        self._ecrire_env(envoi="direct")
        auto = base.creer_autorisation("PF-4", "mail", "mail:creer")
        env = connecteur.creer_mail(["claire@partenaire.test"], [], "Sujet", "<p>OK</p>", autorisation=auto,
                                    bcc=["archive@exemple.test"])
        _, enveloppe, remis = self.faux_smtp.envoyes[-1]
        self.assertEqual(enveloppe, ["claire@partenaire.test", "archive@exemple.test"])
        self.assertNotIn(b"archive@exemple.test", remis)
        self.assertEqual(env["verification"]["destinataires"]["bcc"], ["archive@exemple.test"])
        self.assertEqual(self.faux_imap.appends[-1][0], "Sent")
        self.assertIn(b"Bcc: archive@exemple.test", self.faux_imap.appends[-1][2])

    def test_repondre_transferer_et_rechercher(self):
        self._ecrire_env(envoi="direct")
        auto_rep = base.creer_autorisation("PF-2", "mail", "mail:repondre")
        connecteur.repondre_mail("INBOX:10", ["claire@partenaire.test"], [], "<p>Merci</p>", autorisation=auto_rep)
        raw_sent = self.faux_smtp.envoyes[-1][2]
        self.assertIn(b"In-Reply-To: <m1@partenaire.test>", raw_sent)

        # Transfert avec vérification stricte des pièces d'origine
        auto_tr = base.creer_autorisation("PF-3", "mail", "mail:transferer")
        with self.assertRaises(base.ErreurPiecesEcart):
            connecteur.transferer_mail("INBOX:10", ["marc@partenaire.test"], [], "<p>FYI</p>",
                                       autorisation=auto_tr, pieces_origine=[])
        r_tr = connecteur.transferer_mail(
            "INBOX:10", ["marc@partenaire.test"], [], "<p>FYI</p>",
            autorisation=auto_tr, pieces_origine=[{"nom": "contrat.pdf", "taille": 16}],
        )
        self.assertEqual(r_tr["http"], 200)

        # Recherche & retrouver_mail
        self.assertEqual(len(connecteur.chercher_mails("contrat")), 2)
        self.assertEqual(connecteur.retrouver_mail("<m1@partenaire.test>"), [{"id": "INBOX:10"}])

    # ------------------------------------------------------------ visum#140
    def _boite(self, *uids):
        return {str(u): _faire_mail("claire@partenaire.test", "camille@exemple.test", "Mail %d" % u, "x",
                                    mid="<u%d@partenaire.test>" % u) for u in uids}

    def _passe(self, curseurs, top=3):
        r = connecteur.collecter(curseurs, {"top_mails": top})
        return sorted(m["ref_message"] for m in r["messages"]), r

    def test_un_mail_ancien_n_est_jamais_presente_comme_nouveau(self):
        self.faux_imap = FauxIMAP({"INBOX": self._boite(*range(1, 11)), "Sent": {}})
        lus, r = self._passe({})
        self.assertEqual(lus, ["INBOX:10", "INBOX:8", "INBOX:9"])
        for _ in range(3):
            lus, r = self._passe(r["curseurs"])
            self.assertEqual(lus, [])
        self.faux_imap.boites["INBOX"].update(self._boite(11, 12, 13, 14, 15))      # plus que le plafond d'une passe
        lus, r = self._passe(r["curseurs"])
        self.assertEqual(lus, ["INBOX:11", "INBOX:12", "INBOX:13"])
        lus, r = self._passe(r["curseurs"])
        self.assertEqual(lus, ["INBOX:14", "INBOX:15"])

    def test_boite_vide_puis_premier_mail(self):
        self.faux_imap = FauxIMAP({"INBOX": {}, "Sent": {}})
        _, r = self._passe({})
        self.faux_imap.boites["INBOX"].update(self._boite(1))
        self.assertEqual(self._passe(r["curseurs"])[0], ["INBOX:1"])

    def test_un_mail_en_echec_est_relu(self):
        self.faux_imap = FauxIMAP({"INBOX": self._boite(1), "Sent": {}})
        _, r = self._passe({})
        self.faux_imap.boites["INBOX"].update(self._boite(2, 3))
        _, r = self._passe(r["curseurs"])
        r["curseurs"]["mails_vus"].remove("INBOX:2")          # ce que fait la collecte quand l'écriture échoue
        self.assertEqual(self._passe(r["curseurs"])[0], ["INBOX:2"])

    def test_dossier_decouvert_plus_tard_ou_injoignable(self):
        self.faux_imap = FauxIMAP({"INBOX": self._boite(1)})
        _, r = self._passe({})
        self.faux_imap.boites["Sent"] = self._boite(5, 6)
        lus, r = self._passe(r["curseurs"])
        self.assertEqual(lus, [])
        inbox = self.faux_imap.boites.pop("INBOX")
        _, r = self._passe(r["curseurs"])
        self.faux_imap.boites["INBOX"] = dict(inbox, **self._boite(2))
        self.assertEqual(self._passe(r["curseurs"])[0], ["INBOX:2"])

    def test_dossier_renumerote_par_le_serveur(self):
        self.faux_imap = FauxIMAP({"INBOX": self._boite(8, 9), "Sent": {}})
        self.faux_imap.response = lambda code: (code, [b"7"])
        lus, r = self._passe({})
        self.assertEqual(lus, ["INBOX;UIDVALIDITY=7:8", "INBOX;UIDVALIDITY=7:9"])
        self.assertEqual(connecteur.lire_mail(lus[0])["ref_message"], lus[0])
        self.faux_imap.boites["INBOX"] = self._boite(8, 9, 10)
        self.faux_imap.response = lambda code: (code, [b"8"])
        with self.assertRaises(base.ErreurConnecteur) as cm:        # cet UID désigne maintenant un autre mail
            connecteur.lire_mail(lus[0])
        self.assertTrue(connecteur.id_perime(cm.exception))
        lus, r = self._passe(r["curseurs"])
        self.assertEqual(lus, [])
        self.assertTrue(any("INBOX" in a for a in r["avertissements"]))
        self.faux_imap.boites["INBOX"].update(self._boite(11))
        self.assertEqual(self._passe(r["curseurs"])[0], ["INBOX;UIDVALIDITY=8:11"])

    def _envoyer_refus(self, sendmail):
        self._ecrire_env(envoi="direct")
        self.faux_smtp.sendmail = sendmail
        return connecteur.creer_mail(["claire@partenaire.test"], ["marc@partenaire.test"], "Sujet", "<p>OK</p>",
                                     autorisation=base.creer_autorisation("PF-9", "mail", "mail:creer"))

    def test_refus_partiel_est_un_envoi(self):
        r = self._envoyer_refus(lambda *a: {"marc@partenaire.test": (550, b"unknown")})
        self.assertEqual((r["http"], r["destinataires_refuses"]), (200, ["marc@partenaire.test"]))

    def test_refus_total_est_un_echec_certain(self):
        def refuser(*_a):
            raise smtplib.SMTPRecipientsRefused({"claire@partenaire.test": (550, b"unknown")})
        with self.assertRaises(base.ErreurConnecteur) as cm:
            self._envoyer_refus(refuser)
        self.assertNotIsInstance(cm.exception, base.ErreurEnvoiIncertain)

    def test_coupure_reste_incertaine(self):
        def couper(*_a):
            raise smtplib.SMTPServerDisconnected("x")
        with self.assertRaises(base.ErreurEnvoiIncertain):
            self._envoyer_refus(couper)

    def test_statut_du_mail_d_origine(self):
        from assistant import services_mail as sm
        self.assertEqual(sm.statut_apres_envoi(4, "repondre", [])[0], "envoye")
        self.assertEqual(sm.statut_apres_envoi(4, "repondre", ["marc@partenaire.test"])[0], "a_repondre")

    def test_domaine_interne(self):
        self.assertIsNone(analyse.domaine_interne("user@fastmail.com"))
        self.assertIsNone(analyse.domaine_interne("user@proton.me"))
        self.assertEqual(analyse.domaine_interne("camille@exemple.test"), "exemple.test")


if __name__ == "__main__":
    unittest.main()
