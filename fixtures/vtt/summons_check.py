"""Summons from spells (docs/vtt/lld-dnd.md, "Spells tab and cast areas"), for table_check.py: what a spell can
summon, and summon.place putting one creature down as a character's summon, from a spell's option or none. Needs the
2024 spells and monsters loaded, and TABLE_ALLOW_NON_SRD on (local development's default): summon stat blocks aren't
in the SRD. Run on a scene all three are on; it removes what it adds and puts the summons settings back.
"""
import uuid
from checklib import expect, got, status, typed


def check_summons(ctx, dm, p2, out, s_dm, ezmerelda, ismark, command):
    """dm on pod A, p2 on pod B; p2 plays Ezmerelda"""
    vtt, sid = ctx['vtt'], ctx['scene_id']

    def spell(name, year=2024):
        found = dm.call('GET', f'/spells/query?name={name.replace(" ", "%20")}&fields=id,name,dnd_version_year&limit=20')[1]
        return next((s for s in (found or {}).get('entities', [])
                     if s['name'] == name and s['dnd_version_year'] == year), None)

    beast, familiar, fireball = spell('Summon Beast'), spell('Find Familiar'), spell('Fireball')
    if not (beast and familiar and fireball):
        print('summons: skipped (no 2024 Summon Beast, Find Familiar or Fireball in the catalog)')
        return

    def summons(user, spell_id, want=200, label='reads what it summons'):
        return status(user, 'GET', f'{vtt}/spells/{spell_id}/summons', want, label) or {}

    print('summons: what a spell summons')
    beasts = summons(p2, beast['id'], label='reads what Summon Beast summons')
    option = (beasts.get('options') or [{}])[0]
    expect('one option: the Bestial Spirit, obeying its caster, one of it',
           (len(beasts.get('options') or []), option.get('label'), option.get('control'), option.get('count'),
            [c.get('slug') for c in option.get('creatures') or []]),
           (1, 'Bestial Spirit', 'obeys_you', 1, ['bestial-spirit']))
    familiars = summons(dm, familiar['id'], label='reads what Find Familiar summons')
    options = familiars.get('options') or []
    expect('two options: its list, and any beast of CR 0', (len(options),
           len((options or [{}])[0].get('creatures') or []) > 5, 'CR 0' in (options[1:] or [{}])[0].get('label', '')),
           (2, True, True))
    expect('Fireball summons nothing', summons(dm, fireball['id'], label='reads Fireball').get('options'), [])
    summons(dm, str(uuid.uuid4()), 404, 'reads a spell that isn\'t there')
    summons(out, beast['id'], 404, 'reads it (not in the campaign)')
    spirit = (option.get('creatures') or [{}])[0]
    cat = next((c for c in (options or [{}])[0].get('creatures') or [] if c.get('slug') == 'cat'), {})

    print('summons: placing them')
    place = dict(scene_id=sid, type='summon.place', monster_id=spirit.get('id'), controller_character_id=ezmerelda,
                 spell_id=beast['id'], x=30, y=30)
    command(p2, 403, 'summons while only DMs place summons', **place)
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'lets players place summons', {'summons': 'players'})
    command(p2, 422, 'summons a cat with Summon Beast', **{**place, 'monster_id': cat.get('id')})
    command(p2, 422, 'names an option the spell doesn\'t have', **{**place, 'option': 3})
    command(p2, 403, 'summons it for Ismark', **{**place, 'controller_character_id': ismark})
    summoned = (command(p2, 200, 'summons the Bestial Spirit for Ezmerelda', **place) or {}).get('token') or {}
    # a spirit's hit points follow the spell's level, which the catalog doesn't hold as a number yet (TODO.md)
    expect('Ezmerelda\'s party summon, unnumbered, with no hit points yet',
           (summoned.get('name'), summoned.get('disposition'), summoned.get('controller_character_id'),
            (summoned.get('health') or {}).get('hp_current'), summoned.get('number')),
           ('Bestial Spirit', 'party', ezmerelda, None, None))
    got(s_dm, 'the spirit', typed('token.added', id=summoned.get('id')))
    expect('players aren\'t told which catalog monster it is', 'monster_id' in summoned and summoned['monster_id'], False)
    first = (command(p2, 200, 'summons a cat with no spell, as "Cat 1"', scene_id=sid, type='summon.place',
                     monster_id=cat.get('id'), controller_character_id=ezmerelda, name='Cat 1', x=32, y=30)
             or {}).get('token') or {}
    expect('named as asked, with its hit points', (first.get('name'), (first.get('health') or {}).get('hp_current') is not None),
           ('Cat 1', True))
    command(p2, 422, 'names an option with no spell', scene_id=sid, type='summon.place', monster_id=cat.get('id'),
            controller_character_id=ezmerelda, option=0, x=33, y=30)
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'caps summons at 2 a character', {'summons_per_character': 2})
    command(p2, 409, 'summons a third', scene_id=sid, type='summon.place', monster_id=cat.get('id'),
            controller_character_id=ezmerelda, x=34, y=30)
    dm_cat = (command(dm, 200, 'summons a third for her anyway (DMs aren\'t capped)', scene_id=sid,
                      type='summon.place', monster_id=cat.get('id'), controller_character_id=ezmerelda, x=35, y=30)
              or {}).get('token') or {}
    for token in (summoned, first, dm_cat):
        command(dm, 200, f'removes {token.get("name") or "a summon"}', scene_id=sid, type='token.remove',
                token_id=token.get('id'))
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'puts the summons settings back',
           {'summons': 'dms', 'summons_per_character': 8})
