"""Casting and active spells (docs/vtt/lld-dnd.md, "Casting from the sheet and active spells"), for table_check.py: a
cast spends a slot of its level and is kept as an active spell; a concentration cast ends the one before; no slot left
is a 409, and casting without one follows the table's setting; a cast's area goes on the map with it, now or later,
and ends with it; cancel gives the slot back; slots.update and rests change the slots. Only the DMs and the caster's
player hear of its spells. Run with dm, p2 and p1 on scene_id; it makes its own cleric and takes her away again.
"""
from checklib import expect, got, not_got, status


def check_spells(ctx, dm, p2, p1, s_dm, s_p2, s_p1, command, out_user):
    """dm and p1 on pod A, p2 on pod B"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']

    def catalog(entity, name, year=2024):
        found = dm.call('GET', f'/{entity}/query?name={name.replace(" ", "%20")}&fields=id,name,dnd_version_year&limit=20')[1]
        rows = [e for e in (found or {}).get('entities', []) if e['name'] == name]
        return next((e for e in rows if e.get('dnd_version_year') == year), rows[0] if rows else None)

    cleric = catalog('classes', 'Cleric')
    spells = {name: catalog('spells', name) for name in ('Bless', 'Shield of Faith', 'Sacred Flame', 'Spirit Guardians')}
    if not cleric or not all(spells.values()):
        print('spells: skipped (no Cleric, Bless, Shield of Faith, Sacred Flame or Spirit Guardians in the catalog)')
        return
    bless, faith, flame, guardians = (spells[n]['id'] for n in ('Bless', 'Shield of Faith', 'Sacred Flame', 'Spirit Guardians'))

    print('spells: a 1st-level cleric')
    kira = status(p2, 'POST', '/characters', 200, 'creates Kira', {'name': 'Spells check: Kira', 'campaign_id': cid})['id']
    status(p2, 'PUT', f'/characters/{kira}/levels/1', 200, 'makes her a cleric', {'class_id': cleric['id'], 'hp_method': 'average'})
    token = command(dm, 200, 'places Kira', scene_id=sid, type='token.add', kind='character', character_id=kira, x=25,
                    y=25)['token']

    def card(user=p2):
        return user.call('GET', f'{vtt}/characters/{kira}')[1] or {}

    def used():
        return (card().get('health') or {}).get('slots_used')

    def active(user=p2):
        return [s for s in (user.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('active_spells', [])
                if s['character_id'] == kira]

    def cast(user, want, label, **body):
        return command(user, want, label, scene_id=sid, type='spell.cast', character_id=kira, **body)

    def spell_event(kind, name, reason=None):
        """reason: a spell.ended's, as streams keep the earlier ones of the same spell not taken yet"""
        def match(e):
            if e.get('event') != kind:
                return False
            payload = (e['data'] or {}).get('payload') or {}
            return ((payload.get('spell') or payload).get('spell_name') == name
                    and (reason is None or payload.get('reason') == reason))
        return match

    slots = (card().get('stats') or {}).get('slots') or []
    expect('her card: two 1st-level slots and no others, none used', (slots[:1], sum(slots), used()), ([2], 2, None))

    print('spells: the sheet\'s Spells card')
    status(p2, 'PUT', f'/characters/{kira}/prepared-spells/{bless}', 200, 'prepares Bless')
    listed = status(p2, 'GET', f'/characters/{kira}/spells', 200, 'reads her spells') or {}
    mine = {s['name']: s for s in listed.get('spells', [])}
    expect('Bless, from her class, an action, on concentration',
           [(s.get('from'), s.get('uses'), s.get('concentration'), s.get('yours')) for s in [mine.get('Bless', {})]],
           [('class', 'action', True, True)])
    status(out_user, 'GET', f'/characters/{kira}/spells', 404, 'reads them (someone else\'s character)')
    expect('her card says she may cast without a slot here, and has no spells going',
           (card().get('can_cast_without_slot'), card().get('active_spells', [])), (True, []))
    expect('another player\'s copy of her card has neither', ('can_cast_without_slot' in card(p1), 'active_spells' in card(p1)),
           (False, False))

    print('spells: casting spends a slot, concentration ends the one before')
    cast(p1, 403, 'casts as Kira (not theirs)', spell_id=bless)
    cast(p2, 422, 'casts Bless as a cantrip', spell_id=bless, level=0)
    cast(p2, 409, 'casts Bless at 3rd level (no 3rd-level slots)', spell_id=bless, level=3)
    cast(p2, 422, 'casts a spell that isn\'t in the catalog', spell_id='00000000-0000-7000-8000-000000000000')
    cast(p2, 200, 'casts Bless, on concentration, for a minute', spell_id=bless, concentration=True, duration_amount=1,
         duration_unit='minutes')
    got(s_p2, 'Bless started', spell_event('spell.started', 'Bless'))
    got(s_dm, 'Bless started', spell_event('spell.started', 'Bless'))
    not_got(s_p1, 'Kira\'s Bless', spell_event('spell.started', 'Bless'))
    first = active()
    expect('one active spell: 1st level, a slot, concentration, no map',
           [(s['spell_name'], s['level'], s['slot'], s['concentration'], s['placement'], s.get('duration')) for s in first],
           [('Bless', 1, 'slot', True, 'none', {'amount': 1, 'unit': 'minutes'})])
    expect('one slot used, and she concentrates on Bless', (used(), (card().get('health') or {}).get('concentrating_on')),
           ([1], 'Bless'))
    expect('the other player\'s state has none of her spells', active(p1), [])
    cast(p2, 200, 'casts Shield of Faith on concentration', spell_id=faith, concentration=True)
    ended = got(s_p2, 'Bless ended, as concentration moved on', spell_event('spell.ended', 'Bless'))
    expect('because of concentration', (((ended or {}).get('data') or {}).get('payload') or {}).get('reason'), 'concentration')
    expect('Shield of Faith alone, both slots used', ([s['spell_name'] for s in active()], used()), (['Shield of Faith'], [2]))

    print('spells: no slot left')
    cast(p2, 409, 'casts Bless with no 1st-level slot left', spell_id=bless)
    cast(p2, 200, 'casts it without a slot', spell_id=bless, slot='none')
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'keeps casting without a slot to the DMs', {'cast_without_slot': 'dms'})
    cast(p2, 403, 'casts without a slot now', spell_id=bless, slot='none')
    cast(dm, 200, 'casts it for her without a slot', spell_id=bless, slot='none')
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'lets players cast without a slot again', {'cast_without_slot': 'players'})
    cast(p2, 422, 'casts a cantrip with a slot', spell_id=flame, slot='slot')
    cast(p2, 200, 'casts Sacred Flame, a cantrip', spell_id=flame)
    expect('still two slots used', used(), [2])
    for s in active():
        command(p2, 200, f'ends {s["spell_name"]}', scene_id=sid, type='spell.end', active_spell_id=s['id'])
    expect('none left, nor her concentration', (active(), (card().get('health') or {}).get('concentrating_on')), ([], None))

    print('spells: rests and slots by hand')
    command(p1, 403, 'rests Kira', scene_id=sid, type='rest', rest='long', character_ids=[kira])
    command(p2, 200, 'takes a short rest', scene_id=sid, type='rest', rest='short', character_ids=[kira])
    expect('a short rest gives no spell slots back', used(), [2])
    command(dm, 200, 'gives the party a long rest', scene_id=sid, type='rest', rest='long', character_ids=[kira])
    expect('every slot back', used(), None)
    command(p2, 200, 'marks a slot used', scene_id=sid, type='slots.update', character_id=kira, slots_used=[1])
    expect('one used', used(), [1])
    command(p1, 403, 'marks her slots', scene_id=sid, type='slots.update', character_id=kira, slots_used=[2])
    command(p2, 422, 'marks ten levels', scene_id=sid, type='slots.update', character_id=kira, slots_used=[0] * 10)
    command(p2, 200, 'undoes it', scene_id=sid, type='health.undo', character_id=kira)
    expect('none used again', used(), None)

    print('spells: a cast\'s area goes with it')
    ring = [[24, 24, 26], [25, 24, 26], [26, 24, 26]]
    command(p2, 403, 'casts Spirit Guardians with an area (only DMs draw spell areas)', scene_id=sid, type='spell.cast',
            character_id=kira, spell_id=guardians, level=3, slot='none', area={'cells': ring})
    cast(dm, 422, 'casts it with an area and waiting', spell_id=guardians, level=3, slot='none', area={'cells': ring},
         waiting=True)
    cast(dm, 422, 'casts it with an area naming its kind', spell_id=guardians, level=3, slot='none',
         area={'cells': ring, 'area_kind': 'trap'})
    cast(dm, 200, 'casts Spirit Guardians for her around her token, without a slot', spell_id=guardians, level=3,
         slot='none', concentration=True, area={'cells': ring, 'caster_token_id': token['id'], 'follows_caster': True})
    area = got(s_p1, 'its area (shown), though not the spell', lambda e: e.get('event') == 'area.added'
               and (((e['data'] or {}).get('payload') or {}).get('area') or {}).get('active_spell_id') is not None)
    not_got(s_p1, 'the spell', spell_event('spell.started', 'Spirit Guardians'))
    area = ((((area or {}).get('data') or {}).get('payload') or {}).get('area') or {})
    on = active()
    expect('placed, with that area, linked back',
           ([(s['placement'], s['area_ids']) for s in on], area.get('active_spell_id'), area.get('caster_character_id')),
           ([('placed', [area.get('id')])], (on or [{}])[0].get('id'), kira))
    command(dm, 409, 'places it again', scene_id=sid, type='spell.place', active_spell_id=(on or [{}])[0].get('id'),
            area={'cells': ring})
    command(dm, 409, 'cancels it once placed', scene_id=sid, type='spell.cancel', active_spell_id=(on or [{}])[0].get('id'))
    command(p2, 200, 'drops concentration', scene_id=sid, type='concentration.drop', character_id=kira)
    got(s_p1, 'its area removed', lambda e: e.get('event') == 'area.removed'
        and (((e['data'] or {}).get('payload') or {}).get('area_id')) == area.get('id'))
    got(s_p2, 'Spirit Guardians ended', spell_event('spell.ended', 'Spirit Guardians'))
    expect('no active spells', active(), [])

    print('spells: cast from the sheet, placed later or cancelled')
    cast(p2, 200, 'casts Bless to place later, on concentration', spell_id=bless, concentration=True, waiting=True)
    waiting = active()
    expect('waiting, a slot spent', ([s['placement'] for s in waiting], used()), (['waiting'], [1]))
    command(p2, 200, 'cancels it', scene_id=sid, type='spell.cancel', active_spell_id=(waiting or [{}])[0].get('id'))
    cancelled = got(s_p2, 'Bless ended', spell_event('spell.ended', 'Bless', 'cancelled'))
    expect('as cancelled, its slot and concentration back',
           ((((cancelled or {}).get('data') or {}).get('payload') or {}).get('reason'), used(),
            (card().get('health') or {}).get('concentrating_on')), ('cancelled', None, None))
    cast(p2, 200, 'casts Bless to place later again', spell_id=bless, waiting=True)
    waiting = (active() or [{}])[0]
    command(p1, 404, 'places Kira\'s spell', scene_id=sid, type='spell.place', active_spell_id=waiting.get('id'),
            area={'cells': ring})
    command(dm, 422, 'places it with no area', scene_id=sid, type='spell.place', active_spell_id=waiting.get('id'))
    command(dm, 200, 'places it', scene_id=sid, type='spell.place', active_spell_id=waiting.get('id'),
            area={'cells': [[30, 30, 32]]})
    got(s_p2, 'Bless placed', lambda e: e.get('event') == 'spell.updated'
        and ((((e['data'] or {}).get('payload') or {}).get('spell') or {}).get('placement')) == 'placed')
    placed = (active() or [{}])[0]
    expect('placed, with its area', (placed.get('placement'), len(placed.get('area_ids') or [])), ('placed', 1))
    command(p2, 200, 'ends it', scene_id=sid, type='spell.end', active_spell_id=placed.get('id'))
    expect('its area is gone too', [a for a in (dm.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('areas', [])
                                    if a.get('active_spell_id')], [])
    command(p2, 404, 'ends it again', scene_id=sid, type='spell.end', active_spell_id=placed.get('id'))
    command(dm, 200, 'gives her a long rest', scene_id=sid, type='rest', rest='long', character_ids=[kira])

    command(dm, 200, 'removes Kira\'s token', scene_id=sid, type='token.remove', token_id=token['id'])
    status(p2, 'DELETE', f'/campaigns/{cid}/characters/{kira}', 200, 'takes Kira out of the campaign')
    status(p2, 'DELETE', f'/characters/{kira}', 200, 'deletes Kira')
