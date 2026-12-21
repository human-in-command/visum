"""Parity scenarios for lot #606: native Go `message backfill-bursts`."""

from ..scenario_blocks import Scenario

_BURST_SEED = (
    "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, auteur_mail, "
    "de_titulaire, emetteur, recu_le, corps_texte, statut) VALUES "
    "(101, 2, 'fx-seed-burst-101', 3, 'Camille Dupont', 'camille.dupont@client.example', 0, 'autrui', "
    "'2026-10-20T08:50:00Z', 'First part of the question.', 'propose'), "
    "(102, 2, 'fx-seed-burst-102', 3, 'Camille Dupont', 'camille.dupont@client.example', 0, 'autrui', "
    "'2026-10-20T08:55:00Z', 'Second part of the question.', 'propose'), "
    "(103, 2, 'fx-seed-burst-103', 3, 'Camille Dupont', 'camille.dupont@client.example', 0, 'autrui', "
    "'2026-10-20T08:56:00Z', 'Third part of the question.', 'envoye')",
    "INSERT INTO proposition (id, cree_le, message_id, canal_id, destinataires, texte, action, etat) VALUES "
    "(50, '2026-10-20T08:57:00Z', 103, 2, 'Camille Dupont', 'Here is the answer.', 'envoye', 'envoyee')",
    "INSERT INTO message_statut (message_id, statut, le, par, raison) VALUES "
    "(101, 'propose', '2026-10-20T08:57:00Z', 'code', 'proposal #50 (burst)'), "
    "(102, 'propose', '2026-10-20T08:57:00Z', 'code', 'proposal #50 (burst)')",
    "INSERT INTO envoi (id, proposition_id, message_id, canal_id, mode, taille, le, simule, type, http, ref_message) "
    "VALUES (50, 50, 103, 2, 'valide', 19, '2026-10-20T09:10:00Z', 0, 'message', 200, 'fx-seed-send-50')",
)

SCENARIOS = (
    Scenario(
        "message-backfill-bursts-empty-v41_populated", 3, True,
        ("--json", "message", "backfill-bursts"),
        fixture="v41_populated", check_db_schema=True, expect_exit=0,
        note="native Go (#606): default dry run when no proposed message is present",
    ),
    Scenario(
        "message-backfill-bursts-default-seeded-v41_populated", 3, True,
        ("--json", "message", "backfill-bursts"),
        fixture="v41_populated", check_db_schema=True, expect_exit=0, seed=_BURST_SEED,
        note="native Go (#606): default dry run lists the burst closures without writing",
    ),
    Scenario(
        "message-backfill-bursts-dry-run-seeded-v41_populated", 3, True,
        ("--json", "message", "backfill-bursts", "--dry-run"),
        fixture="v41_populated", check_db_schema=True, expect_exit=0, seed=_BURST_SEED,
        note="native Go (#606): explicit --dry-run lists the burst closures without writing",
    ),
    Scenario(
        "message-backfill-bursts-apply-seeded-v41_populated", 3, True,
        ("--json", "message", "backfill-bursts", "--apply"),
        fixture="v41_populated", check_db_schema=True, expect_exit=0, seed=_BURST_SEED,
        note="native Go (#606): --apply closes the proposed burst messages in one transaction",
    ),
    Scenario(
        "message-backfill-bursts-dry-run-and-apply-v41_populated", 3, True,
        ("--json", "message", "backfill-bursts", "--dry-run", "--apply"),
        fixture="v41_populated", check_db_schema=True, expect_exit=2,
        note="native Go (#606): --dry-run and --apply together are a usage error",
    ),
)
