"""CLI/JSON parity harness: the Python implementation is the reference, the Go one must answer the same (ADR 0002).

Standard library only (Python 3.12+), nothing to install. Four modules:

- `fixtures`: deterministic SQLite fixtures, built on the fly in a temporary folder, never committed;
- `scenarios`: the declarative manifest of the command lines compared, epic by epic;
- `compare`: the strict comparison of two runs (exit code, JSON envelope, SQLite schema) and its readable report;
- `run`: the command line (`python3 tools/parity/run.py --self-check`, `--go-bin PATH`).

Nothing here reads the owner's configuration, database or accounts: every run gets its own temporary home folder.
"""
import os

TOOLS_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
REPO_ROOT = os.path.dirname(TOOLS_DIR)
