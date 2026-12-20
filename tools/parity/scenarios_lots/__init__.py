"""One module per porting lot (#594): each exports a SCENARIOS tuple, gathered by `scenarios._lot_scenarios()`.

A lot module imports its building blocks from the parent package (`from ..scenario_blocks import Scenario, _write, …`),
never from `scenarios.py`, which would be a circular import. Files load in sorted-name order and their scenarios
come first in epic 3; an underscore prefix excludes a file, and an empty folder is fine.
"""
