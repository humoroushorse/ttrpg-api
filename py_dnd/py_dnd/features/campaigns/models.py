"""SQLAlchemy Tables: campaigns, which characters are in them (CHARACTER_PLAN.md section 4), the party's stash, the
campaign's change log, its log of chat and play, and the game in progress: each character's state in play and the
spells it has going (docs/vtt/lld-dnd.md, "Group inventory", "Campaign log").

The table's own state (scenes, tokens, the fight, where a cast's area goes) is go_dnd's, in schema dnd_vtt.
"""

import datetime
import uuid
from typing import Any

from sqlalchemy import (
    CheckConstraint,
    DateTime,
    ForeignKey,
    Index,
    SmallInteger,
    UniqueConstraint,
    Uuid,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import ARRAY, JSONB
from sqlalchemy.orm import Mapped, mapped_column

from py_dnd.database.base_class import DndSchemaBase
from py_dnd.shared.models import USER_ID_FK, MixinBookeeping, MixinSoftDelete, soft_delete_index

EMPTY_JSON_OBJECT = text("'{}'::jsonb")


class Campaign(MixinBookeeping, MixinSoftDelete, DndSchemaBase):
    """A campaign: its DM and the rules characters built for it follow."""

    __tablename__ = "campaign"
    __table_args__ = (
        Index("ix_dnd_campaign_owner_id", "owner_id"),
        soft_delete_index("campaign"),
        {"schema": "dnd"},
    )

    id: Mapped[uuid.UUID] = mapped_column(primary_key=True, server_default=text("uuidv7()"))
    # a permanent DM (also a campaign_member row). RESTRICT: deleting the user means deleting or
    # handing over their campaigns first (the purge job decides)
    owner_id: Mapped[uuid.UUID] = mapped_column(ForeignKey(USER_ID_FK, ondelete="RESTRICT"), nullable=False)
    name: Mapped[str] = mapped_column(nullable=False)
    description: Mapped[str] = mapped_column(server_default="", nullable=False)
    # the rule set (CHARACTER_PLAN.md section 3); the API validates it and fills in defaults
    rules: Mapped[dict[str, Any]] = mapped_column(server_default=EMPTY_JSON_OBJECT, nullable=False)
    # {access: {invite, party_sheets}}; later the VTT's (reactions, health cues, grid)
    settings: Mapped[dict[str, Any]] = mapped_column(server_default=EMPTY_JSON_OBJECT, nullable=False)
    # the party's stash's coins: {cp, sp, ep, gp, pp}, no history
    currency: Mapped[dict[str, Any]] = mapped_column(server_default=EMPTY_JSON_OBJECT, nullable=False)


class CampaignMember(MixinBookeeping, DndSchemaBase):
    """Who's in a campaign, as a DM or a player. The owner is always a DM."""

    __tablename__ = "campaign_member"
    __table_args__ = (
        CheckConstraint("role IN ('dm', 'player')", name="role"),
        CheckConstraint("roll_share IN ('everyone', 'dms', 'self')", name="roll_share"),
        Index("ix_dnd_campaign_member_user_id", "user_id"),
        {"schema": "dnd"},
    )

    campaign_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.campaign.id", ondelete="CASCADE"), primary_key=True)
    user_id: Mapped[uuid.UUID] = mapped_column(ForeignKey(USER_ID_FK, ondelete="CASCADE"), primary_key=True)
    role: Mapped[str] = mapped_column(server_default="player", nullable=False)
    # who their rolls go to, at the table and in the log: everyone, them and the DMs (dms), or only them (self)
    roll_share: Mapped[str] = mapped_column(server_default="everyone", nullable=False)


class CampaignInvite(MixinBookeeping, DndSchemaBase):
    """An invite to join a campaign as a player.

    A link (token_hash) works for anyone signed in until it expires, is revoked or runs out of uses; a
    user's invite (user_id) waits for them to accept or decline. created_by is who invited.
    """

    __tablename__ = "campaign_invite"
    __table_args__ = (
        CheckConstraint("(token_hash IS NULL) <> (user_id IS NULL)", name="link_or_user"),
        CheckConstraint("max_uses IS NULL OR max_uses > 0", name="max_uses"),
        UniqueConstraint("token_hash", name="uq_campaign_invite_token_hash"),
        Index("ix_dnd_campaign_invite_campaign_id", "campaign_id"),
        Index("ix_dnd_campaign_invite_user_id", "user_id"),
        {"schema": "dnd"},
    )

    id: Mapped[uuid.UUID] = mapped_column(primary_key=True, server_default=text("uuidv7()"))
    campaign_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.campaign.id", ondelete="CASCADE"), nullable=False)
    # sha256 of the link's token, hex; the token itself is shown once and never stored
    token_hash: Mapped[str | None] = mapped_column(nullable=True)
    user_id: Mapped[uuid.UUID | None] = mapped_column(ForeignKey(USER_ID_FK, ondelete="CASCADE"), nullable=True)
    expires_at: Mapped[datetime.datetime] = mapped_column(DateTime(timezone=True), nullable=False)
    # null: any number of uses until it expires
    max_uses: Mapped[int | None] = mapped_column(nullable=True)
    uses: Mapped[int] = mapped_column(server_default="0", nullable=False)
    # revoked by a DM, or declined by the invited user
    revoked_at: Mapped[datetime.datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)
    revoked_by: Mapped[uuid.UUID | None] = mapped_column(ForeignKey(USER_ID_FK, ondelete="RESTRICT"), nullable=True)


class CampaignCharacter(MixinBookeeping, DndSchemaBase):
    """A character in a campaign. Joining changes nothing on the character."""

    __tablename__ = "campaign_character"
    __table_args__ = (
        # one campaign at a time
        UniqueConstraint("character_id"),
        {"schema": "dnd"},
    )

    campaign_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.campaign.id", ondelete="CASCADE"), primary_key=True)
    character_id: Mapped[uuid.UUID] = mapped_column(
        ForeignKey("dnd.character.id", ondelete="CASCADE"), primary_key=True
    )
    # warnings the DM accepted after a rules change
    approved_exceptions: Mapped[list[dict[str, Any]]] = mapped_column(
        server_default=text("'[]'::jsonb"), nullable=False
    )


class CampaignItem(MixinBookeeping, DndSchemaBase):
    """An item in the party's stash (catalog or custom): anyone in the party puts it in or takes it out."""

    __tablename__ = "campaign_item"
    __table_args__ = (
        CheckConstraint("item_id IS NOT NULL OR custom_name IS NOT NULL", name="item_or_custom"),
        CheckConstraint("quantity >= 1", name="quantity"),
        CheckConstraint("charges_used BETWEEN 0 AND 100", name="charges_used"),
        Index("ix_dnd_campaign_item_campaign_id", "campaign_id"),
        {"schema": "dnd"},
    )

    id: Mapped[uuid.UUID] = mapped_column(primary_key=True, server_default=text("uuidv7()"))
    campaign_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.campaign.id", ondelete="CASCADE"), nullable=False)
    # null for a custom item
    item_id: Mapped[uuid.UUID | None] = mapped_column(ForeignKey("dnd.item.id"), nullable=True)
    custom_name: Mapped[str | None] = mapped_column(nullable=True)
    custom_description: Mapped[str | None] = mapped_column(nullable=True)
    quantity: Mapped[int] = mapped_column(server_default="1", nullable=False)
    note: Mapped[str | None] = mapped_column(nullable=True)
    # how many it has is read from its text ("has 7 charges"); these stay with it wherever it goes
    charges_used: Mapped[int] = mapped_column(SmallInteger, server_default="0", nullable=False)
    # a DM's: listed under Quest items for the whole party; holder_hidden keeps who has it from players
    quest: Mapped[bool] = mapped_column(server_default="false", nullable=False)
    holder_hidden: Mapped[bool] = mapped_column(server_default="false", nullable=False)


class CampaignChange(DndSchemaBase):
    """The campaign's audit log: one row per change to its stash, written in the same transaction.

    Append-only, so it has created_* but no updated_*. A move involving a character is logged on its
    character_change too.
    """

    __tablename__ = "campaign_change"
    __table_args__ = (
        Index("ix_dnd_campaign_change_campaign_id_created_at", "campaign_id", "created_at"),
        {"schema": "dnd"},
    )

    id: Mapped[uuid.UUID] = mapped_column(primary_key=True, server_default=text("uuidv7()"))
    campaign_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.campaign.id", ondelete="CASCADE"), nullable=False)
    created_at: Mapped[datetime.datetime] = mapped_column(
        DateTime(timezone=True), server_default=func.now(), nullable=False
    )
    created_by: Mapped[uuid.UUID] = mapped_column(ForeignKey(USER_ID_FK, ondelete="RESTRICT"), nullable=False)
    # stash.add, stash.update, stash.remove, item.move, coins.move, coins.split, ...
    action: Mapped[str] = mapped_column(nullable=False)
    # the changed row: campaign_item + its id, ...
    entity: Mapped[str | None] = mapped_column(nullable=True)
    entity_id: Mapped[uuid.UUID | None] = mapped_column(nullable=True)
    before: Mapped[Any | None] = mapped_column(JSONB, nullable=True)
    after: Mapped[Any | None] = mapped_column(JSONB, nullable=True)
    note: Mapped[str | None] = mapped_column(nullable=True)
    # the client's operation id: a replayed operation is applied once
    op_id: Mapped[uuid.UUID | None] = mapped_column(unique=True, nullable=True)


class CharacterState(MixinBookeeping, DndSchemaBase):
    """A character's state in play: hit points, effects, exhaustion, death saves, concentration, spell slots and
    limited uses used. The character's, in a campaign or not; joining or leaving one keeps it. No row: never changed
    (full hit points, nothing used).
    """

    __tablename__ = "character_state"
    __table_args__ = (
        CheckConstraint("hp_current >= 0 AND hp_max >= 1 AND hp_temp >= 0 AND armor_class >= 0", name="hp"),
        CheckConstraint("jsonb_typeof(effects) = 'array'", name="effects"),
        CheckConstraint("exhaustion BETWEEN 0 AND 6", name="exhaustion"),
        CheckConstraint("death_successes BETWEEN 0 AND 3 AND death_failures BETWEEN 0 AND 3", name="death_saves"),
        CheckConstraint("cardinality(slots_used) <= 9 AND pact_slots_used >= 0", name="slots"),
        CheckConstraint("jsonb_typeof(uses_used) = 'object'", name="uses"),
        # what a caster's concentration holds up, what a turn ends (effects @> ...)
        Index(
            "ix_dnd_character_state_effects",
            "effects",
            postgresql_using="gin",
            postgresql_ops={"effects": "jsonb_path_ops"},
            postgresql_where=text("effects <> '[]'::jsonb"),
        ),
        {"schema": "dnd"},
    )

    character_id: Mapped[uuid.UUID] = mapped_column(
        ForeignKey("dnd.character.id", ondelete="CASCADE"), primary_key=True
    )
    # null: full; hp_max and armor_class are the sheet's, kept from the last read of it
    hp_current: Mapped[int | None] = mapped_column(nullable=True)
    hp_max: Mapped[int | None] = mapped_column(nullable=True)
    hp_temp: Mapped[int] = mapped_column(server_default="0", nullable=False)
    armor_class: Mapped[int | None] = mapped_column(nullable=True)
    # conditions, spells' effects, curses: [{id, name, kind, polarity, visibility, ...}]
    effects: Mapped[list[dict[str, Any]]] = mapped_column(server_default=text("'[]'::jsonb"), nullable=False)
    exhaustion: Mapped[int] = mapped_column(SmallInteger, server_default="0", nullable=False)
    death_successes: Mapped[int] = mapped_column(SmallInteger, server_default="0", nullable=False)
    death_failures: Mapped[int] = mapped_column(SmallInteger, server_default="0", nullable=False)
    # three death save successes: it stays at 0 hit points but rolls no more (the counts are back to 0)
    stable: Mapped[bool] = mapped_column(server_default=text("false"), nullable=False)
    # damage while concentrating: the Constitution save waiting to be rolled (the higher of two); null for none
    concentration_save_dc: Mapped[int | None] = mapped_column(SmallInteger, nullable=True)
    # used per spell level, 1 to 9 (index 1 is level 1); empty: none used. A long rest empties it
    slots_used: Mapped[list[int]] = mapped_column(
        ARRAY(SmallInteger), server_default=text("'{}'::smallint[]"), nullable=False
    )
    # a warlock's pact slots used; a short rest empties them
    pact_slots_used: Mapped[int] = mapped_column(SmallInteger, server_default="0", nullable=False)
    # used per limited use key (resource:rages, feature:<slug>, ...); missing: none used. Rests give them back
    uses_used: Mapped[dict[str, Any]] = mapped_column(server_default=EMPTY_JSON_OBJECT, nullable=False)


class ActiveSpell(MixinBookeeping, DndSchemaBase):
    """A spell a character cast that's still going, in a campaign or not. Where its area goes on the map and its clock
    in a fight are the table's (go_dnd's dnd_vtt.active_spell_table), for one cast in a campaign.
    """

    __tablename__ = "active_spell"
    __table_args__ = (
        # the table's part of it (dnd_vtt) points at both
        UniqueConstraint("campaign_id", "id", name="uq_active_spell_campaign_id_id"),
        CheckConstraint("level BETWEEN 0 AND 9", name="level"),
        CheckConstraint("slot IN ('slot', 'pact', 'none')", name="slot"),
        CheckConstraint("char_length(spell_name) BETWEEN 1 AND 200", name="spell_name"),
        Index("ix_dnd_active_spell_campaign_id_character_id", "campaign_id", "character_id"),
        Index("ix_dnd_active_spell_character_id", "character_id"),
        # a caster concentrates on one spell at a time: this row is its concentration
        Index(
            "uq_dnd_active_spell_concentration", "character_id", unique=True, postgresql_where=text("concentration")
        ),
        {"schema": "dnd"},
    )

    id: Mapped[uuid.UUID] = mapped_column(primary_key=True, server_default=text("uuidv7()"))
    # the campaign it was cast in; null without one
    campaign_id: Mapped[uuid.UUID | None] = mapped_column(
        ForeignKey("dnd.campaign.id", ondelete="SET NULL"), nullable=True
    )
    # the caster
    character_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.character.id", ondelete="CASCADE"), nullable=False)
    # the catalog spell; its name stays if the spell is deleted
    spell_id: Mapped[uuid.UUID | None] = mapped_column(ForeignKey("dnd.spell.id", ondelete="SET NULL"), nullable=True)
    spell_name: Mapped[str] = mapped_column(nullable=False)
    # the level cast at; 0 for a cantrip
    level: Mapped[int] = mapped_column(SmallInteger, nullable=False)
    # what it spent: a slot of that level, a pact slot, or nothing (a scroll, the DM's say-so, a cantrip)
    slot: Mapped[str] = mapped_column(nullable=False)
    # held up by the caster's concentration: it ends when that does
    concentration: Mapped[bool] = mapped_column(server_default="false", nullable=False)
    # {amount, unit}, as an effect's
    duration: Mapped[dict[str, Any] | None] = mapped_column(nullable=True)
    # what's left of a duration counted in rounds, kept when a fight ends
    rounds_left: Mapped[int | None] = mapped_column(nullable=True)


class CampaignClock(MixinBookeeping, DndSchemaBase):
    """The campaign's time in its world: the day, counted from 1, and the time in minutes after midnight, in quarter
    hours. Without an exact time, minute is the start of the part of the day it's in (Dawn, Dusk, the campaign's
    own). No row: day 1, morning.
    """

    __tablename__ = "campaign_clock"
    __table_args__ = (
        CheckConstraint("day BETWEEN 1 AND 100000", name="day"),
        CheckConstraint("minute BETWEEN 0 AND 1439 AND minute % 15 = 0", name="minute"),
        {"schema": "dnd"},
    )

    campaign_id: Mapped[uuid.UUID] = mapped_column(ForeignKey("dnd.campaign.id", ondelete="CASCADE"), primary_key=True)
    day: Mapped[int] = mapped_column(server_default="1", nullable=False)
    minute: Mapped[int] = mapped_column(SmallInteger, server_default="420", nullable=False)
    # false: only the part of the day is known, and rests don't move it
    exact: Mapped[bool] = mapped_column(server_default="false", nullable=False)


class PlayLog(MixinBookeeping, DndSchemaBase):
    """The play log: a campaign's chat, whispers and what happens in play, each entry to its audience; or a character
    with no campaign's own (campaign_id null), for its owner and editors.

    Kinds: rolls, spells, items, rests and the clock besides chat. An entry made in a fight carries its encounter (a
    dnd_vtt row, so no foreign key) and goes when the fight ends. go_dnd's daily job trims private entries and old ones.
    """

    __tablename__ = "play_log"
    __table_args__ = (
        CheckConstraint("campaign_id IS NOT NULL OR character_id IS NOT NULL", name="campaign_or_character"),
        CheckConstraint("kind IN ('chat', 'rolls', 'spells', 'items', 'rest_time', 'combat')", name="kind"),
        CheckConstraint("audience IN ('all', 'dms', 'self', 'self_dms', 'users')", name="audience"),
        CheckConstraint("(audience = 'users') = (cardinality(recipients) > 0)", name="recipients"),
        CheckConstraint("char_length(speaker) BETWEEN 1 AND 200", name="speaker"),
        CheckConstraint("char_length(body) <= 2000", name="body"),
        CheckConstraint("jsonb_typeof(payload) = 'object'", name="payload"),
        # a page of the log, newest first (ids are uuidv7, so in time order)
        Index("ix_dnd_play_log_campaign_id_id", "campaign_id", "id"),
        # a fight's entries, deleted when it ends
        Index("ix_dnd_play_log_encounter_id", "encounter_id", postgresql_where=text("encounter_id IS NOT NULL")),
        # the daily trims: old entries, and private ones sooner
        Index("ix_dnd_play_log_created_at", "created_at"),
        Index(
            "ix_dnd_play_log_private_created_at",
            "created_at",
            postgresql_where=text("audience IN ('self', 'self_dms', 'users')"),
        ),
        # how much someone wrote in the last seconds (the rate limit)
        Index("ix_dnd_play_log_created_by_created_at", "created_by", "created_at"),
        # a character's own log, newest first
        Index("ix_dnd_play_log_character_id_id", "character_id", "id", postgresql_where=text("campaign_id IS NULL")),
        {"schema": "dnd"},
    )

    id: Mapped[uuid.UUID] = mapped_column(primary_key=True, server_default=text("uuidv7()"))
    # null: a character's own log (character_id)
    campaign_id: Mapped[uuid.UUID | None] = mapped_column(
        ForeignKey("dnd.campaign.id", ondelete="CASCADE"), nullable=True
    )
    # chat, rolls, spells (and abilities), items, rest_time (rests and the clock), combat (a fight's summary): the
    # log's filters
    kind: Mapped[str] = mapped_column(nullable=False)
    encounter_id: Mapped[uuid.UUID | None] = mapped_column(nullable=True)
    # all, dms, self (whoever made it), self_dms, users (a whisper: whoever made it and the recipients)
    audience: Mapped[str] = mapped_column(server_default="all", nullable=False)
    recipients: Mapped[list[uuid.UUID]] = mapped_column(
        ARRAY(Uuid), server_default=text("'{}'::uuid[]"), nullable=False
    )
    # the character it's about or spoken as
    character_id: Mapped[uuid.UUID | None] = mapped_column(
        ForeignKey("dnd.character.id", ondelete="SET NULL"), nullable=True
    )
    # the name it shows under, as it was when written
    speaker: Mapped[str] = mapped_column(nullable=False)
    # a message's text, or what happened: "cast Fireball at 3rd level"
    body: Mapped[str] = mapped_column(server_default="", nullable=False)
    # the details a kind shows (a roll's dice and total, a spell's level), by kind
    payload: Mapped[dict[str, Any]] = mapped_column(server_default=EMPTY_JSON_OBJECT, nullable=False)
    edited_at: Mapped[datetime.datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)
    # the client's operation id: a message sent again is written once
    op_id: Mapped[uuid.UUID | None] = mapped_column(unique=True, nullable=True)
