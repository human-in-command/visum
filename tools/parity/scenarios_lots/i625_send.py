"""Offline parity scenarios for lot #625 (Part 3): native Go error paths and routing replacing the
remaining `r.python()` and `pythonDelegate` calls in `write_send*.go` and `read_agenda.go`.
"""
from ..scenario_blocks import _write

_OTHER_CHANNEL_PREFLIGHT_SEED = (
    "INSERT INTO preflight (id, expire_le, action, canal_id, destinataires, sujet_texte, engagement, etat, "
    "texte_sha256, cree_le, confirme_le) "
    "SELECT 902, '2099-01-01T00:00:00Z', 'message', 3, json_array(json_object('personne_id', id, 'nom', nom)), '', "
    "'non', 'confirme', '5ed325f66a16d7a364cc14c7caa6ccdc99af5fd2bd899b8ec55c98bd43d5460e', "
    "'2026-10-20T10:00:00Z', '2026-10-20T10:00:00Z' "
    "FROM personne WHERE nom='Daniel Okafor'",
)

SCENARIOS = (
    _write("send-unsupported-channel-system-dry-run-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--dry-run"),
           "demo", 0,
           "native Go (#625 Part 3): a channel whose system is not the active trial connector reports unsupported_channel",
           seed=("UPDATE canal SET systeme='m365' WHERE id=2",)),
    _write("send-unsupported-channel-system-demo",
           ("send", "--message", "42", "--text", "Hi Daniel"),
           "demo", 3,
           "native Go (#625 Part 3): a real send to an unrouted channel system is refused natively with unsupported_channel",
           seed=("UPDATE canal SET systeme='m365' WHERE id=2",)),
    _write("send-unsupported-channel-type-dry-run-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--dry-run"),
           "demo", 0,
           "native Go (#625 Part 3): an unsendable channel type reports a single unsupported_channel refusal naming the type",
           seed=("UPDATE canal SET type='canal_equipe' WHERE id=2",)),
    _write("send-unsupported-channel-type-demo",
           ("send", "--message", "42", "--text", "Hi Daniel"),
           "demo", 3,
           "native Go (#625 Part 3): a real send to an unsendable channel type is refused natively with unsupported_channel",
           seed=("UPDATE canal SET type='canal_equipe' WHERE id=2",)),
    _write("send-preflight-other-channel-demo",
           ("send", "--message", "42", "--text", "Hi Daniel", "--preflight", "PF-902"),
           "demo", 3,
           "native Go (#625 Part 3): a preflight opened for another channel is refused natively with preflight_channel_different",
           seed=_OTHER_CHANNEL_PREFLIGHT_SEED),
    _write("send-routed-unknown-account-v41_populated",
           ("send", "--message", "1", "--text", "Hi Camille"),
           "v41_populated", 5,
           "native Go (#625 Part 3): a routed send connector without a configured account refuses natively with account_unknown",
           seed=("UPDATE canal SET systeme='whatsapp', compte_id=NULL WHERE id=2",)),
    _write("send-gmail-unrouted-dry-run-v41_populated",
           ("send", "--message", "4", "--text", "Hi Priya", "--dry-run"),
           "v41_populated", 0,
           "native Go (#625 Part 3): gmail mail channel under active m365 reports unsupported_channel in dry-run",),
    _write("send-gmail-unrouted-v41_populated",
           ("send", "--message", "4", "--text", "Hi Priya"),
           "v41_populated", 3,
           "native Go (#625 Part 3): gmail mail channel under active m365 refuses real send with unsupported_channel",),
    _write("agenda-block-missing-verb-fresh",
           ("agenda", "block"),
           "fresh", 2,
           "native Go (#625 Part 3): agenda block without a verb refuses natively with usage exit 2",
           schema=False),
    _write("agenda-block-invalid-verb-fresh",
           ("agenda", "block", "unknown"),
           "fresh", 2,
           "native Go (#625 Part 3): agenda block with an unknown verb refuses natively with usage exit 2",
           schema=False),
    _write("agenda-block-bogus-option-fresh",
           ("agenda", "block", "--bogus"),
           "fresh", 2,
           "native Go (#625 Part 3): agenda block with an unrecognized option refuses natively with usage exit 2",
           schema=False),
    _write("agenda-block-missing-db-fresh",
           ("agenda", "block", "--db"),
           "fresh", 2,
           "native Go (#625 Part 3): agenda block with missing --db value refuses natively with usage exit 2",
           schema=False),
    _write("agenda-block-invalid-actor-fresh",
           ("agenda", "block", "--as", "nobody"),
           "fresh", 2,
           "native Go (#625 Part 3): agenda block with invalid --as actor refuses natively with usage exit 2",
           schema=False),
)
