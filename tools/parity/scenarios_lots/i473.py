"""Parity scenarios of #473 (PR 1): native Go `send` up to the reservation, on the trial database.

Channel 2 is the one-to-one chat of Daniel (connector `demo`); message 42 is his and proposal 1 answers it. The command
line and the lookups are refused first; then every guardrail is gathered and either reported by --dry-run or refused,
before anything is reserved. A real send that every guardrail lets through stays Python's, and so do a first message
and the other connectors.
"""
from ..scenario_blocks import _MESSAGE_OPEN, _write

_SEND_NEVER_SEED = (
    "INSERT INTO regle_mode (mandat_id, canal_id, envoi, marque, defaut_systeme) VALUES (NULL, 2, 'jamais', 'marquee', 0)",
)
_SEND_SENT_SEED = ("UPDATE message SET statut='envoye' WHERE id=42",)
_SEND_CONSUMED_SEED = (
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, message_id, etat, "
    "texte_sha256, consomme_le) VALUES (900, '2030-01-01T00:00:00Z', 'message', 2, '[]', '', 'non', 42, 'consomme', "
    "'0000000000000000000000000000000000000000000000000000000000000000', '2026-10-01T00:00:00Z')",
)
# A pre-flight confirmed for "Hi Daniel" on channel 2, written to Daniel: seeded, because a confirmation run as setup
# would already show (and note) the later message `demo_moved` adds in another conversation.
_SEND_CONFIRMED_SEED = (
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, etat, "
    "texte_sha256, confirme_le) "
    "SELECT 901, '2099-01-01T00:00:00Z', 'message', 2, json_array(json_object('personne_id', id, 'nom', nom)), '', "
    "'non', 'confirme', '5ed325f66a16d7a364cc14c7caa6ccdc99af5fd2bd899b8ec55c98bd43d5460e', '2026-10-01T00:00:00Z' "
    "FROM personne WHERE nom='Daniel Okafor'",
)
SCENARIOS = (
    _write("send-message-missing-demo", ("send", "--message", "99999", "--text", "Hi"), "demo", 5,
           "native Go (#473): an unknown message is message_not_found"),
    _write("send-proposal-missing-demo", ("send", "--proposal", "99999"), "demo", 5,
           "native Go (#473): an unknown proposal is proposal_not_found"),
    _write("send-both-targets-demo", ("send", "--proposal", "1", "--message", "42"), "demo", 2,
           "native Go (#473): exactly one of --proposal and --message"),
    _write("send-proposal-with-text-demo", ("send", "--proposal", "1", "--text", "Hi"), "demo", 2,
           "native Go (#473): a proposal's text is changed by deciding it, not by --text"),
    _write("send-empty-text-demo", ("send", "--message", "42", "--text", "   "), "demo", 2,
           "native Go (#473): an empty text sends nothing"),
    _write("send-dry-run-message-demo", ("send", "--message", "42", "--text", "Hi Daniel", "--dry-run"), "demo", 0,
           "native Go (#473): a dry run reports the mode, the mark, the body and every refusal, and sends nothing"),
    _write("send-dry-run-proposal-demo", ("send", "--proposal", "1", "--dry-run"), "demo", 0,
           "native Go (#473): an open proposal the owner did not decide is reported as not validated"),
    _write("send-dry-run-preflight-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--preflight", "PF-1", "--dry-run"), "demo", 0,
           "native Go (#473): with a confirmed pre-flight the conversation is read again (demo: nothing new)",
           setup=(_MESSAGE_OPEN, ("--json", "preflight", "confirm", "PF-1", "--text", "Hi Daniel"))),
    _write("send-preflight-missing-demo", ("send", "--proposal", "1"), "demo", 3,
           "native Go (#473): a real send without a pre-flight is refused, with the open proposal"),
    _write("send-mode-never-demo", ("send", "--message", "42", "--text", "Hi Daniel"), "demo", 3,
           "native Go (#473): a matrix that forbids any reply refuses, nothing reserved", seed=_SEND_NEVER_SEED),
    _write("send-already-sent-demo", ("send", "--message", "42", "--text", "Hi Daniel"), "demo", 3,
           "native Go (#473): a message already answered is not answered twice", seed=_SEND_SENT_SEED),
    _write("send-preflight-consumed-demo", ("send", "--message", "42", "--text", "Hi Daniel", "--preflight", "PF-900"),
           "demo", 3, "native Go (#473): a pre-flight already used by another send is refused",
           seed=_SEND_CONSUMED_SEED),
    _write("send-dry-run-moved-demo_moved",
           ("send", "--message", "42", "--text", "Hi Daniel", "--preflight", "PF-901", "--dry-run"), "demo_moved", 0,
           "native Go (#473): a later message of Daniel in another conversation is reported under "
           "discussion_a_bouge, and nothing is noted on a dry run", seed=_SEND_CONFIRMED_SEED),
    _write("send-dry-run-mark-ninja-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--mark", "ninja", "--dry-run"), "demo", 0,
           "native Go (#473): a switch to ninja without --approval is reported as approval_missing, prefixed"),
)
