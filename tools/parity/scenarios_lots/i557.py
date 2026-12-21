"""Offline parity scenarios for lot #557: registering `m365` in Go and wiring device-code sign-in.

Everything stays offline: no real M365 tenant, no network call, and no token is stored on the fixtures, so
live reads/sign-in refuse before any network request (exit 7 or 4) and trial databases refuse `m365` (exit 2).
"""
from ..scenario_blocks import Scenario, _write

SCENARIOS = (
    _write("connection-m365-live-no-settings-fresh", ("connection", "--connector", "m365"), "fresh", 7,
           "native Go (#557): m365 device-code sign-in refuses offline when no app settings are stored"),
    _write("connection-m365-default-no-settings-fresh", ("connection",), "fresh", 7,
           "native Go (#557): default connector (m365) sign-in refuses offline when no app settings are stored"),
    _write("connection-m365-state-fresh", ("connection", "--connector", "m365", "--state"), "fresh", 0,
           "native Go (#557): offline m365 connection state inspection on a fresh database"),
    _write("connection-m365-trial-demo", ("connection", "--connector", "m365"), "demo", 2,
           "native Go (#557): a trial database refuses the m365 connector as a locked registry does"),
    _write("mail-search-m365-fresh", ("mail", "search", "--connector", "m365", "budget"), "fresh", 4,
           "native Go (#557): m365 has no mail search ability, refused natively with capability_missing"),
    Scenario("mail-thread-m365-no-token-v41_populated", 3, True,
             ("--json", "mail", "thread", "--message", "3"), fixture="v41_populated",
             check_db_schema=True, expect_exit=7,
             note="native Go (#557): m365 mail thread routed to Go refuses offline when no token is stored"),
    Scenario("attachment-list-m365-no-token-v41_populated", 3, True,
             ("--json", "attachment", "list", "3"), fixture="v41_populated",
             check_db_schema=True, expect_exit=7,
             note="native Go (#557): m365 attachment list routed to Go refuses offline when no token is stored"),
    Scenario("message-show-fresh-m365-no-token-v41_populated", 3, True,
             ("--json", "message", "show", "1", "--fresh"), fixture="v41_populated",
             check_db_schema=True, expect_exit=7,
             note="native Go (#557): m365 message show --fresh routed to Go refuses offline when no token is stored"),
    Scenario("agenda-list-read-source-m365-no-token-v41_populated", 3, True,
             ("--json", "agenda", "list", "--read-source"), fixture="v41_populated",
             check_db_schema=True, expect_exit=7,
             note="native Go (#557): m365 agenda --read-source routed to Go refuses offline when no token is stored"),
    _write("preflight-open-mail-reply-m365-no-token-v41_populated",
           ("preflight", "open", "--channel", "4", "--action", "mail", "--mail-operation", "reply",
            "--message", "3", "--commitment", "no", "--topic", "fx-dashboard"),
           "v41_populated", 0,
           "native Go (#557): m365 mail reply preflight open warns on missing token and falls back to stored owner address",
           volatile=("$.data.expires_local",),
           seed=("UPDATE passe SET mode='a_sec'",)),
)
