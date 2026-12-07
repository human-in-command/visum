"""Test helper: connector secrets kept in a dict instead of the database.

`coffre_en_memoire()` pins the vault on a dict for the whole block: `cli.main` binding and unbinding its own
connection changes nothing, so a test seeds tokens and settings once (`coffre.ecrire`) and every command sees them.
No database is opened for the secrets."""
import contextlib
from unittest import mock

from assistant import coffre


@contextlib.contextmanager
def coffre_en_memoire(store=None):
    store = {} if store is None else store
    with mock.patch.object(coffre, "lier", lambda source: None), \
            mock.patch.object(coffre, "delier", lambda: None), \
            mock.patch.dict(coffre._source, {"con": store}):
        yield store


def epingler(test, store=None):
    """setUp form: pins the vault on a dict until the test ends; returns the dict."""
    gestion = coffre_en_memoire(store)
    store = gestion.__enter__()
    test.addCleanup(gestion.__exit__, None, None, None)
    return store
