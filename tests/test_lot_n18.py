"""Tests purs du lot N18 : le réveil attend le calme d'une discussion, « la discussion a bougé », `proposer` vise
la fin de la rafale. Ni base (même en mémoire), ni réseau, ni horloge réelle."""
import unittest
from datetime import datetime, timedelta, timezone

from assistant.noyau import preflight as pf, regles, temps

def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`)."""
    return __import__("unittest.mock").mock.patch.dict(__import__("os").environ, {"VISUM_LANG": "fr"})(fn)


T0 = datetime(2026, 10, 16, 16, 0, 0, tzinfo=timezone.utc)      # 18h00 Paris, un vendredi, dans le créneau


def iso(secondes=0, base=T0):
    return temps.vers_utc_iso(base + timedelta(seconds=secondes))


def etat(maintenant, **kw):
    e = {"maintenant": maintenant, "messages_nouveaux": [], "reveil_ouvert": None, "reveil_titulaire_ouvert": None,
         "point_du_jour": None, "hors_creneau": False, "calme_min": regles.CALME_MIN,
         "en_attente_pour_point": {"non_urgents": 0, "relances_dues": 0, "mandats_proposes": 0, "comptes_rendus": 0},
         "sante": {"collecte_echecs_consecutifs": 0, "jeton_valide": True, "signe_refuse": False,
                   "derniere_alerte_sante": None}}
    e.update(kw)
    return e


def info(id, s, canal=1, **kw):
    m = {"id": id, "canal_id": canal, "canal_type": "chat_1a1", "urgence": "aucune", "couvert_par_mandat_auto": False,
         "sujet_a_cadrer": False, "message_entrant": True, "recu_le": iso(s), "de_titulaire": False}
    m.update(kw)
    return m


def raf(canal, *paires):
    return {canal: [{"id": i, "recu_le": iso(s)} for i, s in paires]}


class TestDoitReporter(unittest.TestCase):
    def test_calme_atteint_libere(self):
        self.assertFalse(regles.doit_reporter(iso(0), None, iso(120)))
        self.assertFalse(regles.doit_reporter(iso(0), None, iso(600)))

    def test_pas_encore_calme_reporte_une_premiere_fois(self):
        self.assertTrue(regles.doit_reporter(iso(0), None, iso(119)))
        self.assertTrue(regles.doit_reporter(iso(100), None, iso(110)))

    def test_rafale_qui_continue_reste_reportee_jusqu_a_4_min(self):
        self.assertTrue(regles.doit_reporter(iso(230), iso(100), iso(239)))     # report vieux de 139 s, message vieux de 9 s

    def test_second_report_interdit_a_4_min(self):
        self.assertFalse(regles.doit_reporter(iso(339), iso(100), iso(340)))    # report vieux de 4 min pile, discussion qui bouge
        self.assertFalse(regles.doit_reporter(iso(399), iso(100), iso(400)))

    def test_passe_suivante_du_timer_libere_toujours(self):
        # report à T+100 ; la passe suivante (5 min après) a lieu à T+400 : même si un message vient d'arriver
        self.assertFalse(regles.doit_reporter(iso(399), iso(100), iso(400)))


class TestPlanifierCalme(unittest.TestCase):
    def test_deja_vus_comptes_pas_repetes(self):       # visum#175
        rafales = raf(1, (1, -600), (2, -500), (3, 0))
        rafales[1][0]["vu"] = rafales[1][1]["vu"] = True
        r = regles.planifier(etat(iso(200), messages_nouveaux=[info(3, 0)], rafales=rafales))["reveils"][0]
        self.assertEqual(r["message_ids"], [3])
        self.assertIn("2", r["detail"])
        rafales[1][2]["vu"] = True                      # a candidate is always carried
        r = regles.planifier(etat(iso(200), messages_nouveaux=[info(3, 0)], rafales=rafales))["reveils"][0]
        self.assertEqual(r["message_ids"], [3])

    def test_trois_messages_en_90_s_passe_1_reporte(self):
        msgs = [info(1, 0), info(2, 45), info(3, 90)]
        plan = regles.planifier(etat(iso(100), messages_nouveaux=msgs, rafales=raf(1, (1, 0), (2, 45), (3, 90))))
        self.assertEqual(plan["reveils"], [])
        self.assertEqual(len(plan["reportes"]), 1)
        self.assertEqual(plan["reportes"][0]["message_ids"], [1, 2, 3])
        self.assertEqual(plan["reportes"][0]["reporte_le"], iso(100))

    def test_passe_2_emet_un_seul_reveil_qui_lie_les_trois(self):
        reportes = [dict(info(i, s), reporte_le=iso(100)) for i, s in ((1, 0), (2, 45), (3, 90))]
        plan = regles.planifier(etat(iso(400), messages_reportes=reportes, rafales=raf(1, (1, 0), (2, 45), (3, 90))))
        self.assertEqual(plan["reportes"], [])
        self.assertEqual([(r["motif"], r["message_ids"]) for r in plan["reveils"]], [("message_entrant", [1, 2, 3])])

    def test_quatrieme_message_a_la_passe_2_n_empeche_pas_l_emission(self):
        reportes = [dict(info(i, s), reporte_le=iso(100)) for i, s in ((1, 0), (2, 45), (3, 90))]
        e = etat(iso(400), messages_reportes=reportes, messages_nouveaux=[info(4, 395)],
                 rafales=raf(1, (1, 0), (2, 45), (3, 90), (4, 395)))
        plan = regles.planifier(e)
        self.assertEqual(plan["reportes"], [])
        self.assertEqual(plan["reveils"][0]["message_ids"], [1, 2, 3, 4])

    def test_boucle_15_s_calme_suffit(self):
        # report à T+100 ; 20 s plus tard rien de neuf, mais le calme n'est pas atteint : on attend ; à T+211 il l'est
        reportes = [dict(info(1, 90), reporte_le=iso(100))]
        e = lambda n: etat(iso(n), messages_reportes=reportes, rafales=raf(1, (1, 90)))
        self.assertEqual(regles.planifier(e(120))["reveils"], [])
        self.assertEqual(len(regles.planifier(e(120))["reportes"]), 1)
        self.assertEqual(regles.planifier(e(210))["reveils"][0]["message_ids"], [1])

    def test_un_nouveau_message_ne_prolonge_pas_le_report(self):
        # le groupe a été reporté à T+100 ; un message frais arrive à T+330 : au plus tard à T+340 il part quand même
        reportes = [dict(info(1, 90), reporte_le=iso(100))]
        e = etat(iso(340), messages_reportes=reportes, messages_nouveaux=[info(2, 335)],
                 rafales=raf(1, (1, 90), (2, 335)))
        self.assertEqual(regles.planifier(e)["reveils"][0]["message_ids"], [1, 2])

    def test_message_isole_et_calme_part_tout_de_suite(self):
        plan = regles.planifier(etat(iso(200), messages_nouveaux=[info(1, 0)], rafales=raf(1, (1, 0))))
        self.assertEqual(plan["reportes"], [])
        self.assertEqual(plan["reveils"][0]["message_ids"], [1])

    def test_notes_de_titulaire_jamais_reporte(self):
        m = info(9, 99, canal=7, canal_type="notes", de_titulaire=True, notes_titulaire=True, message_entrant=False)
        plan = regles.planifier(etat(iso(100), messages_nouveaux=[m]))
        self.assertEqual([(r["motif"], r["message_ids"]) for r in plan["reveils"]], [("titulaire", [9])])
        self.assertEqual(plan["reportes"], [])

    def test_notes_titulaire_part_alors_que_la_discussion_d_autrui_attend(self):
        notes = info(9, 99, canal=7, canal_type="notes", de_titulaire=True, notes_titulaire=True, message_entrant=False)
        plan = regles.planifier(etat(iso(100), messages_nouveaux=[notes, info(1, 95)], rafales=raf(1, (1, 95))))
        self.assertEqual([r["motif"] for r in plan["reveils"]], ["titulaire"])
        self.assertEqual(len(plan["reportes"]), 1)

    def test_regroupement_depuis_la_derniere_reponse(self):
        # 2 anciens messages d'autrui encore `nouveau` (non concernés par un réveil) + 1 neuf : le réveil lie les trois
        e = etat(iso(300), messages_nouveaux=[info(7, 0)], rafales=raf(1, (5, -4000), (6, -3000), (7, 0)))
        self.assertEqual(regles.planifier(e)["reveils"][0]["message_ids"], [5, 6, 7])

    def test_urgence_regroupee_et_reportee_de_la_meme_facon(self):
        msgs = [info(1, 0, message_entrant=False, urgence="immediate"), info(2, 30)]
        e = etat(iso(60), messages_nouveaux=msgs, rafales=raf(1, (1, 0), (2, 30)))
        self.assertEqual(regles.planifier(e)["reveils"], [])
        e2 = etat(iso(400), messages_reportes=[dict(m, reporte_le=iso(60)) for m in msgs], rafales=raf(1, (1, 0), (2, 30)))
        r = regles.planifier(e2)["reveils"]
        self.assertEqual([(x["motif"], x["message_ids"]) for x in r], [("urgent", [1, 2])])

    def test_motif_le_plus_prioritaire_du_groupe(self):
        msgs = [info(1, 0, couvert_par_mandat_auto=True), info(2, 1, urgence="immediate"), info(3, 2)]
        r = regles.planifier(etat(iso(400), messages_nouveaux=msgs, rafales=raf(1, (1, 0), (2, 1), (3, 2))))["reveils"]
        self.assertEqual([x["motif"] for x in r], ["canal_auto"])
        self.assertEqual(r[0]["message_ids"], [1, 2, 3])

    def test_deux_discussions_sont_independantes(self):
        e = etat(iso(130), messages_nouveaux=[info(1, 0, canal=1), info(2, 125, canal=2)],
                 rafales={**raf(1, (1, 0)), **raf(2, (2, 125))})
        plan = regles.planifier(e)
        self.assertEqual([r["message_ids"] for r in plan["reveils"]], [[1]])
        self.assertEqual([r["canal_id"] for r in plan["reportes"]], [2])

    def test_hors_creneau_inchange(self):
        e = etat(iso(10), hors_creneau=True, messages_nouveaux=[info(1, 0)], rafales=raf(1, (1, 0)))
        self.assertEqual(regles.planifier(e), {"reveils": [], "reportes": []})

    def test_sans_calme_min_comportement_historique(self):
        e = etat(iso(1), messages_nouveaux=[info(1, 0)])
        e.pop("calme_min")
        self.assertEqual(regles.planifier_reveils(e)[0]["message_ids"], [1])

    def test_planifier_reveils_garde_sa_forme(self):
        e = etat(iso(400), messages_nouveaux=[info(1, 0)], rafales=raf(1, (1, 0)))
        self.assertIsInstance(regles.planifier_reveils(e), list)

    def test_message_sans_motif_ne_reveille_pas_seul(self):
        e = etat(iso(400), messages_nouveaux=[info(1, 0, message_entrant=False)], rafales=raf(1, (1, 0)))
        self.assertEqual(regles.planifier(e), {"reveils": [], "reportes": []})


def msg(id, s, emetteur="autrui", statut="nouveau", auteur=5, de_titulaire=0):
    return {"id": id, "recu_le": iso(s), "emetteur": emetteur, "statut": statut, "auteur_personne_id": auteur,
            "de_titulaire": de_titulaire}


class TestRafale(unittest.TestCase):
    def test_depuis_la_derniere_reponse_de_titulaire(self):
        ms = [msg(1, 0), msg(2, 10, "titulaire", "clos", None, 1), msg(3, 20), msg(4, 30)]
        self.assertEqual(regles.rafale(ms), [3, 4])

    def test_la_reponse_de_l_agent_coupe_aussi(self):
        for e in ("assistant", "assistant_presume"):
            self.assertEqual(regles.rafale([msg(1, 0), msg(2, 5, e, "clos", None), msg(3, 9)]), [3], e)

    def test_statuts_actifs_seulement(self):
        ms = [msg(1, 0, statut="clos"), msg(2, 1, statut="a_lire"), msg(3, 2, statut="a_repondre"), msg(4, 3, statut="ignore"),
              msg(5, 4)]
        self.assertEqual(regles.rafale(ms), [2, 3, 5])
        self.assertEqual(regles.rafale(ms, statuts=None), [1, 2, 3, 4, 5])

    def test_ordre_quelconque_et_egalite_departagee_par_id(self):
        self.assertEqual(regles.rafale([msg(3, 5), msg(1, 0), msg(2, 5)]), [1, 2, 3])

    def test_emetteur_absent_de_titulaire(self):
        ms = [msg(1, 0), dict(msg(2, 5, emetteur=None), de_titulaire=1), msg(3, 9)]
        self.assertEqual(regles.rafale(ms), [3])

    def test_rafale_d_une_personne_dans_un_groupe(self):
        ms = [msg(1, 0, auteur=5), msg(2, 1, auteur=6), msg(3, 2, auteur=5)]
        self.assertEqual(regles.rafale(ms, auteur_personne_id=5), [1, 3])

    def test_discussion_sans_message(self):
        self.assertEqual(regles.rafale([]), [])


class TestCibleProposition(unittest.TestCase):
    def test_vise_le_dernier_de_la_rafale_de_la_meme_personne(self):
        ms = [msg(1, 0), msg(2, 1), msg(3, 2)]
        self.assertEqual(regles.cible_proposition(1, ms), (3, [1, 2]))
        self.assertEqual(regles.cible_proposition(2, ms), (3, [1, 2]))

    def test_deja_le_dernier(self):
        self.assertEqual(regles.cible_proposition(3, [msg(1, 0), msg(2, 1), msg(3, 2)]), (3, [1, 2]))
        self.assertEqual(regles.cible_proposition(1, [msg(1, 0)]), (1, []))

    def test_exact_desactive_le_rattachement(self):
        self.assertEqual(regles.cible_proposition(1, [msg(1, 0), msg(2, 1)], exact=True), (1, []))

    def test_message_anterieur_a_une_reponse_de_titulaire_reste_tel_quel(self):
        ms = [msg(1, 0), msg(2, 5, "titulaire", "clos", None, 1), msg(3, 9)]
        self.assertEqual(regles.cible_proposition(1, ms), (1, []))

    def test_autre_personne_dans_un_groupe_ne_compte_pas(self):
        ms = [msg(1, 0, auteur=5), msg(2, 1, auteur=6), msg(3, 2, auteur=5), msg(4, 3, auteur=6)]
        self.assertEqual(regles.cible_proposition(1, ms), (3, [1]))
        self.assertEqual(regles.cible_proposition(2, ms), (4, [2]))

    def test_auteur_inconnu_jamais_rattache(self):
        ms = [msg(1, 0, auteur=None), msg(2, 1, auteur=None)]
        self.assertEqual(regles.cible_proposition(1, ms), (1, []))

    def test_message_de_titulaire_jamais_rattache(self):
        ms = [msg(1, 0, "titulaire", "clos", None, 1), msg(2, 1)]
        self.assertEqual(regles.cible_proposition(1, ms), (1, []))

    def test_message_inconnu(self):
        self.assertEqual(regles.cible_proposition(99, [msg(1, 0)]), (99, []))

    def test_statut_propose_ne_sort_pas_de_la_rafale(self):
        ms = [msg(1, 0, statut="propose"), msg(2, 1)]
        self.assertEqual(regles.cible_proposition(1, ms), (2, [1]))


def graph(gid, s, de_titulaire=False, texte="bonjour"):
    return {"ref_message": gid, "recu_le": iso(s), "de_titulaire": de_titulaire, "auteur_nom": "Gaspard", "corps_texte": texte}


OUVERTURE = iso(0)


class TestMessagesAMontrer(unittest.TestCase):
    def test_autrui_recu_apres_l_ouverture(self):
        r = pf.messages_a_montrer([graph("a", 30), graph("b", -60)], {"a": iso(40), "b": iso(-50)}, OUVERTURE)
        self.assertEqual([m["ref_message"] for m in r], ["a"])

    def test_jamais_titulaire_ni_l_agent(self):
        self.assertEqual(pf.messages_a_montrer([graph("a", 30, de_titulaire=True)], {}, OUVERTURE), [])

    def test_absent_de_la_base(self):
        r = pf.messages_a_montrer([graph("a", -20)], {}, OUVERTURE)
        self.assertEqual([m["ref_message"] for m in r], ["a"])

    def test_recu_avant_mais_collecte_apres_l_ouverture(self):
        r = pf.messages_a_montrer([graph("a", -20)], {"a": iso(15)}, OUVERTURE)
        self.assertEqual([m["ref_message"] for m in r], ["a"])

    def test_deja_en_base_avant_l_ouverture_n_est_pas_nouveau(self):
        self.assertEqual(pf.messages_a_montrer([graph("a", -20)], {"a": iso(-15)}, OUVERTURE), [])

    def test_deja_montre_exclu(self):
        self.assertEqual(pf.messages_a_montrer([graph("a", 30)], {"a": iso(31)}, OUVERTURE, vus=["a"]), [])

    def test_instant_exact_n_est_pas_apres(self):
        self.assertEqual(pf.messages_a_montrer([graph("a", 0)], {"a": iso(-1)}, OUVERTURE), [])

    def test_ordre_chronologique(self):
        r = pf.messages_a_montrer([graph("b", 50), graph("a", 20)], {}, OUVERTURE)
        self.assertEqual([m["ref_message"] for m in r], ["a", "b"])

    def test_depuis_pour_relecture_recule_de_10_min(self):
        self.assertEqual(pf.depuis_pour_relecture(OUVERTURE), iso(-600))


class TestDecisionBouge(unittest.TestCase):
    N = [graph("a", 30)]

    def test_rien_de_nouveau_rien_a_reconfirmer(self):
        self.assertEqual(pf.decision_bouge(False, []), "ok")

    def test_nouveaux_messages_a_montrer(self):
        self.assertEqual(pf.decision_bouge(False, self.N), "montrer")
        self.assertEqual(pf.decision_bouge(True, self.N), "montrer")

    def test_montres_mais_pas_reconfirme(self):
        self.assertEqual(pf.decision_bouge(True, []), "reconfirmer")

    def test_simulation_n_exige_rien(self):
        self.assertEqual(pf.decision_bouge(True, self.N, simule=True), "ok")
        self.assertEqual(pf.decision_bouge(False, self.N, simule=True), "ok")


class TestTitulaireAEcrit(unittest.TestCase):
    def ids(self, messages, envoyes=()):
        return [m["ref_message"] for m in pf.messages_du_titulaire(messages, OUVERTURE, envoyes)]

    def test_seulement_le_titulaire_apres_l_ouverture(self):
        self.assertEqual(self.ids([graph("c", 50, True), graph("a", 30, True), graph("b", 40), graph("d", -5, True),
                                   graph("e", 0, True)]), ["a", "c"])

    def test_jamais_les_messages_de_l_application(self):
        self.assertEqual(self.ids([graph("a", 30, True), graph("b", 40, True, "🤖 Assistant\nbonjour")], {"a"}), [])

    def test_exige_un_nouveau_preflight(self):
        t = [graph("t", 30, True)]
        self.assertEqual(pf.decision_bouge(False, [], du_titulaire=t), "nouveau_preflight")
        self.assertEqual(pf.decision_bouge(True, [graph("a", 30)], du_titulaire=t), "nouveau_preflight")
        self.assertEqual(pf.decision_bouge(False, [], simule=True, du_titulaire=t), "ok")

    def test_le_refus_montre_le_texte(self):
        montres = pf.presenter_nouveaux([graph("t", 30, True, "Je m'en occupe")], temps.paris_iso)
        for auto in (False, True):
            self.assertIn("Je m'en occupe", pf.raison_titulaire(montres, auto))
        self.assertIn("automatic", pf.raison_titulaire(montres, True))
        self.assertIn("after the message being answered", pf.raison_titulaire(montres, reponse_auto=True))


class TestReponseAutomatique(unittest.TestCase):
    """`controle_bouge` avec `reponse_a` (envoi automatique) : les lectures sont des doublures, aucune base."""

    def lancer(self, lus=(), en_base=(), agent=(), reponse_a=iso(-900), simule=False, erreur=None, auto=False,
               systeme="m365", type_="chat_groupe", averti=None):
        from unittest.mock import patch
        from assistant import connecteurs, services_preflight as sp

        class Conn:
            def lire_chat(self, _ref, _apres, _top):
                if erreur:
                    raise erreur
                return list(lus)

            def lire_conversation(self, ref, _apres):
                return self.lire_chat(ref, _apres, None)

        class Ctx:
            conf = None
            avertir = staticmethod((averti if averti is not None else []).append)
            maintenant = staticmethod(lambda: iso(60))

        def tous(_con, sql, _params=()):
            if "FROM envoi" in sql:
                return [{"ref_message": g} for g in agent]
            if "canal_id=?" in sql:
                return list(en_base)
            return []
        canal = {"id": 1, "type": type_, "systeme": systeme, "ref_externe": "c"}
        ligne = {"id": 1, "canal_id": 1, "cree_le": OUVERTURE, "mode": {"envoi": "auto"}, "a_reconfirmer": 0}
        with patch.object(sp.depot, "un", return_value=canal), patch.object(sp.depot, "tous", side_effect=tous), \
                patch.object(sp.registre, "systeme", return_value="m365"), \
                patch.object(sp, "noter_montres"), \
                patch.object(connecteurs, "source_du_canal", return_value=(Conn(), None)):
            return sp.controle_bouge(None, Ctx, ligne, OUVERTURE, simule, reponse_a, auto)

    def test_mail_d_un_autre_connecteur(self):
        """The conversation is read from its own account, whatever the default connector."""
        for nouveau, code in ((graph("a", 30), "discussion_a_bouge"), (graph("t", 30, True), "titulaire_a_ecrit")):
            r = self.lancer(lus=[nouveau], reponse_a=None, systeme="gmail", type_="conversation_mail")
            self.assertEqual([x["code"] for x in r["refus"]], [code])

    def test_relecture_impossible(self):
        for kw in ({}, {"reponse_a": None, "auto": True}, {"simule": True},
                   {"systeme": "gmail", "type_": "conversation_mail"}):
            r = self.lancer(erreur=OSError("x"), **kw)
            self.assertEqual(([x["code"] for x in r["refus"]], r["decision"]), (["discussion_non_relue"], "proposition"), kw)

    def test_relecture_impossible_envoi_valide(self):
        averti = []
        r = self.lancer(erreur=OSError("x"), reponse_a=None, averti=averti)
        self.assertEqual((r["refus"], r["decision"], len(averti)), ([], "ok", 1))

    def test_le_titulaire_a_ecrit_avant_le_preflight(self):
        for kw in ({"lus": [graph("t", -300, True)]}, {"en_base": [graph("t", -300, True)]},
                   {"en_base": [graph("t", -300, True)], "erreur": OSError("x")},
                   {"lus": [graph("t", -300, True)], "simule": True}):
            r = self.lancer(**kw)
            self.assertEqual([x["code"] for x in r["refus"]], ["titulaire_a_ecrit"], kw)
            self.assertEqual(r["decision"], "proposition")

    def test_source_et_base_ne_comptent_qu_une_fois(self):
        t = graph("t", -300, True)
        self.assertEqual(len(self.lancer(lus=[t], en_base=[t])["nouveaux"]), 1)

    def test_rien_a_refuser(self):
        t = graph("t", -300, True)
        for kw in ({"lus": [t], "agent": ["t"]}, {"en_base": [t], "agent": ["t"]},      # écrit par l'outil
                   {"lus": [graph("t", -1000, True)]},                                  # avant le message répondu
                   {"lus": [t], "reponse_a": None}):                                    # proposition validée
            self.assertEqual(self.lancer(**kw)["refus"], [], kw)


class TestPresentation(unittest.TestCase):
    def test_texte_entier_secrets_masques(self):
        m = graph("a", 30, texte="Voici : mot de passe : Tr0ub4dor&3 merci " + "y" * 3000)
        r = pf.presenter_nouveaux([m], temps.paris_iso)[0]
        self.assertNotIn("Tr0ub4dor", r["texte"])
        self.assertTrue(r["texte"].endswith("y" * 3000))      # entier : rien coupé sous la borne
        self.assertFalse(r["tronque"])

    @_en_francais
    def test_borne_de_securite_signalee(self):
        r = pf.presenter_nouveaux([graph("a", 30, texte="z" * 9000)], temps.paris_iso)[0]
        self.assertTrue(r["tronque"])
        self.assertIn("tronqué", r["texte"])
        self.assertLess(len(r["texte"]), 6200)

    def test_raison_contient_les_textes_et_la_consigne(self):
        montres = pf.presenter_nouveaux([graph("a", 30, texte="premier"), graph("b", 40, texte="second")], temps.paris_iso)
        t = pf.raison_bouge(montres)
        self.assertIn("premier", t)
        self.assertIn("second", t)
        self.assertIn("2 new message(s)", t)
        self.assertIn("Review them", t)

    def test_raison_a_reconfirmer_seule(self):
        self.assertIn("reconfirmed", pf.raison_bouge(None, True))


if __name__ == "__main__":
    unittest.main()
