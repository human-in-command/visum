"""Parity scenarios of #473: native Go `send` on the trial database, its guardrails (PR 1) and its reservation (PR 2).

Channel 2 is the one-to-one chat of Daniel (connector `demo`); message 42 is his and proposal 1 answers it. The command
line and the lookups are refused first; then every guardrail is gathered and either reported by --dry-run or refused,
before anything is reserved. A real send that every guardrail lets through is reserved, refused by the demo connector
(a certain failure, exit 4) and released: the pre-flight is confirmed again and the send row goes. A send already
reserved for the proposal, delivered or not, is refused at the reservation. A switch to ninja is backed by an approval,
inline images are checked like the images of a mail. The report of an automatic send goes over the bridge or to the
notes chat natively. A first message (`--person`, or a proposal without an original message) is native too, to a
conversation that exists or to one it creates: the demo connector refuses the creation, a certain failure, and the
reservation is released. The other connectors stay Python's.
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
# The owner validated proposal 1, then a pre-flight is opened and confirmed on its text: every guardrail passes.
_SEND_READY = (
    ("--json", "proposal", "decide", "1", "--answer", "validated_as_is", "--approval", "OK in the notes chat"),
    _MESSAGE_OPEN,
    ("--json", "preflight", "confirm", "PF-1", "--text", "Thanks, I will review this tomorrow morning."),
)
_SEND_PROPOSAL = ("send", "--proposal", "1", "--preflight", "PF-1")
_SEND_RESERVED_SEED = (
    "INSERT INTO envoi (proposition_id, message_id, canal_id, mode, marque, taille, le, simule, type) "
    "VALUES (1, 42, 2, 'valide', 'marquee', 44, '2026-10-01T00:00:00Z', 0, 'message')",
)
_SEND_DELIVERED_SEED = (
    "INSERT INTO envoi (proposition_id, message_id, canal_id, ref_message, mode, marque, taille, http, le, simule, type) "
    "VALUES (1, 42, 2, 'demo-sent-1', 'valide', 'marquee', 44, 201, '2026-10-01T00:00:00Z', 0, 'message')",
)
# An automatic mandate on Daniel's chat for the topic of message 42, and a pre-flight opened on that topic and confirmed
# on "Hi Daniel": the send by message is automatic, so it creates its proposal at the reservation. The topic of message
# 42 is made explicit: one the demo set without a source engages no matrix line (`contexte_mode`), and the mode would
# fall back to a proposal. `--no-bridge` keeps the report from going right after the send; without it the report is
# planned natively too, and the demo connector refuses the send before any report.
_SEND_AUTO_SEED = ("UPDATE message SET sujet_source='explicite' WHERE id=42",)
# A first message to Daniel: proposal 2, without an original message, on his one-to-one chat (channel 2).
_FIRST_TEXT = "Hi Daniel, checking in."
_FIRST_PROPOSE = ("--json", "propose", "--person", "Daniel Okafor", "--judgment", "no", "--reason", "first message",
                  "--text", _FIRST_TEXT)
_FIRST_READY = (
    _FIRST_PROPOSE,
    ("--json", "proposal", "decide", "2", "--answer", "validated_as_is", "--approval", "OK in the notes chat"),
    _MESSAGE_OPEN,
    ("--json", "preflight", "confirm", "PF-1", "--text", _FIRST_TEXT),
)
# An automatic mandate on Daniel's chat: a first message answers nobody, so its mode falls back to a proposal.
_FIRST_AUTO_READY = (
    ("--json", "mandate", "set", "--title", "Daniel first messages", "--send", "auto", "--channel", "2",
     "--approval", "OK in the notes chat"),
    _MESSAGE_OPEN,
    ("--json", "preflight", "confirm", "PF-1", "--text", _FIRST_TEXT),
)
_FIRST_UNCERTAIN_SEED = (
    "INSERT INTO envoi (proposition_id, message_id, canal_id, mode, marque, taille, le, simule, type) "
    "VALUES (1, NULL, 2, 'valide', 'marquee', 23, '2026-10-01T00:00:00Z', 0, 'message')",
)
_PRIYA_OPEN = ("--json", "preflight", "open", "--action", "message", "--recipient", "Priya Raman", "--topic",
               "brightwater-dashboard", "--commitment", "no")
_PRIYA_TEXT = "Hi Priya, quick question."
_PRIYA_READY = (
    _PRIYA_OPEN,
    ("--json", "propose", "--person", "Priya Raman", "--judgment", "no", "--reason", "first message", "--text",
     _PRIYA_TEXT),
    ("--json", "proposal", "decide", "2", "--answer", "validated_as_is", "--approval", "OK in the notes chat"),
    ("--json", "preflight", "confirm", "PF-1", "--text", _PRIYA_TEXT),
)
_GROUP_OPEN = ("--json", "preflight", "open", "--action", "message", "--recipient", "Priya Raman", "--recipient",
               "Tomás Ibarra", "--topic", "brightwater-dashboard", "--commitment", "no")
_GROUP_TEXT = "Hi both, quick sync."
_GROUP_READY = (
    _GROUP_OPEN,
    ("--json", "propose", "--person", "Priya Raman", "--person", "Tomás Ibarra", "--judgment", "no", "--reason",
     "group check-in", "--text", _GROUP_TEXT),
    ("--json", "proposal", "decide", "2", "--answer", "validated_as_is", "--approval", "OK in the notes chat"),
    ("--json", "preflight", "confirm", "PF-1", "--text", _GROUP_TEXT),
)
_SEND_AUTO_READY = (
    ("--json", "mandate", "set", "--title", "Daniel status replies", "--send", "auto", "--channel", "2", "--topic",
     "brightwater-dashboard", "--approval", "OK in the notes chat"),
    ("--json", "preflight", "open", "--channel", "2", "--action", "message", "--commitment", "no", "--recipient",
     "Daniel Okafor", "--topic", "brightwater-dashboard"),
    ("--json", "preflight", "confirm", "PF-1", "--text", "Hi Daniel"),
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
    _write("send-proposal-refused-demo", _SEND_PROPOSAL, "demo", 4,
           "native Go (#473): the send is reserved and the pre-flight consumed, the demo connector refuses the write "
           "(msg.demo.nothing_sent, a certain failure), and the reservation is released", setup=_SEND_READY),
    _write("send-proposal-released-demo", _SEND_PROPOSAL, "demo", 4,
           "native Go (#473): a second try after the refused one reaches the connector again: the first released its "
           "send row and confirmed its pre-flight again", setup=_SEND_READY + (("--json",) + _SEND_PROPOSAL,)),
    _write("send-reserved-uncertain-demo", _SEND_PROPOSAL, "demo", 3,
           "native Go (#473): a reservation without a reference or a status is uncertain: send_already_reserved, "
           "nothing consumed", setup=_SEND_READY, seed=_SEND_RESERVED_SEED),
    _write("send-reserved-delivered-demo", _SEND_PROPOSAL, "demo", 3,
           "native Go (#473): a proposal already sent is refused at the reservation", setup=_SEND_READY,
           seed=_SEND_DELIVERED_SEED),
    _write("send-message-auto-released-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--preflight", "PF-1", "--no-bridge"), "demo", 4,
           "native Go (#473): an automatic send by message creates its proposal at the reservation; the demo connector "
           "refuses the write and the release drops that proposal with the send row", setup=_SEND_AUTO_READY,
           seed=_SEND_AUTO_SEED),
    _write("send-message-auto-report-released-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--preflight", "PF-1"), "demo", 4,
           "native Go (#473): an automatic send reported after each stays native without --no-bridge; the demo "
           "connector refuses the write, so no report is written", setup=_SEND_AUTO_READY, seed=_SEND_AUTO_SEED),
    _write("send-dry-run-mark-ninja-approval-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--mark", "ninja", "--approval", "Ninja is fine here",
            "--dry-run"), "demo", 0,
           "native Go (#473): a switch to ninja backed by a declared approval is checked without storing it"),
    _write("send-proposal-mark-ninja-approval-demo",
           _SEND_PROPOSAL + ("--mark", "ninja", "--approval", "Ninja is fine here"), "demo", 4,
           "native Go (#473): the approval of the switch is recorded and bound to it, then the send is reserved, "
           "refused by the demo connector and released", setup=_SEND_READY),
    _write("send-dry-run-mail-mark-demo",
           ("send", "--message", "46", "--text", "Numbers on Thursday.", "--mark", "marked", "--dry-run"), "demo", 0,
           "native Go (#473): a mail carries no mark (its default is ninja): the switch to marked is reported as "
           "mail_mark"),
    _write("send-inline-marker-missing-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--inline", "logo=missing.png"), "demo", 3,
           "native Go (#473): an --inline without its [image: NAME] placeholder is the image_refusee guardrail, "
           "before any call"),
    _write("send-dry-run-inline-missing-file-demo",
           ("send", "--message", "42", "--text", "Hi Daniel [image: logo]", "--inline", "logo=missing.png", "--dry-run"),
           "demo", 0, "native Go (#473): an image file that is not there is reported with the other refusals"),
    _write("send-person-and-message-demo", ("send", "--person", "Daniel Okafor", "--message", "42", "--text", "Hi"),
           "demo", 2, "native Go (#473 PR 3c): --person and --message together are a usage error"),
    _write("send-dry-run-person-pair-demo", ("send", "--person", "Daniel Okafor", "--text", _FIRST_TEXT, "--dry-run"),
           "demo", 0, "native Go (#473 PR 3c): a first message to the known one-to-one chat, checked without sending"),
    _write("send-person-no-preflight-demo", ("send", "--person", "Daniel Okafor", "--text", _FIRST_TEXT), "demo", 3,
           "native Go (#473 PR 3c): a real first message without a proposal nor a pre-flight is refused, nothing "
           "reserved"),
    _write("send-person-missing-text-demo", ("send", "--person", "Daniel Okafor"), "demo", 2,
           "native Go (#473 PR 3c): a first message needs a text"),
    _write("send-dry-run-person-uncertain-demo",
           ("send", "--person", "Daniel Okafor", "--text", _FIRST_TEXT, "--dry-run"), "demo", 0,
           "native Go (#473 PR 3c): a send of the chat without a reference nor a status is the send_uncertain "
           "refusal", seed=_FIRST_UNCERTAIN_SEED),
    _write("send-dry-run-person-pseudo-demo",
           ("send", "--person", "Priya Raman", "--text", _PRIYA_TEXT, "--dry-run"), "demo", 0,
           "native Go (#473 PR 3c): the dry run of a chat not created yet shows its creation and its planned calls",
           setup=(_PRIYA_OPEN,)),
    _write("send-dry-run-person-group-demo",
           ("send", "--person", "Priya Raman", "--person", "Tomás Ibarra", "--text", _GROUP_TEXT,
            "--dry-run"), "demo", 0,
           "native Go (#473 PR 3c): the dry run of a group not created yet shows its members and its planned calls",
           setup=(_GROUP_OPEN,)),
    _write("send-person-pseudo-real-demo",
           ("send", "--person", "Priya Raman", "--text", _PRIYA_TEXT), "demo", 3,
           "native Go (#473 PR 3c): a real send to a chat not created yet, without a proposal nor a pre-flight, is "
           "refused before anything is reserved", setup=(_PRIYA_OPEN,)),
    _write("send-first-pseudo-released-demo", ("send", "--proposal", "2", "--preflight", "PF-1"), "demo", 4,
           "native Go (#473 PR 3c-2): a validated first message to a chat not created yet is reserved, the demo "
           "connector refuses to open the chat (a certain failure) and the reservation is released",
           setup=_PRIYA_READY),
    _write("send-first-group-released-demo", ("send", "--proposal", "2", "--preflight", "PF-1"), "demo", 4,
           "native Go (#473 PR 3c-2): a validated first message to a group not created yet is reserved, the demo "
           "connector refuses to open the group and the reservation is released, no group left behind",
           setup=_GROUP_READY),
    _write("send-dry-run-first-proposal-demo", ("send", "--proposal", "2", "--dry-run"), "demo", 0,
           "native Go (#473 PR 3c): a proposal without an original message is a first message to its chat",
           setup=(_FIRST_PROPOSE,)),
    _write("send-first-proposal-with-text-demo", ("send", "--proposal", "2", "--text", "Hi"), "demo", 2,
           "native Go (#473 PR 3c): the text of a proposal is changed when deciding it", setup=(_FIRST_PROPOSE,)),
    _write("send-first-proposal-person-mismatch-demo",
           ("send", "--proposal", "2", "--person", "Priya Raman", "--dry-run"), "demo", 2,
           "native Go (#473 PR 3c): --person must name the people of the proposal", setup=(_FIRST_PROPOSE,)),
    _write("send-first-proposal-released-demo", ("send", "--proposal", "2", "--preflight", "PF-1"), "demo", 4,
           "native Go (#473 PR 3c): a validated first message is reserved without a message, refused by the demo "
           "connector and released", setup=_FIRST_READY),
    _write("send-person-auto-mandate-demo",
           ("send", "--person", "Daniel Okafor", "--text", _FIRST_TEXT, "--preflight", "PF-1", "--no-bridge"), "demo",
           3, "native Go (#473 PR 3c): under an automatic mandate a first message still waits for the owner (nobody "
           "is waiting for it): without a proposal it is refused, nothing reserved", setup=_FIRST_AUTO_READY),
)
