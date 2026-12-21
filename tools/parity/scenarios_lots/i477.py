"""Parity scenarios for lot #477: native Go mail writes (guards, --dry-run, refusals, real write)."""
import hashlib

from ..scenario_blocks import _write

_IMAP_MAIL_SEED = (
    "INSERT INTO secret (provider, compte, nature, valeur, cree_le, maj_le) VALUES "
    "('imap', '', 'app', '{\"IMAP_HOST\":\"imap.example.test\",\"IMAP_USER\":\"nadia.essai@fixture.test\","
    "\"IMAP_PASSWORD\":\"fx-pass-value\",\"FROM_EMAIL\":\"nadia.essai@fixture.test\",\"ENVOI\":\"direct\"}', "
    "'2026-10-20T08:00:00Z', '2026-10-20T08:00:00Z')",
    "INSERT INTO compte (id, slug, espace_id, provider, identifiant, envoi_mode, actif) "
    "VALUES (10, 'fx-imap', 1, 'imap', 'nadia.essai@fixture.test', 'direct', 1)",
    "INSERT INTO canal (id, systeme, type, ref_externe, titre, compte_id, espace_id, outil) "
    "VALUES (10, 'imap', 'conversation_mail', 'INBOX:10', 'Fixture IMAP thread', 10, 1, 'imap')",
    "INSERT INTO canal (id, systeme, type, ref_externe, titre, compte_id, espace_id, outil) "
    "VALUES (11, 'imap', 'conversation_mail', 'mail-nouveau', 'Nouveaux mails (assistant)', 10, 1, 'imap')",
    "INSERT INTO message (id, canal_id, ref_message, ref_conversation, internet_message_id, "
    "auteur_personne_id, auteur_nom, auteur_mail, de_titulaire, emetteur, recu_le, objet, corps_texte, "
    "a_pieces, statut, sujet_id, sujet_source) VALUES "
    "(100, 10, 'INBOX:101', 'fx-imap-conv-1', '<fx-imap-101@example.test>', "
    "4, 'Daniel Okafor', 'daniel.okafor@brightwater.example', 0, 'autrui', '2026-10-20T09:00:00Z', "
    "'IMAP renewal', 'Could you confirm by mail?', 0, 'a_repondre', 1, 'explicite')",
    "UPDATE passe SET mode='a_sec'",
)

_IMAP_DRAFT_MAIL_SEED = (
    "INSERT INTO secret (provider, compte, nature, valeur, cree_le, maj_le) VALUES "
    "('imap', '', 'app', '{\"IMAP_HOST\":\"imap.example.test\",\"IMAP_USER\":\"nadia.essai@fixture.test\","
    "\"IMAP_PASSWORD\":\"fx-pass-value\",\"FROM_EMAIL\":\"nadia.essai@fixture.test\",\"ENVOI\":\"brouillon\"}', "
    "'2026-10-20T08:00:00Z', '2026-10-20T08:00:00Z')",
    *_IMAP_MAIL_SEED[1:],
)

def _sha(text):
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


# An earlier send of the very mail `mail create` would make, without any proof of delivery (`cle_reservation`).
_UNCERTAIN_MAIL_KEY = "creer|-|%s|%s" % (_sha("daniel.okafor@brightwater.example|")[:24],
                                        _sha("IMAP status|" + _sha("Hello."))[:16])
_UNCERTAIN_MAIL_SEED = (
    "INSERT INTO envoi (id, canal_id, mode, taille, le, simule, type, cle_mail) VALUES "
    "(90, 11, 'valide', 6, '2026-10-20T08:00:00Z', 0, 'mail', '%s')" % _UNCERTAIN_MAIL_KEY
)

SCENARIOS = (
    # Issue #477 PR 1: native Go mail writes (`mail create`, `mail reply`, `mail forward`) — guards,
    # `--dry-run`, and native refusals. Early usage/not-found errors exit 2/5 before connector
    # capabilities; `demo` exits 4 at `mail requests` (matching Python); seeded `imap` covers
    # successful `--dry-run` (exit 0) and guardrail refusals (exit 3).
    _write("mail-reply-unknown-message-demo",
           ("mail", "reply", "--message", "999", "--text", "Hello."),
           "demo", 5, "native Go (#477 PR 1): unknown --message exits 5 before connector open"),
    _write("mail-reply-not-a-mail-demo",
           ("mail", "reply", "--message", "1", "--text", "Hello."),
           "demo", 2, "native Go (#477 PR 1): chat message is refused as usage error"),
    _write("mail-reply-missing-body-demo",
           ("mail", "reply", "--message", "46"),
           "demo", 2, "native Go (#477 PR 1): missing --text/--file is a usage error"),
    _write("mail-create-missing-subject-demo",
           ("mail", "create", "--to", "daniel.okafor@brightwater-foods.example", "--text", "Hello."),
           "demo", 2, "native Go (#477 PR 1): mail create requires --subject"),
    _write("mail-forward-proposal-and-approval-demo",
           ("mail", "forward", "--message", "46", "--proposal", "1", "--approval", "ok", "--text", "Fwd"),
           "demo", 2, "native Go (#477 PR 1): mail forward refuses --proposal with --approval"),
    _write("mail-reply-draft-unsupported-demo",
           ("mail", "reply", "--message", "46", "--text", "Hello.", "--draft", "--dry-run"),
           "demo", 2, "native Go (#477 PR 1): demo does not support --draft"),
    _write("mail-create-inline-missing-placeholder-demo",
           ("mail", "create", "--to", "daniel.okafor@brightwater-foods.example", "--subject", "Hi",
            "--text", "Hello.", "--inline", "logo=/nonexistent.png"),
           "demo", 3, "native Go (#477 PR 1): --inline without matching [image: NAME] refuses before connector"),
    _write("mail-reply-dry-run-demo",
           ("mail", "reply", "--message", "46", "--text", "Hello.", "--dry-run"),
           "demo", 4, "native Go (#477 PR 1): demo connector exits 4 on mail requests"),
    _write("mail-forward-dry-run-demo",
           ("mail", "forward", "--message", "46", "--to", "daniel.okafor@brightwater-foods.example",
            "--text", "FYI", "--dry-run"),
           "demo", 4, "native Go (#477 PR 1): demo connector exits 4 on mail requests for forward"),
    _write("mail-create-dry-run-demo",
           ("mail", "create", "--to", "daniel.okafor@brightwater-foods.example", "--subject", "Hi",
            "--text", "Hello.", "--dry-run"),
           "demo", 4, "native Go (#477 PR 1): demo connector exits 4 on mail requests for create"),
    _write("mail-create-dry-run-imap",
           ("mail", "create", "--connector", "imap", "--to", "daniel.okafor@brightwater.example",
            "--subject", "IMAP status", "--text", "Hello **Daniel**.\n\n- item 1",
            "--approval", "oral 20/12", "--dry-run"),
           "v41_populated", 0, "native Go (#477 PR 1): authorized mail create dry-run on imap",
           seed=_IMAP_MAIL_SEED),
    _write("mail-reply-dry-run-imap",
           ("mail", "reply", "--message", "100", "--text", "Confirmed, thanks.",
            "--approval", "oral 20/12", "--dry-run"),
           "v41_populated", 0, "native Go (#477 PR 1): authorized mail reply dry-run on imap",
           seed=_IMAP_MAIL_SEED),
    _write("mail-reply-dry-run-refusals-imap",
           ("mail", "reply", "--message", "100", "--text", "Confirmed, thanks.", "--dry-run"),
           "v41_populated", 0, "native Go (#477 PR 1): dry-run shows refusals when approval is missing",
           seed=_IMAP_MAIL_SEED),
    _write("mail-reply-missing-approval-imap",
           ("mail", "reply", "--message", "100", "--text", "Confirmed."),
           "v41_populated", 3, "native Go (#477 PR 1): real write without proposal or approval refuses",
           seed=_IMAP_MAIL_SEED),
    _write("mail-create-missing-preflight-imap",
           ("mail", "create", "--connector", "imap", "--to", "daniel.okafor@brightwater.example",
            "--subject", "IMAP status", "--text", "Hello.", "--approval", "oral 20/12"),
           "v41_populated", 3, "native Go (#477 PR 1): real write without pre-flight refuses",
           seed=_IMAP_MAIL_SEED),
    _write("mail-reply-consumed-preflight-imap",
           ("mail", "reply", "--message", "100", "--text", "Hello.",
            "--approval", "oral 20/12", "--preflight", "PF-4"),
           "v41_populated", 3, "native Go (#477 PR 1): consumed pre-flight refuses",
           seed=_IMAP_MAIL_SEED),
    _write("mail-reply-mode-never-imap",
           ("mail", "reply", "--message", "100", "--text", "Hello.", "--approval", "oral 20/12"),
           "v41_populated", 3, "native Go (#477 PR 1): matrix mode never refuses",
           seed=(*_IMAP_MAIL_SEED, "INSERT INTO regle_mode (canal_id, envoi, marque) VALUES (10, 'jamais', 'ninja')")),
    _write("mail-create-draft-mode-imap",
           ("mail", "create", "--connector", "imap", "--to", "daniel.okafor@brightwater.example",
            "--subject", "IMAP status", "--text", "Hello.", "--approval", "oral 20/12"),
           "v41_populated", 3, "native Go (#477 PR 1): imap ENVOI=brouillon refuses non-draft send",
           seed=_IMAP_DRAFT_MAIL_SEED),
    _write("mail-create-commitment-barrier-imap",
           ("mail", "create", "--connector", "imap", "--to", "daniel.okafor@brightwater.example",
            "--subject", "IMAP status", "--text", "I commit to Friday.", "--preflight", "PF-7"),
           "v41_populated", 3, "native Go (#477 PR 1): commitment pre-flight without mandate or approval refuses",
           seed=_IMAP_MAIL_SEED,
           setup=(("--json", "preflight", "open", "--action", "mail", "--mail-operation", "create",
                   "--connector", "imap", "--to", "daniel.okafor@brightwater.example", "--commitment", "yes"),
                  ("--json", "preflight", "confirm", "PF-7", "--text", "I commit to Friday.",
                   "--subject", "IMAP status"))),
    # Issue #477 PR 2: the real write. A trial database stops at `mail requests` (exit 4), as Python does, before
    # anything is reserved.
    _write("mail-reply-real-demo",
           ("mail", "reply", "--message", "46", "--text", "Hello.", "--approval", "oral 20/12"),
           "demo", 4, "native Go (#477 PR 2): a real reply on demo exits 4 before any reservation"),
    _write("mail-create-real-demo",
           ("mail", "create", "--to", "daniel.okafor@brightwater-foods.example", "--subject", "Hi",
            "--text", "Hello.", "--approval", "oral 20/12"),
           "demo", 4, "native Go (#477 PR 2): a real create on demo exits 4 before any reservation"),
    _write("mail-create-uncertain-imap",
           ("mail", "create", "--connector", "imap", "--to", "daniel.okafor@brightwater.example",
            "--subject", "IMAP status", "--text", "Hello.", "--approval", "oral 20/12"),
           "v41_populated", 3, "native Go (#477 PR 2): an uncertain reservation of the same mail refuses",
           seed=(*_IMAP_MAIL_SEED, _UNCERTAIN_MAIL_SEED)),
    # Issue #477 PR 4: zero delegation left — unknown, trial-locked, and non-mail connectors are
    # handled natively in Go, matching Python's config_invalid (exit 2) and capability_missing (exit 4).
    _write("mail-create-unknown-connector-fresh",
           ("mail", "create", "--connector", "bogus", "--to", "daniel.okafor@brightwater.example",
            "--subject", "Hi", "--text", "Hello."),
           "fresh", 2, "native Go (#477 PR 4): an unknown connector is refused (config_invalid)"),
    _write("mail-create-locked-demo",
           ("mail", "create", "--connector", "m365", "--to", "daniel.okafor@brightwater-foods.example",
            "--subject", "Hi", "--text", "Hello."),
           "demo", 2, "native Go (#477 PR 4): a non-demo connector is refused on a trial database (config_invalid)"),
    _write("mail-create-whatsapp-dry-run-fresh",
           ("mail", "create", "--connector", "whatsapp", "--to", "daniel.okafor@brightwater.example",
            "--subject", "Hi", "--text", "Hello.", "--dry-run"),
           "fresh", 4, "native Go (#477 PR 4): a non-mail connector exits 4 on mail requests"),
    _write("mail-create-whatsapp-draft-fresh",
           ("mail", "create", "--connector", "whatsapp", "--to", "daniel.okafor@brightwater.example",
            "--subject", "Hi", "--text", "Hello.", "--draft"),
           "fresh", 2, "native Go (#477 PR 4): a non-mail connector refuses --draft"),
)
