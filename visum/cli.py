"""CLI entrypoint for `visum` (delegates to the core `assistant.cli` module)."""
import sys

from .update_lock import hold

_HELD = hold(sys.argv[1:])      # before any import of `assistant`: never in the middle of an update (visum#177)

from assistant.cli import main  # noqa: E402

__all__ = ["main"]
