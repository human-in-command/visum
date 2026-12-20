"""Deterministic SQLite fixtures of the parity harness, built on the fly in a temporary folder (never committed).

Five databases, each built once per harness run as a template, then copied afresh for every command line run against it
(a command may migrate or write its copy; the template never changes):

- `fresh`: an empty SQLite file (`PRAGMA user_version` = 0, no table), which the CLI migrates 0 -> BASE -> latest;
- `v0_3_2`: the schema Visum 0.3.2 shipped (`schema.MIGRATIONS[schema.BASE]`, numbered `VERSION_0_3_2`), holding the
  legacy rows the later migrations rework (cursors, urgency rules including a word rule, links, identities, decisions,
  lessons and their log, meeting decisions, learning signals);
- `v41_populated`: the latest schema, populated across every family (spaces and accounts, people, facts, aliases,
  topics, cases, channels and guards, messages, attachments, reactions, pre-flights in each of their five states with
  real hashes, proposals, approvals, mandates, mode rules, deliveries, wake-ups, events, follow-up rules, rules, wake-up
  paces, collection passes);
- `demo`: the trial database of `visum demo` (`assistant.demo.creer`), at the same fixed clock;
- `demo_moved`: the same, plus a message of Daniel in another conversation that arrives after any pre-flight a scenario
  opens (it carries a date far ahead): the conversation of a pre-flight for Daniel "moved" (#470).

Every row is invented: the people of `assistant/demo.py` (`PERSONNES`) or Nadia Essai, Claire Essai and Camille Dupont,
reserved domains (`.example`, `.test`) and opaque identifiers (`fx-msg-001`...). Every timestamp derives from
`FIXED_NOW`; the files are created `0600`, so that no command warns about their permissions.

`assistant` is imported inside the builders only: the harness isolates the process environment first.
"""
import json
import os
import shutil
import sqlite3
from datetime import datetime, timedelta, timezone
from pathlib import Path

FIXED_NOW = "2026-10-20T10:00:00Z"
FIXED_NOW_DT = datetime(2026, 10, 20, 10, 0, 0, tzinfo=timezone.utc)
NAMES = ("fresh", "v0_3_2", "v41_populated", "demo", "demo_moved")
DB_FILE = "visum.db"
FILE_MODE = 0o600

OWNER = ("nadia-essai", "Nadia Essai", "nadia.essai@fixture.example")
CLAIRE = ("claire-essai", "Claire Essai", "claire.essai@fixture.example")
CAMILLE = ("camille-dupont", "Camille Dupont", "camille.dupont@client.example")
DANIEL = ("daniel-okafor", "Daniel Okafor", "daniel.okafor@brightwater-foods.example")
PRIYA = ("priya-raman", "Priya Raman", "priya.raman@larkspur.example")


def at(**delta):
    """`FIXED_NOW` moved by a `timedelta` (UTC ISO 8601, the format SQLite stores). Pure."""
    return (FIXED_NOW_DT + timedelta(**delta)).strftime("%Y-%m-%dT%H:%M:%SZ")


def latest_version():
    """Number of the last migration of the chain: the `user_version` of a migrated database."""
    from assistant.noyau import schema
    return max(schema.MIGRATIONS)


# ---------------------------------------------------------------- files
def _create_empty(path):
    os.makedirs(os.path.dirname(path), mode=0o700, exist_ok=True)
    fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, FILE_MODE)
    os.close(fd)
    os.chmod(path, FILE_MODE)


def _connect(path):
    return sqlite3.connect(path, isolation_level=None)


def _settle(path):
    """Leave a single self-contained file: rollback journal, no `-wal` / `-shm` beside it, mode `0600`."""
    con = _connect(path)
    try:
        con.execute("PRAGMA journal_mode=DELETE")
    finally:
        con.close()
    for suffix in ("-wal", "-shm", "-journal"):
        if os.path.exists(path + suffix):
            os.remove(path + suffix)
    os.chmod(path, FILE_MODE)


def _check_foreign_keys(con, name):
    rows = con.execute("PRAGMA foreign_key_check").fetchall()
    if rows:
        raise RuntimeError("fixture %s: %d foreign key violations" % (name, len(rows)))


class _Writer:
    """INSERT of one row; `cree_le` defaults to `FIXED_NOW` (never SQLite's clock). An unknown column is an error."""

    def __init__(self, con):
        self.con = con
        self._columns = {}

    def __call__(self, table, **values):
        cols = self._columns.get(table)
        if cols is None:
            cols = self._columns[table] = {r[1] for r in self.con.execute('PRAGMA table_info("%s")' % table)}
        if "cree_le" in cols:
            values.setdefault("cree_le", FIXED_NOW)
        unknown = set(values) - cols
        if unknown:
            raise KeyError("fixture: unknown columns of %s: %s" % (table, ", ".join(sorted(unknown))))
        names = list(values)
        cur = self.con.execute('INSERT INTO "%s" (%s) VALUES (%s)' % (table, ", ".join(names), ", ".join("?" * len(names))),
                               [values[n] for n in names])
        return cur.lastrowid


# ---------------------------------------------------------------- fresh
def _build_fresh(path):
    _create_empty(path)


# ---------------------------------------------------------------- v0_3_2
def _build_v0_3_2(path):
    from assistant.noyau import schema
    _create_empty(path)
    con = _connect(path)
    try:
        con.execute("PRAGMA foreign_keys=OFF")
        con.execute("BEGIN")
        for statement in schema.instructions(schema.MIGRATIONS[schema.BASE]):
            con.execute(statement)
        con.execute("PRAGMA user_version=%d" % schema.VERSION_0_3_2)
        _legacy_rows(_Writer(con))
        con.execute("COMMIT")
        _check_foreign_keys(con, "v0_3_2")
    finally:
        con.close()
    _settle(path)


def _legacy_rows(w):
    """Rows of a 0.3.2 database (its columns only) that migrations 24 to 41 rework."""
    space = w("espace", slug="fx-pro", nom="Fixture Pro", categorie="pro", actif=1)
    account = w("compte", slug="fx-m365", espace_id=space, provider="m365", identifiant=OWNER[2],
                envoi_mode="brouillon", actif=1)
    w("compte", slug="fx-imap-old", espace_id=space, provider="imap", identifiant="nadia.essai@legacy.test",
      envoi_mode="brouillon", actif=0)

    people = {}
    for slug, name, address in (OWNER, CLAIRE, CAMILLE):
        people[slug] = w("personne", slug=slug, nom=name, categorie="titulaire" if slug == OWNER[0] else "collegue",
                         est_titulaire=1 if slug == OWNER[0] else 0)
        # recorded under the default system, with no account: migration 34 finds it from the messages
        w("identite", personne_id=people[slug], systeme="m365", type="mail", valeur=address, valide_du=at(days=-90),
          espace_id=space)
    owner, claire, camille = people[OWNER[0]], people[CLAIRE[0]], people[CAMILLE[0]]

    approval = w("parole", canal_fil=0, canal_msg=1, auteur="titulaire (notes)", dite_le=at(days=-30),
                 citation="Never commit a date without asking me.", statut_verif="verifiee", verifiee_le=at(days=-30),
                 source="notes", ref_externe="fx-parole-001")
    topic = w("sujet", slug="fx-dashboard", libelle="Fixture dashboard", perimetre="assistant",
              mots_cles="dashboard,status")

    notes = w("canal", systeme="m365", type="notes", ref_externe="48:notes", titre="Notes", compte_id=account,
              espace_id=space, outil="teams")
    chat = w("canal", systeme="m365", type="chat_1a1", ref_externe="fx-chat-001", titre="Camille Dupont",
             compte_id=account, espace_id=space, outil="teams")
    conversation = w("canal", systeme="m365", type="conversation_mail", ref_externe="fx-conv-001",
                     titre="Fixture renewal", compte_id=account, espace_id=space, outil="outlook")
    calendar = w("canal", systeme="m365", type="agenda", ref_externe="fx-agenda-001", titre="Calendar",
                 compte_id=account, espace_id=space, outil="outlook")
    for person, (_, name, address) in ((owner, OWNER), (camille, CAMILLE)):
        w("canal_membre", canal_id=chat, personne_id=person, mail=address, nom=name, vu_le=at(days=-10))

    w("message", canal_id=chat, ref_message="fx-msg-001", ref_conversation="fx-chat-001", auteur_personne_id=camille,
      auteur_nom=CAMILLE[1], auteur_mail=CAMILLE[2], recu_le=at(hours=-3),
      corps_texte="Could you send the dashboard status before Friday?", statut="a_repondre", sujet_id=topic,
      emetteur="autrui")
    w("message", canal_id=conversation, ref_message="fx-msg-002", ref_conversation="fx-conv-001",
      auteur_personne_id=claire, auteur_nom=CLAIRE[1], auteur_mail=CLAIRE[2], recu_le=at(hours=-20),
      objet="Fixture renewal", corps_texte="The renewal draft is attached.", statut="a_lire", emetteur="autrui")
    w("message", canal_id=notes, ref_message="fx-msg-003", auteur_personne_id=owner, auteur_nom=OWNER[1],
      auteur_mail=OWNER[2], de_titulaire=1, recu_le=at(days=-30), corps_texte="Never commit a date without asking me.",
      statut="clos", emetteur="titulaire")

    # migration 26: the legacy row (account 0) superseded by the active account's row goes; the other one stays
    w("curseur", systeme="m365", cle="delta-inbox", valeur="fx-cursor-legacy", maj_le=at(days=-40), compte_id=0)
    w("curseur", systeme="m365", cle="delta-inbox", valeur="fx-cursor-001", maj_le=at(days=-1), compte_id=account)
    w("curseur", systeme="imap", cle="uid-inbox", valeur="fx-cursor-002", maj_le=at(days=-40), compte_id=0)

    # migrations 30 and 32: copied into follow_rule; the word rules end there
    w("regle_urgence", type="personne", personne_id=camille, motif=CAMILLE[0], effet="reveil_immediat",
      parole_id=approval, valide_du=at(days=-30))
    w("regle_urgence", type="mot", motif="urgent", effet="point_suivant", valide_du=at(days=-30))
    w("regle_urgence", type="mot", motif="asap", effet="ignorer", valide_du=at(days=-60), valide_au=at(days=-45))

    # migration 31: an unknown system holding tickets becomes `tracker`; its exact duplicate goes
    w("lien", objet_table="sujet", objet_id=topic, systeme="legacy-tracker", type="ticket", valeur="fx-ticket-001")
    w("lien", objet_table="sujet", objet_id=topic, systeme="tracker", type="ticket", valeur="fx-ticket-001",
      libelle="Fixture ticket")
    w("lien", objet_table="sujet", objet_id=topic, systeme="legacy-bridge", type="question", valeur="fx-question-001")

    # migration 37: decisions and lessons become rules; a replaced lesson arrives removed
    log = w("journal", le=at(days=-20), type="lecon", titre="Fixture lesson", personne_id=claire, sujet_id=topic)
    w("journal_personne", journal_id=log, personne_id=camille)
    old_lesson = w("lecon", texte="Check the time zone before proposing a slot.", categorie="fuseau", journal_id=log,
                   statut="obsolete", obsolete_le=at(days=-10))
    new_lesson = w("lecon", texte="Check the time zone of every attendee before proposing a slot.",
                   categorie="fuseau", journal_id=log, parole_id=approval, statut="active")
    w("historique", table_nom="lecon", ligne_id=old_lesson, champ="obsolete", avant=None,
      apres="lecon:%d" % new_lesson, par="assistant", le=at(days=-10))
    first = w("decision", texte="Answer Camille within the day.", categorie="relation", portee_table="personne",
              portee_id=camille, parole_id=approval, dite_le=at(days=-50), valide_du=at(days=-50),
              valide_au=at(days=-30))
    w("decision", texte="Answer Camille within the day, never with a date.", categorie="relation",
      portee_table="canal", portee_id=chat, parole_id=approval, dite_le=at(days=-30), valide_du=at(days=-30),
      remplace_id=first)

    # migration 41: the meeting decisions table is made again, its rows kept
    event = w("evenement", ref_evenement="fx-evt-001", sujet="Fixture review", debut=at(days=1), fin=at(days=1, hours=1),
              organisateur_id=camille, organisateur_nom=CAMILLE[1], en_ligne=1, reponse_titulaire="notResponded",
              canal_id=calendar, compte_id=account, espace_id=space)
    w("evenement_participant", evenement_id=event, personne_id=owner, nom=OWNER[1], mail=OWNER[2], role="requis")
    w("reunion_decision", cle="fx-evt-001", evenement_id=event, decision="provisoire", source="assistant",
      valide_du=at(days=-5), valide_au=at(days=-2))
    w("reunion_decision", cle="fx-evt-001", evenement_id=event, decision="j_y_vais", source="dit_titulaire",
      parole_id=approval, valide_du=at(days=-2))

    # migration 39: the learning signals table is made again, its rows kept
    w("signal_apprentissage", cle="fx-signal-001", famille="confiance", etat="emis", emis_le=at(days=-3),
      maj_le=at(days=-3))
    w("reglage", cle="titulaire_nom", valeur=OWNER[1], maj_le=at(days=-90))


# ---------------------------------------------------------------- v41_populated
def _build_v41_populated(path):
    from assistant.noyau import depot
    _create_empty(path)
    con = _connect(path)
    try:
        depot.migrer(con)
        con.execute("PRAGMA foreign_keys=OFF")
        con.execute("BEGIN")
        _populated_rows(_Writer(con))
        # the defaults `depot.migrer` inserts carry the real clock: brought back to the fixed one
        con.execute("UPDATE reglage SET cree_le=?, maj_le=?", (FIXED_NOW, FIXED_NOW))
        con.execute("COMMIT")
        _check_foreign_keys(con, "v41_populated")
    finally:
        con.close()
    _settle(path)


def _populated_rows(w):
    from assistant.noyau import mail, preflight
    pro = w("espace", slug="fx-pro", nom="Fixture Pro", categorie="pro", actif=1)
    home = w("espace", slug="fx-perso", nom="Fixture Perso", categorie="perso", actif=1)
    m365 = w("compte", slug="fx-m365", espace_id=pro, provider="m365", identifiant=OWNER[2], envoi_mode="brouillon",
             actif=1)
    gmail = w("compte", slug="fx-gmail", espace_id=home, provider="gmail", identifiant="nadia.essai@perso.test",
              envoi_mode="direct", actif=1)

    people = {}
    for slug, name, address, category, job, organisation, account, space in (
            OWNER + ("titulaire", "Head of Delivery", "Fixture Corp", m365, pro),
            CLAIRE + ("collegue", "Data Engineer", "Fixture Corp", m365, pro),
            CAMILLE + ("client", "Operations Director", "Client Example", m365, pro),
            DANIEL + ("client", "Operations Director", "Brightwater Foods", m365, pro),
            PRIYA + ("externe", "Recruiter", "Larkspur Analytics", gmail, home)):
        people[slug] = w("personne", slug=slug, nom=name, categorie=category, est_titulaire=int(slug == OWNER[0]))
        w("identite", personne_id=people[slug], systeme="gmail" if account == gmail else "m365", type="mail",
          valeur=address, valide_du=at(days=-90), espace_id=space, compte_id=account)
        for attribute, value in (("fonction", job), ("organisation", organisation)):
            w("fait_personne", personne_id=people[slug], attribut=attribute, valeur=value, source="referentiel",
              valide_du=at(days=-90))
    owner, claire, camille, daniel, priya = (people[p[0]] for p in (OWNER, CLAIRE, CAMILLE, DANIEL, PRIYA))
    w("fait_personne", personne_id=camille, attribut="fonction", valeur="Operations Manager", source="observe",
      valide_du=at(days=-200), valide_au=at(days=-90))
    w("personne_alias", personne_id=claire, alias="Claire E.", alias_normalise="claire e.", origine="annuaire")
    w("personne_alias", personne_id=camille, alias="Camille D.", alias_normalise="camille d.", origine="signature")
    w("confiance", personne_id=camille, niveau="moyenne", raison="long-standing client contact", source="observe",
      valide_du=at(days=-60))
    w("confiance", personne_id=priya, niveau="a_qualifier", source="suppose", valide_du=at(days=-5))
    group = w("groupe", slug="fx-delivery", nom="Fixture delivery team")
    for person in (claire, daniel):
        w("groupe_membre", groupe_id=group, personne_id=person, valide_du=at(days=-60))
    # A group used by a mode rule, for `group member` refusal without approval.
    guard_group = w("groupe", slug="fx-guard", nom="Fixture guarded group")
    w("regle_mode", groupe_id=guard_group, envoi="auto", marque="marquee")

    approvals = [w("parole", canal_fil=0, canal_msg=n, auteur="titulaire (notes)", dite_le=at(days=-n),
                   citation=quote, statut_verif="verifiee", verifiee_le=at(days=-n), source="notes",
                   ref_externe="fx-parole-%03d" % n)
                 for n, quote in ((1, "OK for routine status replies to Camille."),
                                  (2, "Style with Camille: formal and short."),
                                  (3, "I will attend the fixture review."),
                                  (4, "Never commit a date without asking me."))]
    mandate_ok, style_ok, meeting_ok, rule_ok = approvals

    dashboard = w("sujet", slug="fx-dashboard", libelle="Fixture dashboard", perimetre="assistant",
                  mots_cles="dashboard,status", projet_tracker="fx-project")
    budget = w("sujet", slug="fx-budget", libelle="Fixture budget", perimetre="titulaire_seul", mots_cles="budget")
    w("sujet", slug="fx-recruiting", libelle="Fixture recruiting", perimetre="ne_pas_traiter",
      mots_cles="recruiting,job offer")
    w("personne_sujet", personne_id=camille, sujet_id=dashboard, role="sponsor", source="import",
      valide_du=at(days=-60))
    case = w("dossier", titre="Fixture renewal", sujet_id=dashboard, etat="attente_tiers", echeance=at(days=7),
             ouvert_le=at(days=-14))
    w("dossier_etat", dossier_id=case, etat="ouvert", le=at(days=-14), par="assistant")
    w("dossier_etat", dossier_id=case, etat="attente_tiers", le=at(days=-2), par="assistant",
      raison="waiting for the client's legal review")
    w("dossier_personne", dossier_id=case, personne_id=camille, role="client")
    w("note", objet_table="personne", objet_id=camille, texte="Prefers mails to chats.", auteur="titulaire",
      source="notes", valide_du=at(days=-30))

    # An external link on the fixture case, for `case unlink` success.
    w("lien", objet_table="dossier", objet_id=case, systeme="tracker", type="ticket", valeur="fx-issue-1",
      libelle="Fixture issue")

    def channel(account, space, type_, ref, title, tool):
        return w("canal", systeme="gmail" if account == gmail else "m365", type=type_, ref_externe=ref, titre=title,
                 compte_id=account, espace_id=space, outil=tool)
    notes = channel(m365, pro, "notes", "48:notes", "Notes", "teams")
    chat = channel(m365, pro, "chat_1a1", "fx-chat-001", "Camille Dupont", "teams")
    team = channel(m365, pro, "chat_groupe", "fx-chat-002", "Fixture delivery team", "teams")
    conversation = channel(m365, pro, "conversation_mail", "fx-conv-001", "Fixture renewal", "outlook")
    private = channel(gmail, home, "conversation_mail", "fx-conv-002", "An opportunity", "gmail")
    calendar = channel(m365, pro, "agenda", "fx-agenda-001", "Calendar", "outlook")
    for canal_id, members in ((chat, (OWNER, CAMILLE)), (team, (OWNER, CLAIRE, DANIEL))):
        for slug, name, address in members:
            w("canal_membre", canal_id=canal_id, personne_id=people[slug], mail=address, nom=name, vu_le=at(days=-10),
              ref_compte="fx-account-%s" % slug)
    w("canal_garde", canal_id=team, type="membres_exacts",
      valeur=",".join(sorted((OWNER[2], CLAIRE[2], DANIEL[2]))), parole_id=rule_ok, valide_du=at(days=-20))
    w("canal_garde", canal_id=team, type="terme_interdit", valeur="budget", parole_id=rule_ok,
      valide_du=at(days=-20))

    pass_m365 = w("passe", debut=at(minutes=-15), fin=at(minutes=-14), connecteur="m365", nouveaux=4, mode="reel",
                  compte_id=m365)
    w("passe", debut=at(minutes=-15), fin=at(minutes=-14), connecteur="gmail", nouveaux=1, mode="reel",
      compte_id=gmail)
    w("passe", debut=at(hours=-1), fin=at(hours=-1, seconds=30), connecteur="m365", nouveaux=0,
      erreurs="fixture: source unavailable", mode="reel", compte_id=m365)
    w("curseur", systeme="m365", cle="delta-inbox", valeur="fx-cursor-001", maj_le=at(minutes=-14), compte_id=m365)
    w("curseur", systeme="gmail", cle="history", valeur="fx-cursor-002", maj_le=at(minutes=-14), compte_id=gmail)

    sender_rule = w("follow_rule", axe="sender", personne_id=camille, niveau="follow", parole_id=rule_ok,
                    valide_du=at(days=-20))
    w("follow_rule", axe="domain", cible="larkspur.example", niveau="watch", valide_du=at(days=-20))
    w("follow_rule", axe="topic", sujet_id=budget, niveau="checkpoint", valide_du=at(days=-20))
    w("follow_rule", axe="conversation", canal_id=team, niveau="mute", valide_du=at(days=-20))
    w("follow_rule", axe="keyword", cible="asap", niveau="urgent", valide_du=at(days=-60), valide_au=at(days=-40))

    def message(canal_id, author, ref, received, text, **extra):
        slug, name, address = author
        values = dict(canal_id=canal_id, ref_message=ref, auteur_personne_id=people[slug], auteur_nom=name,
                      auteur_mail=address, de_titulaire=int(slug == OWNER[0]),
                      emetteur="titulaire" if slug == OWNER[0] else "autrui", recu_le=received, corps_texte=text,
                      passe_id=pass_m365)
        values.update(extra)
        return w("message", **values)
    request = message(chat, CAMILLE, "fx-msg-001", at(hours=-2), "Could you send the dashboard status before Friday?",
                      ref_conversation="fx-chat-001", statut="a_repondre", sujet_id=dashboard, sujet_source="explicite",
                      urgence="point", regle_suivi_id=sender_rule)
    message(chat, OWNER, "fx-msg-002", at(days=-6), "The first dashboard draft is ready.",
            ref_conversation="fx-chat-001", statut="clos", sujet_id=dashboard)
    renewal = message(conversation, DANIEL, "fx-msg-003", at(hours=-20), "Please find the renewal draft attached.",
                      ref_conversation="fx-conv-001", objet="Fixture renewal", a_pieces=1, statut="envoye",
                      dossier_id=case, source_class="primary")
    offer = message(private, PRIYA, "fx-msg-004", at(hours=-7), "Would you have 15 minutes this week?",
                    ref_conversation="fx-conv-002", objet="An opportunity", statut="a_lire", source_class="other",
                    passe_id=None)
    update = message(team, CLAIRE, "fx-msg-005", at(hours=-5), "The nightly load finished without errors.",
                     ref_conversation="fx-chat-002", statut="a_lire", sujet_id=dashboard, sujet_source="herite")
    message(notes, OWNER, "fx-msg-006", at(minutes=-30), "OK to reply to Daniel about the renewal.", statut="clos")
    message(conversation, CAMILLE, "fx-msg-007", at(hours=-4), "Accepted: Fixture review",
            ref_conversation="fx-conv-001", objet="Accepted: Fixture review", statut="clos",
            meeting_response="accepted")
    for message_id, status, reason in ((request, "nouveau", None), (request, "a_repondre", "direct question"),
                                       (renewal, "a_repondre", None), (renewal, "envoye", "reply sent")):
        w("message_statut", message_id=message_id, statut=status, le=at(hours=-1), par="code", raison=reason)
    w("message_destinataire", message_id=renewal, personne_id=owner, nom=OWNER[1], mail=OWNER[2], role="to")
    w("message_destinataire", message_id=renewal, personne_id=claire, nom=CLAIRE[1], mail=CLAIRE[2], role="cc")
    w("piece", message_id=renewal, ref_piece="fx-piece-001", nom="renewal-draft.txt", type="text/plain", taille=1200,
      genre="fichier")
    w("piece", message_id=renewal, ref_piece="fx-piece-002", nom="chart.png", type="image/png", taille=2048,
      genre="image")
    w("message_reaction", message_id=update, reaction="like", compte_id="fx-account-nadia-essai", nom=OWNER[1],
      personne_id=owner, emetteur="titulaire", le=at(hours=-4), vu_le=at(hours=-4))
    w("message_reaction", message_id=update, reaction="heart", compte_id="fx-account-daniel-okafor", nom=DANIEL[1],
      personne_id=daniel, emetteur="autrui", le=at(hours=-4), vu_le=at(hours=-4))

    event = w("evenement", ref_evenement="fx-evt-001", ical_uid="fx-ical-001", sujet="Fixture review",
              debut=at(days=1), fin=at(days=1, hours=1), organisateur_id=camille, organisateur_nom=CAMILLE[1],
              en_ligne=1, reponse_titulaire="accepted", canal_id=calendar, compte_id=m365, espace_id=pro)
    for person, (_, name, address), answer in ((camille, CAMILLE, "organizer"), (owner, OWNER, "accepted"),
                                               (claire, CLAIRE, None)):
        w("evenement_participant", evenement_id=event, personne_id=person, nom=name, mail=address, reponse=answer,
          role="requis")
    w("reunion_decision", cle="fx-evt-001", evenement_id=event, decision="j_y_vais", source="dit_titulaire",
      parole_id=meeting_ok, valide_du=at(days=-1))
    cancelled = w("evenement", ref_evenement="fx-evt-002", sujet="Fixture sync", debut=at(days=2),
                  fin=at(days=2, minutes=30), organisateur_id=daniel, organisateur_nom=DANIEL[1], annule=1,
                  canal_id=calendar, compte_id=m365, espace_id=pro)
    w("reunion_decision", cle="fx-evt-002", evenement_id=cancelled, decision="annulee_organisateur",
      source="assistant", raison="called off by its organiser", valide_du=at(hours=-3))

    w("style_titulaire", personne_id=camille, tutoiement="vous", registre="formel", longueur="courte",
      ouverture="Hello Camille", cloture="Best, Nadia", emojis="jamais", langue="en", confiance="haute",
      source="dit_titulaire", statut="valide", parole_id=style_ok, valide_du=at(days=-2))

    mandate = w("mandat", titre="Fixture dashboard: routine status replies", origine="titulaire", etat="actif",
                parole_id=mandate_ok, actif_du=at(days=-1), expire_le=at(days=29), supervision="compte_rendu_chaque",
                texte="Routine status replies to Camille about the dashboard may be sent. No dates.")
    revoked = w("mandat", titre="Fixture budget replies", origine="suggere", etat="revoque", actif_du=at(days=-40),
                supervision="compte_rendu_point", justification="no longer needed")
    for mandate_id, state, when in ((mandate, "propose", at(days=-2)), (mandate, "actif", at(days=-1)),
                                    (revoked, "actif", at(days=-40)), (revoked, "revoque", at(days=-10))):
        w("mandat_etat", mandat_id=mandate_id, etat=state, le=when, par="titulaire" if state != "propose"
          else "assistant", parole_id=mandate_ok if mandate_id == mandate and state == "actif" else None)
    default_rule = w("regle_mode", envoi="proposition", marque="marquee", defaut_systeme=1)
    mandate_rule = w("regle_mode", mandat_id=mandate, canal_id=chat, personne_id=camille, sujet_id=dashboard,
                     envoi="auto", marque="marquee", texte_marque="(sent by the assistant)", compte_id=m365,
                     espace_id=pro)
    w("regle_mode", sujet_id=budget, envoi="jamais", marque="marquee")

    rule = w("rule", texte="Never commit a date without asking the owner.", citation="Never commit a date without asking me.",
             moments="[]", source="dit_titulaire", parole_id=rule_ok, dite_le=at(days=-4), rang=1)
    w("rule_target", rule_id=rule, personne_id=camille)
    removed = w("rule", texte="Answer Daniel within the hour.", moments="[]", source="deduit", retiree_le=at(days=-3),
                rang=2)
    w("rule_target", rule_id=removed, canal_type="chat_1a1")

    w("wake_pace", axe="conversation", canal_id=team, minutes=30, raison="the team is busy this afternoon",
      par="assistant", fin_le="2099-01-01T12:00:00Z")     # the CLI reads the real clock: this pace stays in force
    w("wake_pace", axe="account", compte_id=gmail, minutes=120, raison="personal account, low priority",
      par="assistant", fin_le=at(days=-1), arrete_le=at(days=-1))

    # proposals, deliveries and the five pre-flight states
    reply = "Thanks Daniel, the renewal draft works for us."
    to_daniel = {"to": [DANIEL[2]], "cc": [CLAIRE[2]]}
    open_proposal = w("proposition", message_id=request, canal_id=chat, destinataires=CAMILLE[1],
                      texte="Hello Camille, the status will follow tomorrow morning. Best, Nadia",
                      regle_mode_id=mandate_rule, envoi_calcule="auto", marque_calculee="marquee", jugement_auto="non",
                      jugement_raison="the reply would name a date", action="propose", etat="ouverte")
    sent_proposal = w("proposition", message_id=renewal, canal_id=conversation, destinataires=DANIEL[1],
                      texte=reply, regle_mode_id=default_rule, envoi_calcule="proposition", marque_calculee="marquee",
                      jugement_auto="non", jugement_raison="no mandate on this conversation", action="envoye",
                      etat="envoyee")
    w("reponse_titulaire", proposition_id=sent_proposal, reponse="valide_tel_quel", parole_id=mandate_ok,
      verdict="juste")
    delivery = w("envoi", proposition_id=sent_proposal, message_id=renewal, canal_id=conversation,
                 ref_message="fx-msg-sent-001", mode="valide", marque="marquee", regle_mode_id=default_rule,
                 parole_id=mandate_ok, taille=len(reply), http=202, le=at(hours=-1), type="mail", operation="repondre",
                 cle_mail="fx-mail-key-001", compte_id=m365, espace_id=pro)
    w("envoi", message_id=update, canal_id=team, mode="valide", taille=4, http=201, le=at(hours=-4), type="reaction",
      compte_id=m365, espace_id=pro)

    def declared(*membres, mail=False):
        """`preflight.destinataires` as `preflight open` writes it: one {personne_id, nom} per person, `adresse` too
        for a mail."""
        return json.dumps([dict(personne_id=people[m[0]], nom=m[1], **({"adresse": m[2]} if mail else {}))
                           for m in membres], ensure_ascii=False)

    common = dict(sujet_id=dashboard, sujet_texte="Fixture dashboard", engagement="non", compte_id=m365, espace_id=pro)
    w("preflight", **dict(common, cree_le=at(minutes=-5), expire_le=at(minutes=15), action="message", canal_id=chat,
                          destinataires=declared(CAMILLE), message_id=request, etat="ouvert"))
    offer_reply = "Thank you, I am not looking for a new position."
    to_priya = {"to": [PRIYA[2]], "cc": []}
    w("preflight", **dict(common, cree_le=at(minutes=-4), expire_le=at(minutes=16), action="mail", canal_id=private,
                          destinataires=declared(PRIYA, mail=True), sujet_id=None, sujet_texte="An opportunity",
                          message_id=offer, etat="confirme", texte_sha256=preflight.hash_texte(offer_reply),
                          texte_confirme=offer_reply, confirme_le=at(minutes=-3), mail_operation="repondre",
                          destinataires_mail='{"to": ["%s"], "cc": []}' % PRIYA[2], objet_confirme="RE: An opportunity",
                          pieces_jointes="[]", mail_sha256=mail.hash_mail("RE: An opportunity", to_priya, []),
                          compte_id=gmail, espace_id=home))
    w("preflight", **dict(common, cree_le=at(minutes=-3), expire_le=at(minutes=17), action="reaction", canal_id=team,
                          destinataires=declared(CLAIRE), message_id=update, etat="confirme",
                          texte_sha256=preflight.hash_texte(preflight.texte_de_reaction("like")),
                          texte_confirme=preflight.texte_de_reaction("like"), confirme_le=at(minutes=-2)))
    w("preflight", **dict(common, cree_le=at(hours=-1, minutes=-10), expire_le=at(hours=-1, minutes=10),
                          action="mail", canal_id=conversation, message_id=renewal, etat="consomme",
                          destinataires=declared(DANIEL, CLAIRE, mail=True),
                          texte_sha256=preflight.hash_texte(reply), texte_confirme=reply, confirme_le=at(hours=-1),
                          consomme_le=at(hours=-1), envoi_id=delivery, mail_operation="repondre",
                          destinataires_mail='{"to": ["%s"], "cc": ["%s"]}' % (DANIEL[2], CLAIRE[2]),
                          objet_confirme="RE: Fixture renewal", pieces_jointes="[]",
                          mail_sha256=mail.hash_mail("RE: Fixture renewal", to_daniel, [])))
    w("preflight", **dict(common, cree_le=at(days=-1), expire_le=at(days=-1, minutes=20), action="message",
                          canal_id=chat, destinataires=declared(CAMILLE), message_id=request, etat="expire"))
    w("preflight", **dict(common, cree_le=at(days=-2), expire_le=at(days=-2, minutes=20), action="agenda",
                          canal_id=calendar, destinataires=declared(CAMILLE), evenement_id=event, etat="annule"))
    w("proposition", message_id=offer, canal_id=private, destinataires=PRIYA[1], texte=offer_reply,
      regle_mode_id=default_rule, envoi_calcule="proposition", marque_calculee="marquee", jugement_auto="non",
      jugement_raison="personal topic", action="rien", etat="abandonnee")

    wake = w("reveil", le=at(minutes=-14), agent="fx-agent", motif="message_entrant", detail="1 new message",
             notify_ok=1, notify_detail="delivered")
    w("reveil_message", reveil_id=wake, message_id=request)
    handled = w("reveil", le=at(hours=-20), agent="fx-agent", motif="point", detail="morning checkpoint", notify_ok=1,
                notify_detail="delivered", pris_en_compte_le=at(hours=-19), suite="agi")
    w("reveil_message", reveil_id=handled, message_id=renewal)
    w("reveil", le=at(minutes=-5), agent="fx-agent", motif="sante", detail="fixture: source unavailable",
      notify_ok=0, notify_detail="bridge unreachable")

    # Two records, one person: the duplicate candidate of `person duplicates`, the pair `person distinct` dismisses.
    w("personne", slug="sam-same-one", nom="Sam Same")
    w("personne", slug="sam-same-two", nom="Sam Same")

    # An identifier collection attached to Priya by name alone: the journal line and the identity
    # are born at the same instant, so `person identities --by-name` lists it and
    # `person identity-confirm|identity-unlink` have something to decide on.
    w("identite", personne_id=priya, systeme="visum", type="compte_id",
      valeur="fx-priya-account", valide_du=at(days=-10), cree_le=at(days=-10))
    w("historique", table_nom="personne", ligne_id=priya, champ="identite_rattachee",
      apres="graph:compte_id", le=at(days=-10), par="assistant")

    # A repository, for `topic repo`: its name carries punctuation, so the comparison key
    # (`cle_depot`) differs from the stored name.
    w("depot", nom="Fixture/Repo-Example")

    # Issue #453: a conversation holding a `to_confirm` pair (an open question, then the owner's
    # reply that covers it) for `message confirm`, and a to-read message shown at two checkpoints
    # for `reading seen` — the states stay derived, never a stored flag.
    confirm_chat = channel(m365, pro, "chat_1a1", "fx-chat-003", "Fixture confirm chat", "teams")
    message(confirm_chat, CAMILLE, "fx-msg-008", at(minutes=-90),
            "Could you also share the load figures?", statut="a_lire")
    message(confirm_chat, OWNER, "fx-msg-009", at(minutes=-80), "Thanks, the figures were fine.",
            statut="clos")
    reading_chat = channel(m365, pro, "chat_1a1", "fx-chat-004", "Fixture reading chat", "teams")
    to_read = message(reading_chat, DANIEL, "fx-msg-010", at(days=-3),
                      "The warehouse inventory was recounted.", statut="a_lire")
    for when in (at(days=-2), at(days=-1)):
        point = w("reveil", le=when, agent="fx-agent", motif="point", detail="fixture checkpoint")
        w("historique", table_nom="reveil", ligne_id=point, champ="lecture", avant="reel",
          apres="[%d]" % to_read, le=when)

    # A link stated by the owner on the fixture repository, for `topic repo` protection:
    # an owner-stated link is conserved against a weaker source, no approval needed.
    w("sujet_depot", sujet_id=3, depot_id=1, source="dit_titulaire", parole_id=1, valide_du=FIXED_NOW)

    # A merge that already happened, for `person merge-preview`: `Fixture Gone` was absorbed by
    # `Fixture Keeper`. The rows tell the story: the gone identifier moved to the kept one, the
    # gone fact closed (the kept one held the attribute) and moved, the gone name and slug became
    # aliases. The stored plan is the record `merge-preview` renders.
    keeper = w("personne", slug="fixture-merge-keeper", nom="Fixture Keeper")
    gone = w("personne", slug="fixture-merge-gone", nom="Fixture Gone",
             archive_le=at(days=-20), fusionnee_dans_id=keeper)
    gone_identite = w("identite", personne_id=keeper, systeme="visum", type="mail",
                      valeur="fixture.gone@fixture.test", valide_du=at(days=-40))
    w("fait_personne", personne_id=keeper, attribut="fonction", valeur="Fixture lead",
      source="referentiel", valide_du=at(days=-50))
    gone_fact = w("fait_personne", personne_id=keeper, attribut="fonction", valeur="Fixture lead",
                  source="referentiel", valide_du=at(days=-40), valide_au=at(days=-20))
    w("personne_alias", personne_id=keeper, alias="Fixture Gone", alias_normalise="fixture gone",
      origine="import")
    w("personne_alias", personne_id=keeper, alias="fixture-merge-gone",
      alias_normalise="fixture merge gone", origine="import")
    deplacements = {
        "actions": {
            "identite.personne_id": {"reporter": [gone_identite]},
            "fait_personne.personne_id": {
                "fermer": [{"id": gone_fact,
                            "raison": 'merge (fonction: "Fixture lead"; the kept person keeps "Fixture lead")'}],
            },
        },
        "alias_ajoutes": [{"alias": "Fixture Gone", "alias_normalise": "fixture gone", "origine": "import"},
                          {"alias": "fixture-merge-gone", "alias_normalise": "fixture merge gone",
                           "origine": "import"}],
        "categorie_reprise": None,
        "comptes_avant": {"identite.personne_id": {"garde": 0, "absorbe": 1},
                          "fait_personne.personne_id": {"garde": 1, "absorbe": 1}},
        "comptes_apres": {"identite.personne_id": {"garde": 1, "absorbe": 0},
                          "fait_personne.personne_id": {"garde": 2, "absorbe": 0},
                          "personne_alias.personne_id": {"garde": 2, "absorbe": 0}},
    }
    w("fusion_personne", garde_id=keeper, absorbe_id=gone, par="titulaire", a_sec=0,
      deplacements=json.dumps(deplacements, ensure_ascii=False))

    w("signal_apprentissage", cle="fx-signal-001", famille="rule", etat="reporte", jusqu_a=at(days=3),
      raison="later", maj_le=at(days=-1))
    w("reglage", cle="titulaire_nom", valeur=OWNER[1], maj_le=FIXED_NOW)


# ---------------------------------------------------------------- demo
def _build_demo(path):
    from assistant import demo
    from assistant.connecteurs import registre
    folder = os.path.dirname(path)
    os.makedirs(folder, mode=0o700, exist_ok=True)
    try:
        built = demo.creer(dossier=folder, force=True, maintenant=FIXED_NOW_DT)["base"]
    finally:
        # the trial configuration locks this process to the `demo` connector: released, the builder leaves no trace
        registre.verrouiller(None)
        registre.configurer(None)
    _settle(built)
    os.replace(built, path)
    os.chmod(path, FILE_MODE)


LATER = "2030-01-01T00:00:00Z"      # after any instant a scenario opens a pre-flight at


def _build_demo_moved(path):
    _build_demo(path)
    con = _connect(path)
    try:
        daniel = con.execute("SELECT id FROM personne WHERE nom=?", (DANIEL[1],)).fetchone()[0]
        budget = con.execute("SELECT id FROM canal WHERE ref_externe='conv-budget'").fetchone()[0]
        con.execute("INSERT INTO message (canal_id, ref_message, auteur_personne_id, auteur_nom, recu_le, cree_le, corps_texte) "
                    "VALUES (?, 'demo-moved-1', ?, ?, ?, ?, ?)",
                    (budget, daniel, DANIEL[1], LATER, LATER, "Daniel again: the figures changed, please wait before you answer."))
        con.commit()
    finally:
        con.close()
    _settle(path)


_BUILDERS = {"fresh": _build_fresh, "v0_3_2": _build_v0_3_2, "v41_populated": _build_v41_populated,
             "demo": _build_demo, "demo_moved": _build_demo_moved}


def build(name, folder):
    """Builds the template of fixture `name` in `folder/<name>/visum.db` and returns its path."""
    if name not in _BUILDERS:
        raise ValueError("unknown fixture: %s (known: %s)" % (name, ", ".join(NAMES)))
    path = os.path.join(folder, name, DB_FILE)
    if os.path.exists(path):
        raise FileExistsError(path)
    _BUILDERS[name](path)
    return path


def build_all(folder, names=NAMES):
    """{name: template path} for every fixture asked for."""
    return {name: build(name, folder) for name in names}


def fresh_copy(template, folder):
    """A private copy of a template for one run (`folder/visum.db`, mode 0600): the template itself never changes."""
    os.makedirs(folder, mode=0o700, exist_ok=True)
    path = os.path.join(folder, DB_FILE)
    shutil.copyfile(template, path)
    os.chmod(path, FILE_MODE)
    return path


def apply_seed(path, statements):
    """Runs the SQL statements of a scenario on a private copy, in one transaction: the state a command line cannot
    reach. A statement that fails fails the run, so a seed that no longer fits the schema is never silently skipped."""
    con = _connect(path)
    try:
        con.execute("BEGIN")
        for statement in statements:
            con.execute(statement)
        con.execute("COMMIT")
    finally:
        con.close()


# ---------------------------------------------------------------- reading a fixture (read-only)
def open_read_only(path):
    """A read-only connection (URI `mode=ro`, portable: `Path.as_uri` writes a Windows path with forward slashes)."""
    return sqlite3.connect(Path(os.path.abspath(path)).as_uri() + "?mode=ro", uri=True)


def inspect(path):
    """{user_version, tables, foreign_key_check} of a database, opened read-only."""
    con = open_read_only(path)
    try:
        return {"user_version": con.execute("PRAGMA user_version").fetchone()[0],
                "tables": sorted(r[0] for r in con.execute("SELECT name FROM sqlite_master WHERE type='table'")),
                "foreign_key_check": [list(r) for r in con.execute("PRAGMA foreign_key_check")]}
    finally:
        con.close()


def text_values(path):
    """Every text stored in a database, as (table, column, value): what the leak gate must find clean."""
    con = open_read_only(path)
    try:
        tables = [r[0] for r in con.execute("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")]
        out = []
        for table in tables:
            cur = con.execute('SELECT * FROM "%s"' % table)
            columns = [d[0] for d in cur.description]
            for row in cur:
                out += [(table, column, value) for column, value in zip(columns, row) if isinstance(value, str)]
        return out
    finally:
        con.close()
