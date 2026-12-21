"""The shared building blocks of the parity scenarios (#594).

`scenarios.py` is the manifest every porting lot used to edit at the same place; a lot now declares its scenarios in
its own module under `scenarios_lots/` and imports from here the blocks it needs (`Scenario`, the `_write`-style
helpers, the shared volatile-path tuples) without any circular import. This module stays declarative and pure:
it imports nothing from `scenarios.py` and touches no database.
"""
import os
from dataclasses import dataclass

STDOUT_MODES = ("json", "text", "nonempty")

# The shared data files some scenarios read (both implementations run from a throwaway folder).
_PARITY_DIR = os.path.dirname(os.path.abspath(__file__))


@dataclass(frozen=True)
class Scenario:
    id: str
    epic: int
    enabled: bool
    argv: tuple
    fixture: str | None = None
    stdout: str = "json"
    volatile_paths: tuple = ()
    check_reason: bool = True
    check_stderr: bool = True
    check_db_schema: bool = False
    expect_exit: int | None = None
    note: str = ""
    setup: tuple = ()
    seed: tuple = ()


# Epic 3 (#408): the native Go approval gate, the rule-service writes and the backup. The configuration is absent,
# so `[approval] verify = none`: an approval is declared and recorded as given. The instants a write stamps with
# the wall clock are declared volatile; ids, states, counts, codes and reasons are always compared.
_MANDATE_STAMPS = ("$.data.mandate.created_at", "$.data.mandate.active_from", "$.data.mandate.states[*].at",
                   "$.data.mandate.lines[*].created_at")

# Issue #452: the reactive bound is stamped from the wall clock (now + duration), so the local instant and the
# remaining minutes move with the run; the action, ids, codes and reasons are compared exactly.
REACTIVE_STAMPS = ("$.data.reactive_until", "$.data.remaining_min")


def _write(sid, argv, fixture, exit_code, note, volatile=(), schema=True, setup=(), seed=()):
    # `schema=False` for a command the parser refuses before it opens the database: neither implementation
    # migrates the copy, so there is no schema to compare (as `setting-set-space-refused` and `demo` above).
    return Scenario(sid, 3, True, ("--json",) + argv, fixture=fixture, check_db_schema=schema,
                    volatile_paths=volatile, expect_exit=exit_code, note=note, setup=setup, seed=seed)


def _write_with_inferred_rule(sid, argv, exit_code, note, volatile=()):
    # `rule add` without approval leaves an inferred rule (id 3 on `v41_populated`): the setup is Python for both sides.
    return Scenario(sid, 3, True, ("--json",) + argv, fixture="v41_populated", check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note,
                    setup=(("--json", "rule", "add", "Fixture rule to confirm.", "--moment", "writing"),))


def _calendar_open(operation="reply"):
    # Python opens the calendar pre-flight for both sides: PF-7 on `v41_populated` (six in the fixture). Declining a
    # meeting commits nobody and raises no blocking alert; deleting an event that is no block raises one.
    extra = ("--answer", "decline") if operation == "reply" else ()
    return ("--json", "preflight", "open", "--action", "agenda", "--operation", operation, "--event", "1", *extra,
            "--commitment", "no")


_CALENDAR_TEXT = 'agenda:{"operation":"reply"}'


def _preflight(sid, argv, exit_code, note, setup=(), volatile=()):
    return Scenario(sid, 3, True, ("--json", "preflight") + argv, fixture="v41_populated", check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note, setup=setup)


# Issue #470, native `preflight confirm` of a chat message on the trial database: Python opens the pre-flight on the one-to-one
# chat of Daniel (channel 2, connector `demo`, which reads no message). `demo_moved` adds a later message of Daniel in
# another conversation. The expiry shown is the wall clock plus 20 minutes: volatile.
_MESSAGE_OPEN = ("--json", "preflight", "open", "--channel", "2", "--action", "message", "--commitment", "no",
                 "--recipient", "Daniel Okafor", "--topic", "budget")


def _message(sid, argv, exit_code, note, setup=(_MESSAGE_OPEN,), fixture="demo", volatile=("$.data.expires_local",)):
    return Scenario(sid, 3, True, ("--json", "preflight") + argv, fixture=fixture, check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note, setup=setup)


def _collect(sid, argv, fixture, exit_code, note, volatile=()):
    return Scenario(sid, 3, True, ("--json", "collect") + argv, fixture=fixture, check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note)


def _watch(sid, argv, fixture, exit_code, note, volatile=()):
    return Scenario(sid, 3, True, ("--json", "watch") + argv, fixture=fixture, check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note)


# Issue #455: the uncertain sends `delivery resolve` settles. No command line reaches that state (a send left without
# an answer from the provider), so the scenarios seed it. Send 50 answers message 102 of a chat where message 101
# of the same author waits under the same proposal 50; its pre-flight 50 was consumed by the reservation. Send 51 is
# an uncertain reaction with its own pre-flight 51; send 52 was simulated, so it never was an uncertain one.
_UNCERTAIN_SENDS = (
    "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, de_titulaire, emetteur, recu_le, "
    "corps_texte, statut) VALUES (101, 2, 'fx-seed-101', 3, 'Camille Dupont', 0, 'autrui', '2026-10-20T08:50:00Z', "
    "'First part of the question.', 'propose'), (102, 2, 'fx-seed-102', 3, 'Camille Dupont', 0, 'autrui', "
    "'2026-10-20T08:55:00Z', 'Second part of the question.', 'propose')",
    "INSERT INTO proposition (id, cree_le, message_id, canal_id, destinataires, texte, action, etat) VALUES "
    "(50, '2026-10-20T08:56:00Z', 102, 2, 'Camille Dupont', 'Here is the answer.', 'propose', 'decidee')",
    "INSERT INTO message_statut (message_id, statut, le, par, raison) VALUES "
    "(101, 'propose', '2026-10-20T08:56:00Z', 'code', 'proposal #50'), "
    "(102, 'propose', '2026-10-20T08:56:00Z', 'code', 'proposal #50')",
    "INSERT INTO envoi (id, proposition_id, message_id, canal_id, mode, taille, le, simule, type) VALUES "
    "(50, 50, 102, 2, 'valide', 18, '2026-10-20T09:10:00Z', 0, 'message'), "
    "(51, NULL, 5, 3, 'valide', 4, '2026-10-20T09:11:00Z', 0, 'reaction'), "
    "(52, NULL, 102, 2, 'valide', 18, '2026-10-20T09:12:00Z', 1, 'message')",
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, message_id, etat, "
    "texte_sha256, texte_confirme, confirme_le, consomme_le, envoi_id) VALUES "
    "(50, '2026-10-20T09:20:00Z', 'message', 2, '[]', '', 'non', 102, 'consomme', '" + "a" * 64 + "', "
    "'Here is the answer.', '2026-10-20T09:05:00Z', '2026-10-20T09:10:00Z', 50), "
    "(51, '2026-10-20T09:21:00Z', 'reaction', 3, '[]', '', 'non', 5, 'consomme', '" + "b" * 64 + "', "
    "'like', '2026-10-20T09:06:00Z', '2026-10-20T09:11:00Z', 51)",
)
_OWED_QUALIFICATION = (
    "INSERT INTO qualification_differee (preflight_id, type, identifiant) VALUES (50, 'personne', 'camille.dupont@client.example')",
)
_OWED_QUALIFICATION_REACTION = (
    "INSERT INTO qualification_differee (preflight_id, type, identifiant, libelle) VALUES (51, 'sujet', 'fx-new-topic', "
    "'Fixture new topic')",
)


def _resolve(sid, argv, exit_code, note, setup=(), seed=_UNCERTAIN_SENDS, fixture="v41_populated", schema=True,
             volatile=()):
    return Scenario(sid, 3, True, ("--json",) + argv, fixture=fixture, check_db_schema=schema, expect_exit=exit_code,
                    note=note, setup=setup, seed=seed, volatile_paths=volatile)


def _collection(sid, argv, fixture, exit_code, note, volatile=(), schema=True):
    return Scenario(sid, 3, True, ("--json", "collection") + argv, fixture=fixture, check_db_schema=schema,
                    volatile_paths=volatile, expect_exit=exit_code, note=note)


def _open_pf(sid, argv, exit_code, note, fixture="demo", volatile=("$.data.expires_local",), setup=()):
    return Scenario(sid, 3, True, ("--json", "preflight", "open") + argv, fixture=fixture, check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note, setup=setup)


def _agenda_write(sid, argv, exit_code, note, setup=(), seed=(), volatile=()):
    return Scenario(sid, 3, True, ("--json", "agenda") + argv, fixture="v41_populated", check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note, setup=setup, seed=seed)
