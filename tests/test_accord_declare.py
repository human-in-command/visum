"""Tests purs de l'accord du titulaire : déclaré par défaut (`[approval] verify = none`), vérifié en option
(`notes`, `bridge`). Ni base, ni pont, ni connecteur : une connexion factice enregistre ce qui serait écrit."""
import configparser
import os
import unittest
from unittest import mock

from assistant import config, paroles, services_accueil, services_envoi as se, services_rule
from assistant.cli import Contexte
from assistant.erreurs import ErreurUsage, Refus
from assistant.noyau import mail as mp, regles


def conf(verify=None, **reglages):
    c = configparser.ConfigParser()
    c.read_dict(config.DEFAUTS)
    if verify is not None:
        c.set("approval", "verify", verify)
    for cle, val in reglages.items():
        section, nom = cle.split("__")
        c.set(section, nom, val)
    return c


def ctx(verify=None, **reglages):
    return Contexte(conf(verify, **reglages))


class Piege:
    """Connexion qui échoue à tout usage : prouve qu'on n'y touche pas."""

    def __getattr__(self, nom):
        raise AssertionError("usage interdit : %s" % nom)


class ConEnregistree:
    """Connexion factice : garde chaque `execute` et rend un curseur dont `lastrowid` vaut 41."""

    def __init__(self):
        self.appels = []

    def execute(self, sql, params=()):
        self.appels.append((sql, tuple(params)))
        return mock.Mock(lastrowid=41)


class ConLecture:
    """Connexion factice qui répond aux lectures (première ligne dont le fragment SQL figure dans la requête) et garde
    toute écriture dans `ecritures` : un dry run doit la laisser vide."""

    def __init__(self, lignes=()):
        self.lignes = list(lignes)
        self.ecritures = []

    def execute(self, sql, params=()):
        if not sql.lstrip().upper().startswith("SELECT"):
            self.ecritures.append(sql)
            return mock.Mock(lastrowid=41)
        ligne = next((dict(l) for fragment, l in self.lignes if fragment in sql), None)
        return mock.Mock(fetchone=mock.Mock(return_value=ligne))


def en(langue):
    return mock.patch.dict(os.environ, {"VISUM_LANG": langue})


DECLAREE = {"id": 41, "canal_fil": -1, "canal_msg": 3, "citation": "oral, 07/12", "statut_verif": "non_verifiee",
            "source": "declaree"}
VERIFIEE = {"id": 9, "canal_fil": 0, "canal_msg": 108, "statut_verif": "verifiee", "source": "notes",
            "ref_externe": "108", "dite_le": "2026-12-07T09:00:00Z"}


class TestReglage(unittest.TestCase):
    def test_defaut_none(self):
        self.assertEqual(config.DEFAUTS["approval"]["verify"], "none")
        self.assertEqual(paroles.verification(conf()), "none")
        vide = configparser.ConfigParser()        # section absente : défaut aussi
        self.assertEqual(paroles.verification(vide), "none")

    def test_valeurs(self):
        for v in ("none", "notes", "bridge"):
            self.assertEqual(paroles.verification(conf(v)), v)
        self.assertEqual(paroles.verification(conf(" Bridge ")), "bridge")

    def test_valeur_inconnue_refusee(self):
        with self.assertRaises(ErreurUsage) as e:
            paroles.verification(conf("oui"))
        self.assertEqual(e.exception.code_erreur, "config_invalide")


class TestDeclaree(unittest.TestCase):
    def test_vide_refuse_avant_toute_ecriture(self):
        for ref in (None, "", "   ", "\n\t"):
            with self.assertRaises(Refus) as e:
                paroles.exiger(Piege(), ctx(), ref)
            self.assertEqual(e.exception.code, "parole_absente")

    def test_texte_libre_enregistre_tel_quel(self):
        for ref in ("fil 12 msg 34", "oral, 07/12", "notes 42", "  au téléphone : « vas-y »  "):
            con = ConEnregistree()
            self.assertEqual(paroles.exiger(con, ctx(), ref), 41)
            self.assertEqual(len(con.appels), 1)            # une ligne, rien d'autre : ni lecture, ni pont
            sql, params = con.appels[0]
            self.assertEqual(sql, paroles.SQL_DECLARER)
            self.assertEqual(params, (-1, ref, "declaree", -1))

    def test_ligne_declaree(self):
        sql = paroles.SQL_DECLARER
        self.assertTrue(sql.startswith("INSERT INTO parole (canal_fil, canal_msg, citation, statut_verif, source)"))
        self.assertIn("'non_verifiee'", sql)                # jamais marquée vérifiée
        self.assertIn("MAX(canal_msg)", sql)                # numéro suivant, dans la même instruction

    def test_fil_non_lu_par_le_pont(self):
        """Même avec un pont configuré, `none` ne lit rien : la référence est un texte."""
        c = ctx(None, notification__mode="bridge", bridge__cmd="/bin/false", bridge__owner_channel="10",
                bridge__owner_author="owner@example.com")
        with mock.patch("assistant.pont.read", side_effect=AssertionError("pont lu")):
            self.assertEqual(paroles.exiger(ConEnregistree(), c, "fil 12 msg 7"), 41)

    def test_mode_verifie_inchange(self):
        """`notes` / `bridge` : un texte libre reste illisible, refusé avant toute écriture."""
        for v in ("notes", "bridge"):
            with self.assertRaises(Refus) as e:
                paroles.exiger(Piege(), ctx(v), "oral, 07/12")
            self.assertEqual(e.exception.code, "parole_absente")
            with self.assertRaises(Refus):
                paroles.exiger(Piege(), ctx(v), "")

    def test_verify_notes(self):
        """`notes` : une référence de fil est refusée ; `approval verify` (vérification explicite) ne lit pas ce réglage."""
        with en("en"):
            with self.assertRaises(Refus) as e:
                paroles.exiger(Piege(), ctx("notes", notification__mode="bridge"), "fil 10 msg 45")
            self.assertEqual(e.exception.code, "parole_hors_mode")
            self.assertIn("verify = notes", e.exception.raison)
            with self.assertRaises(Refus) as e:          # sans pont : le refus habituel, pas celui de `verify = notes`
                paroles.exiger_verifiee(Piege(), ctx("notes"), "fil 10 msg 45")
            self.assertEqual(e.exception.code, "parole_hors_mode")
            self.assertNotIn("verify = notes", e.exception.raison)

    def test_libelle_et_trace(self):
        with en("en"):
            self.assertEqual(paroles.libelle(DECLAREE), "declared: oral, 07/12")
            ligne = se.ligne_journal("2026-12-07T10:00:00Z", "mail-envoi", "Camille", paroles.libelle(DECLAREE), "x")
            self.assertEqual(ligne.split("\t")[3], "declared: oral, 07/12")
        with en("fr"):
            self.assertEqual(paroles.libelle(DECLAREE), "déclarée : oral, 07/12")
        self.assertTrue(paroles.est_declaree(DECLAREE))
        self.assertFalse(paroles.est_declaree(VERIFIEE))
        self.assertFalse(paroles.est_declaree(None))

    def test_accueil_sans_mention_non_verifiee(self):
        ligne = {"parole_id": 41, "parole_source": "declaree", "parole_fil": -1, "parole_msg": 3,
                 "parole_citation": "oral, 07/12", "parole_statut": "non_verifiee"}
        with en("en"):
            self.assertEqual(services_rule.source_parole(ligne), "declared: oral, 07/12")
            pont = {"parole_id": 2, "parole_source": "bridge", "parole_fil": 10, "parole_msg": 4,
                    "parole_statut": "non_verifiee"}
            self.assertEqual(services_rule.source_parole(pont), "thread 10 msg 4 (not verified)")


PONT = {"notification__mode": "bridge", "bridge__cmd": "/bin/false", "bridge__owner_channel": "10",
        "bridge__owner_author": "owner@example.com"}
MESSAGE_PONT = {"channel": "10", "author": {"handle": "owner@example.com"}, "text": "vas-y",
                "created_at": "2026-12-07T09:00:00Z"}
NOTE = ("FROM message WHERE id=", {"id": 108, "canal_id": 3, "ref_message": "108", "de_titulaire": 1,
                                    "corps_texte": "ok pour l'envoi", "recu_le": "2026-12-07T09:00:00Z"})
CANAL_NOTES = ("FROM canal WHERE id=", {"type": "notes"})


class TestDryRun(unittest.TestCase):
    """`--dry-run` vérifie l'accord sans rien enregistrer, dans les deux modes ; hors dry run, rien ne change."""

    def test_declare_rien_enregistre(self):
        ligne = paroles.exiger_ligne(Piege(), ctx(), "oral, 07/12", simuler=True)      # la base n'est pas touchée
        self.assertIsNone(ligne["id"])
        self.assertEqual((ligne["citation"], ligne["source"], ligne["statut_verif"]),
                         ("oral, 07/12", "declaree", "non_verifiee"))
        self.assertTrue(regles.parole_acceptee(ligne, "none"))
        with en("en"):
            self.assertEqual(paroles.libelle(ligne), "declared: oral, 07/12")
        for vide in (None, "", "  "):
            with self.assertRaises(Refus) as e:
                paroles.exiger_ligne(Piege(), ctx(), vide, simuler=True)
            self.assertEqual(e.exception.code, "parole_absente")

    def test_declare_enregistre_hors_dry_run(self):
        con = ConLecture([("FROM parole WHERE id=", DECLAREE)])
        self.assertEqual(paroles.exiger_ligne(con, ctx(), "oral, 07/12")["id"], 41)
        self.assertEqual(con.ecritures, [paroles.SQL_DECLARER])

    def test_notes_verifiee_sans_ecrire(self):
        for v in ("notes", "bridge"):
            con = ConLecture([NOTE, CANAL_NOTES])
            ligne = paroles.exiger_ligne(con, ctx(v), "notes 108", simuler=True)
            self.assertEqual(con.ecritures, [], v)
            self.assertEqual((ligne["id"], ligne["statut_verif"], ligne["source"]), (None, "verifiee", "notes"))
            self.assertTrue(regles.parole_acceptee(ligne, v))
        con = ConLecture([NOTE, CANAL_NOTES, ("FROM parole WHERE id=", VERIFIEE)])
        self.assertEqual(paroles.exiger_ligne(con, ctx("notes"), "notes 108")["id"], 9)   # hors dry run : stockée
        self.assertEqual(len(con.ecritures), 1)

    def test_notes_refusee_sans_ecrire(self):
        con = ConLecture([NOTE, ("FROM canal WHERE id=", {"type": "chat"})])
        with self.assertRaises(Refus) as e:
            paroles.exiger_ligne(con, ctx("notes"), "notes 108", simuler=True)
        self.assertEqual(e.exception.code, "auteur_faux")
        self.assertEqual(con.ecritures, [])

    def test_pont_lu_mais_rien_mis_en_cache(self):
        with mock.patch("assistant.pont.read", return_value=MESSAGE_PONT) as lu:
            con = ConLecture()
            ligne = paroles.exiger_ligne(con, ctx("bridge", **PONT), "fil 10 msg 45", simuler=True)
        lu.assert_called_once()                              # la vérification a bien lieu
        self.assertEqual(con.ecritures, [])                  # mais rien n'est mis en cache
        self.assertEqual((ligne["id"], ligne["statut_verif"], ligne["canal_fil"], ligne["canal_msg"]),
                         (None, "verifiee", 10, 45))

    def test_pont_ligne_existante_non_modifiee(self):
        ancienne = {"id": 5, "canal_fil": 10, "canal_msg": 45, "statut_verif": "non_verifiee", "source": "bridge"}
        with mock.patch("assistant.pont.read", return_value=MESSAGE_PONT):
            con = ConLecture([("FROM parole WHERE canal_fil=", ancienne)])
            ligne = paroles.exiger_ligne(con, ctx("bridge", **PONT), "fil 10 msg 45", simuler=True)
            self.assertEqual(con.ecritures, [])          # pas d'UPDATE
            self.assertEqual((ligne["id"], ligne["statut_verif"]), (5, "verifiee"))
            hors = ConLecture([("FROM parole WHERE canal_fil=", ancienne),
                               ("FROM parole WHERE id=", dict(ancienne, statut_verif="verifiee"))])
            paroles.exiger_ligne(hors, ctx("bridge", **PONT), "fil 10 msg 45")
            self.assertEqual(len(hors.ecritures), 1)     # hors dry run : l'UPDATE habituel

    def test_pont_auteur_faux_sans_ecrire(self):
        with mock.patch("assistant.pont.read", return_value=dict(MESSAGE_PONT, author={"handle": "agent"})):
            con = ConLecture()
            with self.assertRaises(Refus) as e:
                paroles.exiger_ligne(con, ctx("bridge", **PONT), "fil 10 msg 45", simuler=True)
        self.assertEqual(e.exception.code, "auteur_faux")
        self.assertEqual(con.ecritures, [])

    def test_canal_externe(self):
        """Un canal de parole enregistré par un connecteur : avec `stocker`, il vérifie sans écrire ; sans, il sert
        toujours hors dry run mais refuse un dry run plutôt que d'écrire."""
        appels = []

        def avec(con, ctx_, ref, stocker=True):
            appels.append(stocker)
            return {"id": None if not stocker else 7, "statut_verif": "verifiee", "source": "sms"}

        try:
            paroles.enregistrer_canal_parole("sms", avec, analyser=lambda t: t[4:] if t.startswith("sms ") else None)
            self.assertIsNone(paroles.exiger_ligne(Piege(), ctx("notes"), "sms 3", simuler=True)["id"])
            self.assertEqual(appels, [False])
            paroles.enregistrer_canal_parole("sms", lambda con, ctx_, ref: {"id": 7},
                                             analyser=lambda t: t[4:] if t.startswith("sms ") else None)
            self.assertEqual(paroles.exiger(Piege(), ctx("notes"), "sms 3"), 7)
            with self.assertRaises(ErreurUsage):
                paroles.exiger_ligne(Piege(), ctx("notes"), "sms 3", simuler=True)
        finally:
            paroles.retirer_canal_parole("sms")

    def test_surcharge_de_marque(self):
        """`send|chat --mark ninja --dry-run` : l'accord est contrôlé, rien n'est lu ni écrit en base."""
        args = {"marque": "ninja", "parole": "oral, 07/12", "simuler": True}
        self.assertEqual(se.surcharge_marque(Piege(), ctx(), args, "marquee"), ("ninja", [], None))
        choisie, refus, pid = se.surcharge_marque(Piege(), ctx(), dict(args, parole=" "), "marquee")
        self.assertEqual(codes(refus), ["parole_absente"])
        con = ConLecture([("FROM parole WHERE id=", DECLAREE)])
        self.assertEqual(se.surcharge_marque(con, ctx(), dict(args, simuler=False), "marquee"), ("ninja", [], 41))
        self.assertEqual(con.ecritures, [paroles.SQL_DECLARER])


class TestAcceptee(unittest.TestCase):
    def test_matrice(self):
        for v in ("none", "notes", "bridge", None):
            self.assertTrue(regles.parole_acceptee(VERIFIEE, v), v)
            self.assertFalse(regles.parole_acceptee(None, v), v)
        self.assertTrue(regles.parole_acceptee(DECLAREE, "none"))
        for v in ("notes", "bridge", None):            # mode vérifié, ou mode non dit : un accord déclaré ne vaut pas
            self.assertFalse(regles.parole_acceptee(DECLAREE, v), v)
        for statut in ("non_verifiee", "introuvable", "auteur_faux"):   # une parole non déclarée reste à vérifier
            self.assertFalse(regles.parole_acceptee({"statut_verif": statut, "source": "bridge"}, "none"))

    def test_mandat(self):
        m = {"parole_statut": "non_verifiee", "parole_source": "declaree"}
        self.assertTrue(regles.mandat_parole_acceptee(m, "none"))
        self.assertFalse(regles.mandat_parole_acceptee(m, "bridge"))
        self.assertTrue(regles.mandat_parole_acceptee({"parole_statut": "verifiee"}, "notes"))


def codes(refus):
    return [r["code"] for r in refus]


def mode(envoi="proposition"):
    return {"envoi": envoi, "marque": "ninja", "regle_mode_id": 4}


class TestControles(unittest.TestCase):
    PROP = {"etat": "decidee", "reponse": "valide_tel_quel"}
    MANDAT = {"etat": "actif", "parole_id": 41, "parole_statut": "non_verifiee", "parole_source": "declaree"}

    def envoi(self, verification, **plus):
        d = {"mode": mode(), "type_cible": "chat", "proposition": self.PROP, "parole": DECLAREE, "texte": "Oui",
             "verification": verification}
        d.update(plus)
        return codes(regles.controler_envoi(d))

    def test_envoi_sur_proposition(self):
        self.assertEqual(self.envoi("none"), [])
        self.assertEqual(self.envoi("bridge"), ["parole_non_verifiee"])
        self.assertEqual(self.envoi(None), ["parole_non_verifiee"])
        self.assertEqual(self.envoi("none", parole=None), ["parole_non_verifiee"])

    def test_envoi_auto_sous_mandat(self):
        auto = {"mode": mode("auto"), "proposition": None, "parole": None, "mandat": self.MANDAT}
        self.assertEqual(self.envoi("none", **auto), [])
        self.assertEqual(self.envoi("notes", **auto), ["mandat_parole_non_verifiee"])

    def test_interrupteur(self):
        """Interrupteur coupé : le titulaire qui a décidé lui-même passe, sur accord déclaré en `none` seulement."""
        self.assertEqual(self.envoi("none", mode=mode("auto"), auto_suspendu=True), [])
        self.assertEqual(self.envoi("bridge", mode=mode("auto"), auto_suspendu=True),
                         ["auto_suspendu", "mandat_inactif", "mandat_sans_parole"])

    def test_reaction_et_agenda(self):
        for controler in (regles.controler_reaction, regles.controler_agenda):
            d = {"mode": mode(), "parole": DECLAREE, "type_cible": "chat", "membres_vus": ["a@example.com"],
                 "membres_attendus": ["a@example.com"]}
            self.assertEqual(codes(controler(dict(d, verification="none"))), [], controler.__name__)
            self.assertEqual(codes(controler(dict(d, verification="bridge"))), ["parole_non_verifiee"])
            auto = dict(d, mode=mode("auto"), parole=None, mandat=self.MANDAT)
            self.assertEqual(codes(controler(dict(auto, verification="none"))), [])
            self.assertEqual(codes(controler(dict(auto, verification="notes"))), ["mandat_parole_non_verifiee"])

    def test_mail(self):
        d = {"operation": "repondre", "mode": mode(), "parole": DECLAREE, "destinataires": {"to": ["a@example.com"]}}
        self.assertEqual(codes(mp.controler_mail(dict(d, verification="none"))), [])
        self.assertIn("parole_non_verifiee", codes(mp.controler_mail(dict(d, verification="bridge"))))
        self.assertEqual(codes(mp.controler_mail(dict(d, verification="none", proposition=self.PROP))), [])

    def test_liaison_sans_fil(self):
        """Un accord déclaré n'a ni fil ni date : seul son usage unique se contrôle (une ligne par déclaration)."""
        self.assertEqual(mp.refus_parole_mail(DECLAREE, "10", False), [])
        self.assertEqual(codes(mp.refus_parole_mail(DECLAREE, "10", True)), ["parole_deja_utilisee"])
        self.assertEqual(paroles.refus_liaison_decision(DECLAREE, "10", False, "2026-12-07T10:00:00Z"), [])
        self.assertEqual(codes(paroles.refus_liaison_decision(DECLAREE, "10", True, "2026-12-07T10:00:00Z")), ["parole_deja_utilisee"])
        self.assertEqual(paroles.refus_liaison_surcharge(DECLAREE, "10", False), [])
        self.assertEqual(codes(paroles.refus_liaison_surcharge(DECLAREE, None, True)), ["parole_deja_utilisee"])


class TestAccordVide(unittest.TestCase):
    """Un `--approval` donné vide ou blanc : un seul `approval_missing`, jamais confondu avec un `--approval` absent."""

    def test_donnee(self):
        self.assertFalse(paroles.donnee(None))
        for ref in ("", "   ", "\t", "oral"):
            self.assertTrue(paroles.donnee(ref), repr(ref))

    def test_reaction_et_agenda_un_seul_refus(self):
        for controler in (regles.controler_reaction, regles.controler_agenda):
            d = {"mode": mode(), "parole": None, "type_cible": "chat", "membres_vus": ["a@example.com"],
                 "membres_attendus": ["a@example.com"], "verification": "none"}
            self.assertEqual(codes(controler(d)), ["parole_absente"], controler.__name__)     # absent : inchangé
            self.assertEqual(codes(controler(dict(d, parole_refusee=True))), [], controler.__name__)

    def test_mail_pas_de_proposition_absente(self):
        d = {"operation": "repondre", "mode": mode(), "parole": None, "destinataires": {"to": ["a@example.com"]},
             "verification": "none"}
        self.assertEqual(codes(mp.controler_mail(d)), ["proposition_absente"])                 # absent : inchangé
        self.assertEqual(codes(mp.controler_mail(dict(d, parole_refusee=True))), [])
        auto = dict(d, mode=mode("auto"), parole_refusee=True)          # le mail n'est jamais automatique : dit
        self.assertEqual(codes(mp.controler_mail(auto)), ["mail_auto_interdit"])

    def test_porte_puis_regles(self):
        """Ce que composent `react`, `agenda` et `mail` : le refus de la porte, puis les règles averties."""
        for v, ref in (("none", "   "), ("none", ""), ("notes", "  ")):
            with self.assertRaises(Refus) as e:
                paroles.exiger_ligne(Piege(), ctx(v), ref, simuler=True)
            refus = e.exception.refus
            d = {"mode": mode(), "parole": None, "parole_refusee": True, "type_cible": "chat",
                 "membres_vus": ["a@example.com"], "membres_attendus": ["a@example.com"], "verification": v}
            for total in (refus + regles.controler_reaction(d), refus + regles.controler_agenda(d),
                          refus + mp.controler_mail(dict(d, operation="repondre",
                                                         destinataires={"to": ["a@example.com"]}))):
                self.assertEqual(codes(total), ["parole_absente"], (v, ref))

    def test_coupe_circuit_jamais_bloque(self):
        """`auto suspend` : seule exception, un --approval vide est ignoré (avertissement) ; le coupe-circuit coupe."""
        from assistant import services_regles as sr
        for ref, attendu, averti in ((None, None, False), ("  ", None, True), ("", None, True), ("oral", 41, False)):
            c = ctx()
            with mock.patch.object(sr.depot, "poser_reglage") as poser, \
                    mock.patch.object(sr, "_etat_auto", return_value={}):
                sr.cmd_auto_suspendre(ConLecture(), {"parole": ref}, c)
            poser.assert_called_once()
            self.assertEqual(poser.call_args.args[1:3], ("auto_suspendu", "1"), repr(ref))
            self.assertEqual(poser.call_args.kwargs["parole_id"], attendu, repr(ref))
            self.assertEqual(bool(c.avertissements), averti, repr(ref))

    def test_parole_facultative_vide_refusee(self):
        from assistant import services_memoire
        self.assertIsNone(services_memoire._parole(Piege(), ctx(), None))               # absente : aucune parole
        for ref in ("", "  "):
            with self.assertRaises(Refus) as e:
                services_memoire._parole(Piege(), ctx(), ref)
            self.assertEqual(e.exception.code, "parole_absente")


class TestAccueilEtAides(unittest.TestCase):
    def test_ligne_du_mode(self):
        for langue in ("en", "fr"):
            with en(langue):
                for v in ("none", "notes", "bridge"):
                    ligne = services_accueil.ligne_accord(conf(v))
                    self.assertTrue(ligne.startswith(v + " — "), (langue, ligne))
                    self.assertNotIn("\n", ligne)
                self.assertEqual(services_accueil.ligne_accord(conf()), services_accueil.ligne_accord(conf("none")))
        with self.assertRaises(ErreurUsage):
            services_accueil.ligne_accord(conf("oui"))

    def test_cle_publique(self):
        from assistant import i18n
        self.assertEqual(i18n.nom_en("keys", "verification_accord"), "approval_verify")

    def test_aides_de_approval(self):
        """Toute aide de `--approval` dit « où et quand » le titulaire a dit oui, jamais le seul « fil N msg M »."""
        from assistant import cli, i18n
        vues = []
        for nom, c in cli.charger_commandes().items():
            for spec in c.get("args", []):
                drapeaux = (spec[0],) if isinstance(spec[0], str) else spec[0]
                if "--parole" not in drapeaux:
                    continue
                for langue, attendu in (("en", "where and when"), ("fr", "où et quand")):
                    aide = i18n.t_arg(drapeaux, spec[1].get("help"), langue_cible=langue, commande=nom)
                    if aide:
                        vues.append(nom)
                        self.assertIn(attendu, aide, (nom, langue, aide))
        for nom in ("envoyer", "reagir", "mail repondre", "agenda creer", "proposition decider"):
            self.assertIn(nom, vues)


if __name__ == "__main__":
    unittest.main()
