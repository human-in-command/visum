"""Parity scenarios for issue #592: brief message line quote cut and translated `more` lines."""

from ..scenario_blocks import Scenario

_QUOTED_MAIL_SEED = (
    "INSERT INTO message (id, canal_id, ref_message, ref_conversation, auteur_personne_id, auteur_nom, "
    "auteur_mail, de_titulaire, emetteur, recu_le, objet, corps_texte, statut) VALUES "
    "(100, 4, 'fx-seed-100', 'fx-conv-001', 1, 'Nadia Essai', 'nadia.essai@fixture.example', "
    "1, 'titulaire', '2026-10-20T08:00:00Z', 'Re: Fixture renewal', "
    "'Got it, reviewing now.\n\nFrom: Daniel Okafor\nSent: Tuesday, October 20, 2026 8:00 AM\n"
    "To: Nadia Essai\nSubject: Fixture renewal\n\nPlease find the renewal draft attached.', 'clos'), "
    "(101, 4, 'fx-seed-101', 'fx-conv-001', 4, 'Daniel Okafor', 'daniel.okafor@brightwater-foods.example', "
    "0, 'autrui', '2026-10-20T09:00:00Z', 'Re: Fixture renewal', "
    "'Yes, confirmed.\n\nFrom: Daniel Okafor\nSent: Tuesday, October 20, 2026 8:00 AM\n"
    "To: Nadia Essai\nSubject: Fixture renewal\n\nPlease find the renewal draft attached.', 'a_repondre')",
)

_MORE_LISTS_SEED = (
    "INSERT INTO proposition (id, cree_le, message_id, canal_id, destinataires, texte, action, etat) VALUES "
    "(101, '2026-10-20T09:00:00Z', 1, 2, 'Camille Dupont', 'Draft 1.', 'propose', 'ouverte'), "
    "(102, '2026-10-20T09:01:00Z', 1, 2, 'Camille Dupont', 'Draft 2.', 'propose', 'ouverte'), "
    "(103, '2026-10-20T09:02:00Z', 1, 2, 'Camille Dupont', 'Draft 3.', 'propose', 'ouverte')",
    "INSERT INTO rule (id, cree_le, texte, moments, source, parole_id, dite_le, rang) VALUES "
    "(101, '2026-10-20T09:00:00Z', 'Seeded rule 1.', '[]', 'dit_titulaire', 4, '2026-10-20T09:00:00Z', 10), "
    "(102, '2026-10-20T09:01:00Z', 'Seeded rule 2.', '[]', 'dit_titulaire', 4, '2026-10-20T09:01:00Z', 11), "
    "(103, '2026-10-20T09:02:00Z', 'Seeded rule 3.', '[]', 'dit_titulaire', 4, '2026-10-20T09:02:00Z', 12), "
    "(104, '2026-10-20T09:03:00Z', 'Seeded rule 4.', '[]', 'dit_titulaire', 4, '2026-10-20T09:03:00Z', 13), "
    "(105, '2026-10-20T09:04:00Z', 'Seeded rule 5.', '[]', 'dit_titulaire', 4, '2026-10-20T09:04:00Z', 14)",
)

SCENARIOS = (
    Scenario(
        "brief-today-quoted-mail-v41_populated", 3, True, ("--json", "brief", "--today"),
        fixture="v41_populated", expect_exit=0, volatile_paths=("$.data.now",),
        seed=_QUOTED_MAIL_SEED,
        note="native Go (#592): brief --today cuts the quoted reply out of conversation_mail messages",
    ),
    Scenario(
        "brief-today-more-lists-v41_populated", 3, True, ("--json", "brief", "--today"),
        fixture="v41_populated", expect_exit=0, volatile_paths=("$.data.now",),
        seed=_MORE_LISTS_SEED,
        note="native Go (#592): brief --today translates truncated drafts and rules lines via briefMore",
    ),
    Scenario(
        "brief-meeting-1-more-rules-v41_populated", 3, True, ("--json", "brief", "--meeting", "1"),
        fixture="v41_populated", expect_exit=0,
        seed=_MORE_LISTS_SEED,
        note="native Go (#592): brief --meeting passes translator to briefRulesFor and briefMore",
    ),
)
