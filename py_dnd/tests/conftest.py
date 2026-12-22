"""Shared test setup: a seeded random for every run, and the d20.

Each run seeds Python's random and prints the seed in pytest's header; pass it back to repeat the run's random picks:
``make test-integration SEED=1234`` (or ``pytest --seed=1234``). ``SKIP_D20=1`` (``--skip-d20=1``) skips the roll.
"""

import random
import sys

import pytest

TRUE = {"1", "true", "yes", "on"}
SEED = pytest.StashKey[int]()


def pytest_addoption(parser: pytest.Parser) -> None:
    """--seed and --skip-d20."""
    parser.addoption("--seed", action="store", default="", help="Seed random with this, to repeat a run.")
    parser.addoption("--skip-d20", action="store", default="", help="Skip the nat 1 roll (1, true, yes or on).")


def pytest_configure(config: pytest.Config) -> None:
    """Seed random before any test module is imported, so module-level picks repeat too."""
    raw = str(config.getoption("--seed")).strip()
    config.stash[SEED] = int(raw) if raw.isdigit() else random.randrange(sys.maxsize)


def pytest_report_header(config: pytest.Config) -> str:
    """The seed, in the header of every run."""
    return f"random seed: {config.stash[SEED]} (repeat with SEED={config.stash[SEED]})"


@pytest.fixture(scope="session", autouse=True)
def random_seed(pytestconfig: pytest.Config) -> int:
    """Random, seeded once for the session."""
    seed = pytestconfig.stash[SEED]
    random.seed(seed)
    return seed


@pytest.fixture
def skip_d20(pytestconfig: pytest.Config) -> bool:
    """--skip-d20: don't roll the d20."""
    return str(pytestconfig.getoption("--skip-d20")).strip().lower() in TRUE
