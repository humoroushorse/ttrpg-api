"""modifier target names.

A character modifier's target takes the atoms' names: a roll's where there is a roll (save.all -> saving_throw,
save.dex -> saving_throw:dex, skill.stealth -> ability_check:stealth, attack.melee -> attack:melee) and a number's
otherwise, with a colon (ability.str -> ability:str, speed.walk -> speed:walk, hp.max -> hp:max). ac, initiative and
defense stay as they are.

Revision ID: a9c4e7b2d5f8
Revises: f3b8d1c6a2e5
Create Date: 2026-12-26 12:00:00.000000

"""

from collections.abc import Sequence

from alembic import op

# revision identifiers, used by Alembic.
revision: str = "a9c4e7b2d5f8"
down_revision: str | None = "f3b8d1c6a2e5"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000022_modifier_target_names; the statements are the same.


def upgrade() -> None:
    op.execute(
        r"""
        UPDATE dnd.character_modifier SET target = CASE
            WHEN target = 'save.all' THEN 'saving_throw'
            WHEN target LIKE 'save.%' THEN 'saving_throw:' || substr(target, 6)
            WHEN target LIKE 'skill.%' THEN 'ability_check:' || substr(target, 7)
            ELSE replace(target, '.', ':')
        END
        WHERE target ~ '^(ability|save|skill|passive|speed|sense|hp|spell|attack)\.[a-z_]+$'
        """
    )


def downgrade() -> None:
    op.execute(
        r"""
        UPDATE dnd.character_modifier SET target = CASE
            WHEN target = 'saving_throw' THEN 'save.all'
            WHEN target LIKE 'saving_throw:%' THEN 'save.' || substr(target, 14)
            WHEN target LIKE 'ability_check:%' THEN 'skill.' || substr(target, 15)
            ELSE replace(target, ':', '.')
        END
        WHERE target = 'saving_throw'
            OR target ~ '^(ability|saving_throw|ability_check|passive|speed|sense|hp|spell|attack):[a-z_]+$'
        """
    )
