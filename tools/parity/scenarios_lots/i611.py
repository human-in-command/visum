"""Parity scenarios for issue #611: native Go live `connection` for the connectors configured by settings."""

from ..scenario_blocks import _write

# Offline: the fixtures store no settings for these connectors, so both sides answer before any network call.
SCENARIOS = tuple(
    _write("connection-live-%s-no-settings-fresh" % name, ("connection", "--connector", connector), "fresh", 0,
           "native Go (#611): the live check answers disconnected when no settings are stored")
    for name, connector in (("imap", "imap"), ("sms", "sms_gateway"), ("whatsapp", "whatsapp"),
                            ("gmessages", "gmessages"))
)
