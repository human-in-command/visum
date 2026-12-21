"""Offline parity scenarios for #625 (Part 2): residual `handToPython` removals in `preflight` and `propose`."""

from ..scenario_blocks import _MESSAGE_OPEN, Scenario, _open_pf, _write

_FRESH_PASS_SEED = ("UPDATE passe SET mode='a_sec'",)

_TEAM_CHANNEL_SEED = _FRESH_PASS_SEED + (
    "INSERT INTO canal (id, systeme, type, ref_externe, titre) "
    "VALUES (901, 'm365', 'canal_equipe', 'fx-team-901', 'Fixture team channel')",
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, etat, cree_le) "
    "VALUES (901, '2099-01-01T00:00:00Z', 'message', 901, "
    "'[{\"personne_id\": 2, \"nom\": \"Claire Essai\"}]', 'fx-dashboard', 'non', 'ouvert', '2026-10-20T10:00:00Z')",
)

_LOCKED_MAIL_SEED = (
    "INSERT INTO canal (id, systeme, type, ref_externe, titre) "
    "VALUES (901, 'm365', 'conversation_mail', 'fx-mail-901', 'Locked mail')",
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, "
    "mail_operation, destinataires_mail, contexte, etat, cree_le) "
    "VALUES (901, '2099-01-01T00:00:00Z', 'mail', 901, "
    "'[{\"personne_id\": 2, \"nom\": \"Daniel Okafor\", \"adresse\": \"daniel.okafor@brightwater-foods.example\"}]', "
    "'budget', 'non', 'repondre', '{\"to\": [\"daniel.okafor@brightwater-foods.example\"], \"cc\": [], \"bcc\": []}', "
    "'{\"activite_max_message_id\": 999999}', 'ouvert', '2026-10-20T10:00:00Z')",
)

_UNGUARDED_GROUP_SEED = _FRESH_PASS_SEED + (
    "INSERT INTO canal (id, systeme, type, ref_externe, titre) "
    "VALUES (901, 'm365', 'chat_groupe', 'fx-unguarded-901', 'Unguarded group')",
)

SCENARIOS = (
    _write("preflight-confirm-unreadable-ref-demo",
           ("preflight", "confirm", "PF-\u00e9", "--text", "Hi"), "demo", 5,
           "native Go (#625): non-ASCII unreadable pre-flight reference is preflight_not_found"),
    _write("preflight-cancel-unreadable-ref-demo",
           ("preflight", "cancel", "PF-\u00e9"), "demo", 5,
           "native Go (#625): cancelling a non-ASCII unreadable pre-flight reference is preflight_not_found"),
    _write("preflight-confirm-unicode-digits-demo",
           ("preflight", "confirm", "PF-\u0661", "--text", "Hi Daniel."), "demo", 0,
           "native Go (#625): Unicode decimal digits in pre-flight reference resolve like Python \\d",
           volatile=("$.data.expires_local",), setup=(_MESSAGE_OPEN,)),
    _write("preflight-confirm-disclaimer-boundary-demo",
           ("preflight", "confirm", "PF-1", "--text", "Ceci est un mod\u00e8le de langage\u00e9."), "demo", 0,
           "native Go (#625): Unicode word-boundary disclaimer check matches Python without delegation",
           volatile=("$.data.expires_local",), setup=(_MESSAGE_OPEN,)),
    _write("preflight-confirm-team-channel-v41_populated",
           ("preflight", "confirm", "PF-901", "--text", "Hello team."), "v41_populated", 0,
           "native Go (#625): team channel (canal_equipe) pre-flight confirms natively",
           volatile=("$.data.expires_local",), seed=_TEAM_CHANNEL_SEED),
    _write("preflight-confirm-mail-locked-demo",
           ("preflight", "confirm", "PF-901", "--text", "Reply.", "--subject", "RE: Budget"), "demo", 0,
           "native Go (#625): mail confirmation on a locked channel warns on reread instead of failing or delegating",
           volatile=("$.data.expires_local",), seed=_LOCKED_MAIL_SEED),
    _open_pf("preflight-open-mail-unknown-connector-v41_populated",
             ("--action", "mail", "--mail-operation", "create", "--connector", "fx-unknown",
              "--to", "camille.dupont@client.example", "--topic", "fx-dashboard", "--commitment", "no"),
             2, "native Go (#625): unknown connector on preflight open --action mail returns config_invalid",
             fixture="v41_populated", volatile=()),
    _open_pf("preflight-open-mail-locked-demo",
             ("--action", "mail", "--mail-operation", "create", "--connector", "m365",
              "--to", "daniel.okafor@brightwater-foods.example", "--topic", "budget", "--commitment", "no"),
             2, "native Go (#625): non-demo connector on trial DB returns locked config_invalid",
             fixture="demo", volatile=()),
    _open_pf("preflight-open-mail-whatsapp-v41_populated",
             ("--action", "mail", "--mail-operation", "create", "--connector", "whatsapp",
              "--to", "camille.dupont@client.example", "--topic", "fx-dashboard", "--commitment", "no"),
             0, "native Go (#625): plain-text connector without settings opens mail preflight with DB owner address",
             fixture="v41_populated"),
    _open_pf("preflight-open-mail-whatsapp-bcc-refused-v41_populated",
             ("--action", "mail", "--mail-operation", "create", "--connector", "whatsapp",
              "--to", "camille.dupont@client.example", "--bcc", "bcc@client.example",
              "--topic", "fx-dashboard", "--commitment", "no"),
             3, "native Go (#625): plain-text connector without blind-copy capability refuses --bcc",
             fixture="v41_populated", volatile=()),
    _open_pf("preflight-open-agenda-missing-event-i625-demo",
             ("--action", "agenda", "--operation", "reply", "--event", "fx-missing-evt",
              "--answer", "decline", "--commitment", "no"),
             4, "native Go (#625): missing calendar event on demo refuses with missing capability",
             fixture="demo", volatile=()),
    _open_pf("preflight-open-agenda-missing-event-v41_populated",
             ("--action", "agenda", "--operation", "reply", "--event", "fx-missing-evt",
              "--answer", "decline", "--commitment", "no"),
             7, "native Go (#625): missing calendar event on unauthenticated m365 fails with auth_required",
             fixture="v41_populated", volatile=()),
    Scenario("preflight-open-group-members-no-token-v41_populated", 3, True,
             ("--json", "preflight", "open", "--channel", "901", "--action", "message",
              "--recipient", "Camille Dupont", "--topic", "fx-dashboard", "--commitment", "no"),
             fixture="v41_populated", check_db_schema=True, expect_exit=0,
             volatile_paths=("$.data.expires_local",), seed=_UNGUARDED_GROUP_SEED,
             note="native Go (#625): unguarded group chat without token warns on members_not_read and opens"),
)
