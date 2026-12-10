"""Areas (docs/vtt/lld-dnd.md, "Areas"), for table_check.py: DMs draw them, players see one only while it's on and
shown to them, and are told when one comes into their view and leaves it. Run on a scene all three are on; it
removes what it adds.
"""

from checklib import expect, got, not_got, status, typed


def area_event(event, area_id, **want):
    def match(e):
        if e.get('event') != event:
            return False
        payload = (e['data'] or {}).get('payload') or {}
        area = payload.get('area') or {}
        found = area.get('id') == area_id or payload.get('area_id') == area_id
        return found and all(area.get(key) == value for key, value in want.items())
    return match


def check_areas(ctx, dm, p2, p1, s_dm, s_p2, ezmerelda, ismark, command):
    """dm and p1 on pod A, p2 on pod B; p2 plays Ezmerelda, p1 Ismark"""
    vtt, sid = ctx['vtt'], ctx['scene_id']

    def areas(user):
        return {a['id']: a for a in user.call('GET', f'{vtt}/state?scene={sid}')[1].get('areas', [])}

    print('areas')
    command(p2, 403, 'draws an area', scene_id=sid, type='area.add', area_kind='other', name='Mine', cells=[[0, 0, 0]])
    command(dm, 422, 'draws one off the scene', scene_id=sid, type='area.add', area_kind='other', name='Off',
            cells=[[0, 0, 500]])
    command(dm, 422, 'draws one with no cells', scene_id=sid, type='area.add', area_kind='other', name='Empty', cells=[])
    command(dm, 422, 'draws a kind there isn\'t', scene_id=sid, type='area.add', area_kind='lava', name='Lava',
            cells=[[0, 0, 0]])
    command(dm, 200, 'draws rubble as difficult terrain, in two pieces', scene_id=sid, type='area.add',
                     area_kind='difficult_terrain', name='Table check: rubble', cells=[[30, 6, 7], [30, 2, 4], [32, 3, 3]])
    added = got(s_p2, 'the rubble (on pod B)', lambda e: e.get('event') == 'area.added')
    rubble_area = ((added or {}).get('data') or {}).get('payload', {}).get('area', {})
    rubble_id = rubble_area.get('id')
    expect('difficult by default, its runs sorted and merged',
           (rubble_area.get('difficult'), rubble_area.get('cells')), (True, [[30, 2, 4], [30, 6, 7], [32, 3, 3]]))
    command(dm, 200, 'draws a pit trap', scene_id=sid, type='area.add', area_kind='trap',
                   name='Table check: pit trap', cells=[[34, 5, 5]])
    trap_added = got(s_dm, 'the trap', lambda e: e.get('event') == 'area.added'
                     and ((e['data'] or {}).get('payload') or {}).get('area', {}).get('name') == 'Table check: pit trap')
    trap_id = ((trap_added or {}).get('data') or {}).get('payload', {}).get('area', {}).get('id')
    not_got(s_p2, 'a trap, hidden from players to start', area_event('area.added', trap_id))
    expect('the DM\'s state has both, the player\'s only the rubble',
           (sorted([rubble_id, trap_id]) == sorted(areas(dm)), list(areas(p2))), (True, [rubble_id]))
    expect('a trap starts hidden', areas(dm).get(trap_id, {}).get('shown'), False)

    command(dm, 200, 'shows the trap to players', scene_id=sid, type='area.update', area_id=trap_id, shown=True)
    got(s_p2, 'the trap arriving', area_event('area.added', trap_id, name='Table check: pit trap'))
    command(dm, 200, 'switches it off', scene_id=sid, type='area.update', area_id=trap_id, active=False)
    got(s_p2, 'it gone', area_event('area.removed', trap_id))
    command(dm, 200, 'renames it while it\'s off', scene_id=sid, type='area.update', area_id=trap_id,
            name='Table check: spiked pit')
    not_got(s_p2, 'the new name', lambda e: 'spiked pit' in str(e.get('data')))
    command(dm, 200, 'redraws the rubble', scene_id=sid, type='area.update', area_id=rubble_id, cells=[[31, 0, 9]])
    got(s_p2, 'the rubble\'s new cells', area_event('area.updated', rubble_id, cells=[[31, 0, 9]]))
    command(p2, 403, 'removes the rubble', scene_id=sid, type='area.remove', area_id=rubble_id)

    command(dm, 200, 'removes the trap', scene_id=sid, type='area.remove', area_id=trap_id)
    not_got(s_p2, 'the removal of one they no longer saw', area_event('area.removed', trap_id))
    command(dm, 200, 'removes the rubble', scene_id=sid, type='area.remove', area_id=rubble_id)
    got(s_p2, 'the rubble gone', area_event('area.removed', rubble_id))
    expect('no areas left', (areas(dm), areas(p2)), ({}, {}))

    print('areas: a hidden trap tells the DMs who walked in')
    command(dm, 200, 'hides a pit trap', scene_id=sid, type='area.add', area_kind='trap', name='Table check: pit',
            cells=[[38, 5, 6]])
    pit = got(s_dm, 'the pit', lambda e: e.get('event') == 'area.added'
              and ((e['data'] or {}).get('payload') or {}).get('area', {}).get('name') == 'Table check: pit')
    pit_id = ((pit or {}).get('data') or {}).get('payload', {}).get('area', {}).get('id')
    goblin = command(dm, 200, 'places a goblin by it', scene_id=sid, type='token.add', kind='marker',
                     name='Table check: goblin', disposition='hostile', x=3, y=38)['token']
    command(dm, 200, 'walks the goblin into the pit', scene_id=sid, type='token.move', token_id=goblin['id'], x=5, y=38)
    got(s_dm, 'that it entered the pit', typed('area.entered', area_id=pit_id, token_id=goblin['id']))
    not_got(s_p2, 'the trap\'s notice', typed('area.entered'))
    command(dm, 200, 'moves it on, still in the pit', scene_id=sid, type='token.move', token_id=goblin['id'], x=6, y=38)
    not_got(s_dm, 'a second notice while it stays in', typed('area.entered', area_id=pit_id))
    command(dm, 200, 'shows the pit to players', scene_id=sid, type='area.update', area_id=pit_id, shown=True)
    command(dm, 200, 'walks it out and back in', scene_id=sid, type='tokens.move',
            moves=[{'token_id': goblin['id'], 'x': 9, 'y': 38}])
    command(dm, 200, 'and in again', scene_id=sid, type='token.move', token_id=goblin['id'], x=5, y=38)
    not_got(s_dm, 'a notice for a trap players can see', typed('area.entered', area_id=pit_id))
    command(dm, 200, 'removes the goblin', scene_id=sid, type='token.remove', token_id=goblin['id'])
    command(dm, 200, 'removes the pit', scene_id=sid, type='area.remove', area_id=pit_id)

    print('spell areas')
    web = dict(scene_id=sid, type='area.add', area_kind='spell', name='Table check: Web (Ezmerelda)',
               cells=[[36, 1, 3]], caster_character_id=ezmerelda, spell_name='Web')
    command(p2, 403, 'draws Web for Ezmerelda while only DMs draw spell areas', **web)
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'lets players draw spell areas', {'spell_areas': 'players'})
    command(p2, 422, 'draws one with no spell', **{**web, 'spell_name': None})
    command(p2, 403, 'draws one for Ismark', **{**web, 'caster_character_id': ismark})
    command(p2, 422, 'gives a trap a caster', **{**web, 'area_kind': 'trap'})
    command(p2, 200, 'draws Web for Ezmerelda', **web)
    added = got(s_p2, 'their Web', lambda e: e.get('event') == 'area.added'
                and ((e['data'] or {}).get('payload') or {}).get('area', {}).get('spell_name') == 'Web')
    web_id = ((added or {}).get('data') or {}).get('payload', {}).get('area', {}).get('id')
    command(p2, 200, 'hides it from the others', scene_id=sid, type='area.update', area_id=web_id, shown=False)
    expect('its caster\'s player still sees it; the other player doesn\'t',
           (web_id in areas(p2), web_id in areas(p1)), (True, False))
    command(p1, 403, 'removes someone else\'s spell area', scene_id=sid, type='area.remove', area_id=web_id)
    command(p2, 200, 'removes their Web', scene_id=sid, type='area.remove', area_id=web_id)
    got(s_p2, 'it gone', area_event('area.removed', web_id))
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'keeps spell areas to the DMs again', {'spell_areas': 'dms'})

    print('areas: a scene made smaller')
    crypt = ctx['crypt_id']
    width = [sc for sc in dm.call('GET', f'{vtt}/scenes')[1]['entities'] if sc['id'] == crypt][0]['width_cells']
    command(dm, 200, 'draws rubble up to the crypt\'s right edge', scene_id=crypt, type='area.add',
            area_kind='difficult_terrain', name='Table check: edge rubble', cells=[[0, width - 3, width - 1]])
    command(dm, 200, 'and a pillar in its last column', scene_id=crypt, type='area.add', area_kind='other',
            name='Table check: last pillar', cells=[[1, width - 1, width - 1]])
    crypt_areas = lambda: {a['name']: a for a in dm.call('GET', f'{vtt}/state?scene={crypt}')[1].get('areas', [])}
    refused = status(dm, 'PATCH', f'/vtt/scenes/{crypt}', 409, 'makes the crypt 2 columns narrower',
                     {'width_cells': width - 2})
    expect('the pillar is why', 'last pillar' in (refused or {}).get('detail', ''), True)
    command(dm, 200, 'removes the pillar', scene_id=crypt, type='area.remove',
            area_id=crypt_areas()['Table check: last pillar']['id'])
    status(dm, 'PATCH', f'/vtt/scenes/{crypt}', 200, 'makes it narrower now', {'width_cells': width - 2})
    got(s_dm, 'the rubble cut to the new edge', lambda e: e.get('event') == 'area.updated'
        and ((e['data'] or {}).get('payload') or {}).get('area', {}).get('cells') == [[0, width - 3, width - 3]])
    status(dm, 'PATCH', f'/vtt/scenes/{crypt}', 200, 'and wide again', {'width_cells': width})
    command(dm, 200, 'removes the rubble', scene_id=crypt, type='area.remove',
            area_id=crypt_areas()['Table check: edge rubble']['id'])
    expect('the crypt has no areas', crypt_areas(), {})
