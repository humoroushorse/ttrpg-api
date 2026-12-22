"""A d20 roll to add some excitement to the tests."""

import random


def test_roll_d20(skip_d20: bool) -> None:
    """Fails only on a nat 1. Skip it with SKIP_D20=1 (make test-integration) or --skip-d20=1."""
    if skip_d20:
        return
    roll = random.randint(1, 20)
    print(f"D20 result: {roll}")  # noqa: T201
    assert roll > 1, "Oh no, you rolled a nat 1! Critical Fail!"
