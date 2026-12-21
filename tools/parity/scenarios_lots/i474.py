"""The parity scenarios of lot #474: the native Go `react` — the guards and `--dry-run` of a reaction, answered
natively on the trial database (`demo`); out of trial, or for the write itself, the line stays Python's.

The demo fixture: the owner's notes chat is canal 1, the client chat (`chat-daniel`, a one-to-one chat whose members
the demo connector answers) is canal 2, Daniel Okafor is personne 2, and message 42 is his request. The configuration
is the trial one, so `[approval] verify = none`: an approval is declared as given. The matrix holds no rule, so the
coded default decides: a proposal, which a reaction needs the owner's word for.
"""
from ..scenario_blocks import _write

# The seal of the reaction the consumed pre-flight of `react-preflight-consumed-demo` holds: "+👍", the normalized
# `like` (`SealedReactionText`), hashed the way both implementations hash it.
_REACTION_SEAL = "1d0fae5ab84747205c0b0c9339c1c515545d7247455870913332df76a5776a36"

# A pre-flight of a reaction on message 42, already consumed: the same reaction cannot leave again on it.
_CONSUMED_PREFLIGHT = (
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, message_id, "
    "etat, texte_sha256, consomme_le) VALUES (901, '2026-10-20T11:00:00Z', 'reaction', 2, "
    "'[{\"personne_id\": 2, \"nom\": \"Daniel Okafor\"}]', '', 'non', 42, 'consomme', "
    "'%s', '2026-10-20T10:05:00Z')" % _REACTION_SEAL,
)

# A matrix rule that forbids everything on the client chat.
_NEVER_RULE = (
    "INSERT INTO regle_mode (id, canal_id, envoi, marque) VALUES (901, 2, 'jamais', 'marquee')",
)

SCENARIOS = (
    _write("react-approval-missing-demo",
           ("react", "--message", "42", "--reaction", "like"),
           "demo", 3,
           "native Go (#474 PR 1): the coded mode is a proposal and no approval was given: approval_missing, exit 3"),
    _write("react-dry-run-allowed-demo",
           ("react", "--message", "42", "--reaction", "like", "--approval", "notes 108", "--dry-run"),
           "demo", 0,
           "native Go (#474 PR 1): --dry-run with the owner's word: the summary answers authorized, nothing written"),
    _write("react-message-unknown-demo",
           ("react", "--message", "99999", "--reaction", "like", "--dry-run"),
           "demo", 5,
           "native Go (#474 PR 1): an unknown message is message_introuvable before anything is read at the source"),
    _write("react-preflight-missing-demo",
           ("react", "--message", "42", "--reaction", "like", "--approval", "ok"),
           "demo", 3,
           "native Go (#474 PR 1): a real reaction without --preflight is refused with preflight_absent"),
    _write("react-preflight-consumed-demo",
           ("react", "--message", "42", "--reaction", "like", "--approval", "ok", "--preflight", "PF-901"),
           "demo", 3,
           "native Go (#474 PR 1): a pre-flight already consumed is refused with preflight_deja_utilise",
           seed=_CONSUMED_PREFLIGHT),
    _write("react-mode-never-demo",
           ("react", "--message", "42", "--reaction", "like", "--approval", "ok"),
           "demo", 3,
           "native Go (#474 PR 1): a matrix rule that forbids the chat refuses the reaction with mode_never",
           seed=_NEVER_RULE),
)
