"""Qualifications put off with `--qualify-later` (#321): pure rules and the service over a fake data layer. No database."""
import contextlib
import os
import unittest
from unittest import mock

from assistant import connecteurs, i18n, paroles, services_agenda as sa, services_envoi as se, services_etat
from assistant import services_preflight as sp, services_qualification as sq, services_reaction as sre, services_vues, sortie
from assistant.noyau import agenda as ag, conversations as conv, depot, qualification as qual, regles

T0 = "2026-12-12T10:00:00Z"

BLOC = {"personnes_a_qualifier": [{"personne_id": 5, "identifiant": "nadia@example.com", "nom": "Nadia Test"}],
        "sujet_a_cadrer": {"nom": "New plan", "proposition_pre_remplie": {"slug": "new-plan"}}}


class Base:
    """The few reads and writes of the service, over plain lists. Also stands for the connection (`execute`)."""

    def __init__(self):
        self.dettes, self.topics, self.identities, self.writes = [], [], {}, 0
        self.people = {5: self.person(5, "nadia-test")}
        self.trust, self.facts = {}, {}

    @staticmethod
    def person(pid, slug):
        return {"id": pid, "slug": slug, "nature": "humain", "est_titulaire": 0, "archive_le": None,
                "fusionnee_dans_id": None}

    def qualify(self, pid):
        self.trust[pid] = "moyenne"
        self.facts[pid] = [{"attribut": "lien_titulaire", "valeur": "colleague"}]

    def inserer(self, _con, table, row, **_kw):
        assert table == "qualification_differee"
        self.writes += 1
        self.dettes.append(dict(row, id=len(self.dettes) + 1, levee_le=None))
        return len(self.dettes)

    def execute(self, sql, params=()):
        assert sql.startswith("UPDATE qualification_differee"), sql
        self.writes += 1
        send, lifted, rid = params
        self.dettes[rid - 1].update(envoi_id=send, levee_le=lifted)

    def un(self, _con, sql, params=()):
        if "COUNT(DISTINCT envoi_id)" in sql:
            pid, ident = params
            return {"n": len({d["envoi_id"] for d in self.dettes if d["type"] == "personne" and d["envoi_id"] is not None
                              and ((pid is not None and d["personne_id"] == pid)
                                   or d["identifiant"].lower() == ident.lower())})}
        if "FROM qualification_differee" in sql:
            return next(({"id": d["id"]} for d in self.dettes
                         if d["preflight_id"] == params[0] and d["envoi_id"] is None), None)
        if "FROM identite" in sql:
            pid = self.identities.get(params[0].lower())
            return {"personne_id": pid} if pid else None
        if "FROM personne" in sql:
            if "slug=?" in sql:
                return next(({"id": p["id"]} for p in self.people.values() if p["slug"] == params[0]), None)
            return self.people.get(params[0])
        if "FROM v_index" in sql:
            return None
        if "FROM confiance" in sql:
            level = self.trust.get(params[0])
            return {"niveau": level} if level else None
        raise AssertionError(sql)

    def tous(self, _con, sql, params=()):
        if "envoi_id IS NOT NULL AND levee_le IS NULL" in sql:
            return [dict(d) for d in self.dettes if d["envoi_id"] is not None and d["levee_le"] is None]
        if "FROM qualification_differee" in sql:
            return [dict(d) for d in self.dettes if d["preflight_id"] == params[0] and d["envoi_id"] is None]
        if "FROM sujet" in sql:
            return list(self.topics)
        if "FROM fait_personne" in sql:
            return self.facts.get(params[0], [])
        raise AssertionError(sql)


class Ctx:
    def __init__(self):
        self.warnings = []

    def avertir(self, text):
        self.warnings.append(text)


class Case(unittest.TestCase):
    def setUp(self):
        self.base, self.ctx = Base(), Ctx()
        patches = contextlib.ExitStack()
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(patches.close)
        patches.enter_context(mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"}))
        for name in ("un", "tous", "inserer"):
            patches.enter_context(mock.patch.object(depot, name, side_effect=getattr(self.base, name)))
        i18n.reinitialiser()

    def open(self, pf, block=BLOC):
        return sq.enregistrer_ouverture(self.base, pf, block, 1, T0)

    def send(self, pf, send_id):
        return sq.attacher_envoi(self.base, self.ctx, pf, send_id, T0)

    def owed(self):
        return sq.dettes_actives(self.base)


class TestLifecycle(Case):
    def test_nothing_is_shown_before_the_send(self):
        self.open(1)
        self.assertEqual(len(self.base.dettes), 2)
        self.assertIsNone(self.owed())

    def test_the_first_send_reminds_and_stays_owed(self):
        self.open(1)
        reminder = self.send(1, 40)
        out = sortie.traduire({"qualification_differee": reminder})["deferred_qualification"]
        self.assertEqual(out["contacts"][0]["person_id"], 5)
        self.assertFalse(out["contacts"][0]["repeated"])
        self.assertIn("topics", out)
        self.assertIn("person trust nadia-test --level medium --reason", out["reminder"])
        self.assertIn("person fact nadia-test --attribute owner_link", out["reminder"])
        self.assertIn("topic set new-plan", out["reminder"])
        self.assertEqual(self.ctx.warnings, [out["reminder"]])
        writes = self.base.writes
        self.assertEqual(len(self.owed()["contacts"]), 1)
        self.assertEqual(self.base.writes, writes)

    def test_a_second_send_to_the_same_contact_is_repeated(self):
        self.open(1)
        self.send(1, 40)
        self.open(2)
        self.assertEqual(sq.usages_precedents_contact(self.base, 5, "nadia@example.com"), 1)
        reminder = self.send(2, 41)
        self.assertEqual((reminder["contacts"][0]["occurrences"], reminder["contacts"][0]["repeated"]), (2, True))
        self.assertIn("REPEATED", reminder["rappel"])
        self.assertTrue(self.owed()["contacts"][0]["repeated"])

    def test_qualified_before_the_send_leaves_no_reminder(self):
        self.open(1, {"personnes_a_qualifier": BLOC["personnes_a_qualifier"]})
        self.base.qualify(5)
        self.assertIsNone(self.send(1, 40))
        self.assertEqual(self.base.dettes[0]["levee_le"], T0)
        self.assertEqual(self.ctx.warnings, [])

    def test_a_preflight_without_deferral_adds_nothing(self):
        self.assertIsNone(self.send(9, 40))
        self.assertEqual(self.base.writes, 0)

    def test_trust_alone_is_not_enough_then_the_fact_and_the_topic_settle_it(self):
        self.open(1)
        self.send(1, 40)
        self.base.trust[5] = "moyenne"
        self.assertIn("contacts", self.owed())
        self.base.qualify(5)
        self.assertNotIn("contacts", self.owed())
        self.base.topics.append({"slug": "new-plan", "libelle": "Another caption"})
        self.assertIsNone(self.owed())

    def test_a_merge_into_a_qualified_person_settles_it(self):
        self.open(1, {"personnes_a_qualifier": BLOC["personnes_a_qualifier"]})
        self.send(1, 40)
        self.base.people[6] = Base.person(6, "nadia")
        self.base.people[5]["fusionnee_dans_id"] = 6
        self.base.qualify(6)
        self.assertIsNone(self.owed())

    def test_an_address_without_record_is_found_by_its_identity_later(self):
        self.open(1, {"personnes_a_qualifier": [{"personne_id": None, "identifiant": "New@example.com", "nom": "New"}]})
        self.send(1, 40)
        self.assertEqual(self.owed()["contacts"][0]["identifiant"], "New@example.com")
        self.base.people[7] = Base.person(7, "new")
        self.base.identities["new@example.com"] = 7
        self.base.qualify(7)
        self.assertIsNone(self.owed())


class TestPure(unittest.TestCase):
    def test_no_repeated_rows(self):
        twice = {"personnes_a_qualifier": BLOC["personnes_a_qualifier"] * 2}
        self.assertEqual(len(qual.extraire_dettes_bloc(twice, 1)), 1)
        self.assertEqual(qual.extraire_dettes_bloc(None), [])
        self.assertIsNone(qual.construire_rappel_envoi([], {}))
        self.assertIsNone(qual.resumer_dettes_actives([]))


class TestScreens(Case):
    def owed_after_a_send(self):
        self.open(1)
        self.send(1, 40)
        return self.owed()

    def test_brief_today(self):
        day = {"derniere_collecte": [], "maintenant": "2026-12-12T11:00+01:00", "consigne": "-", "points": [], "regles": [],
               "en_entier": "-"}
        self.assertNotIn("Deferred qualifications", "\n".join(services_vues._texte_jour(day)))
        text = "\n".join(services_vues._texte_jour(dict(day, qualification_differee=self.owed_after_a_send())))
        self.assertIn("Deferred qualifications", text)
        self.assertIn("person trust nadia-test", text)

    def test_to_handle(self):
        view = {"conversations": {conv.A_CONFIRMER: 0, conv.A_LIRE: 0}, "total": 0, "dossiers_en_attente": 0,
                "qualification_differee": self.owed_after_a_send()}
        text = "\n".join(services_etat.texte_a_traiter(view, T0))
        self.assertIn("deferred qualifications", text)
        self.assertIn("topic set new-plan", text)


class TestOtherConsumers(unittest.TestCase):
    """A reaction and a calendar write consume a pre-flight too: both tie what it put off to their send."""

    PF = {"id": 3, "engagement": "non", "cree_le": "2026-12-12T09:55:00Z"}

    def run_with(self, patches, call):
        @contextlib.contextmanager
        def tx(_con):
            yield

        with contextlib.ExitStack() as stack:
            owed = stack.enter_context(mock.patch.object(sq, "attacher_envoi", return_value={"rappel": "owed"}))
            for patch in (mock.patch.object(depot, "transaction", tx), mock.patch.object(depot, "un", return_value=None),
                          mock.patch.object(depot, "tous", return_value=[]), mock.patch.object(depot, "historiser"),
                          mock.patch.object(depot, "inserer", return_value=40),
                          mock.patch.object(depot, "reglage", return_value="0"),
                          mock.patch.object(paroles, "verification", return_value="none"),
                          mock.patch.object(sp, "verifier", return_value=(self.PF, [])),
                          mock.patch.object(sp, "engagement_du_mandat", return_value=False),
                          mock.patch.object(sp, "consommer"), mock.patch.object(sp, "autorisation_envoi"),
                          mock.patch.object(se, "_journaliser"),
                          mock.patch.object(se, "_chemin_journal", return_value="writes.log"), *patches):
                stack.enter_context(patch)
            con = mock.MagicMock()
            ctx = mock.MagicMock(conf=None, par="assistant")
            ctx.maintenant.return_value = T0
            result = call(con, ctx)
        owed.assert_called_once_with(con, ctx, 3, 40, T0)
        self.assertEqual(sortie.traduire(result)["deferred_qualification"], {"reminder": "owed"})

    def test_reaction(self):
        message = {"id": 5, "recu_le": "2026-12-12T08:00:00Z", "ref_message": "msg-1"}
        channel = {"id": 1, "type": "chat_1a1", "ref_externe": "chat-1", "systeme": "m365", "titre": "Nadia"}
        connector = mock.MagicMock()
        connector.reagir.return_value = {"http": 204}
        self.run_with(
            [mock.patch.object(sre.registre, "capacite", return_value=lambda r: r),
             mock.patch.object(se, "_connecteur", return_value=connector),
             mock.patch.object(se, "_message", return_value=(message, channel)),
             mock.patch.object(se, "_mode", return_value={"envoi": "proposition", "mandat_id": None,
                                                          "regle_mode_id": None, "explication": []}),
             mock.patch.object(se, "_garde", return_value=([], [])),
             mock.patch.object(se, "membres_du_chat", return_value=([], [])),
             mock.patch.object(regles, "controler_reaction", return_value=[]),
             mock.patch.object(sre, "controles_locaux_reaction", return_value=[]),
             mock.patch.object(sre.sr, "interlocuteurs", return_value=[]),
             mock.patch.object(sre.pfl, "etat_effectif", return_value="confirme"),
             mock.patch.object(sp, "controle_bouge", return_value={"refus": [], "nouveaux": []})],
            lambda con, ctx: sre.cmd_reagir(con, {"message": 5, "reaction": "like", "preflight": "PF-3"}, ctx))

    def test_calendar_answer(self):
        event = {"id": 8, "ref_evenement": "evt-1", "compte_id": None, "canal_id": None, "sujet": "Sync",
                 "debut": "2026-12-13T09:00:00Z"}
        channel = {"id": 2, "compte_id": None, "espace_id": None, "systeme": "m365"}
        analysis = {"engagement": {"requis": "non", "raison": ""}, "presents": [], "alertes": [], "engages": [],
                    "leves": []}
        mode = {"envoi": "proposition", "marque": "ninja", "regle_mode_id": None, "mandat_id": None, "explication": []}

        @contextlib.contextmanager
        def account(_cfg):
            yield

        self.run_with(
            [mock.patch.object(sa, "trouver_evenement", return_value=event),
             mock.patch.object(connecteurs, "compte_de_objet", return_value=("m365", None)),
             mock.patch.object(connecteurs, "avec_compte", account),
             mock.patch.object(se, "_connecteur", return_value=mock.MagicMock(NOM="m365")),
             mock.patch.object(sa, "canal_agenda", return_value=channel),
             mock.patch.object(sa, "analyse_action", return_value=analysis),
             mock.patch.object(sa, "pids_pour_le_mode", return_value=[]),
             mock.patch.object(sp, "_mode", return_value=mode),
             mock.patch.object(ag, "mode_agenda", return_value=mode),
             mock.patch.object(ag, "texte_operation", return_value="accept evt-1"),
             mock.patch.object(regles, "controler_agenda", return_value=[]),
             mock.patch.object(sa, "_requete_prevue", return_value={}),
             mock.patch.object(sa, "_appeler", return_value={"http": 202}),
             mock.patch.object(sa, "_maj_locale")],
            lambda con, ctx: sa._ecriture(con, {"evenement": 8, "reponse": "accept", "preflight": "PF-3"}, ctx,
                                          "repondre"))


if __name__ == "__main__":
    unittest.main()
