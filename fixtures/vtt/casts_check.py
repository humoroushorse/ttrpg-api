"""Cast areas (docs/vtt/lld-dnd.md, "Spells tab and cast areas"), for table_check.py: a spell area keeps its catalog
spell, the token it was cast from and its shape; one following its caster moves with that token; players cast from
tokens they play, or freeform, and keep the ones they drew; a copied scene keeps a copied caster. Run on a scene all
three are on; it removes what it adds.
"""
from checklib import expect, got, not_got, status, typed


def check_casts(ctx, dm, p2, p1, s_dm, s_p2, ezmerelda, command):
    """dm and p1 on pod A, p2 on pod B; p2 plays Ezmerelda"""
    vtt, sid = ctx['vtt'], ctx['scene_id']

    def areas(user):
        return {a['name']: a for a in user.call('GET', f'{vtt}/state?scene={sid}')[1].get('areas', [])}

    def cast(user, want, label, **body):
        return command(user, want, label, scene_id=sid, type='area.add', area_kind='spell', **body)

    print('cast areas')
    goblin = command(dm, 200, 'places a goblin', scene_id=sid, type='token.add', kind='marker', name='Cast check: Goblin',
                     disposition='hostile', x=40, y=40)['token']
    hawk = command(dm, 200, 'places Ezmerelda\'s hawk', scene_id=sid, type='token.add', kind='marker',
                   name='Cast check: Hawk', controller_character_id=ezmerelda, disposition='party', x=44, y=44)['token']
    found = status(dm, 'GET', '/spells/query?name=Fireball&fields=id,name&limit=20', 200, 'looks up Fireball')
    fireball = next((s for s in (found or {}).get('entities') or [] if s.get('name') == 'Fireball'), {})
    ball = {'kind': 'sphere', 'option': 0, 'origin': [42, 42], 'size_feet': 20}
    cast(dm, 422, 'casts a spell that isn\'t in the catalog', spell_id='00000000-0000-7000-8000-000000000000',
         name='x', cells=[[42, 42, 42]])
    cast(dm, 422, 'casts from a token that isn\'t on the scene', spell_name='x', name='x', cells=[[42, 42, 42]],
         caster_token_id='00000000-0000-7000-8000-000000000000')
    cast(dm, 422, 'follows nobody', spell_name='x', name='x', cells=[[42, 42, 42]], follows_caster=True)
    cast(dm, 422, 'casts a shape there isn\'t', spell_name='x', name='x', cells=[[42, 42, 42]],
         shape={**ball, 'kind': 'blob'})
    cast(dm, 422, 'names the caster twice', spell_name='x', name='x', cells=[[42, 42, 42]],
         caster_token_id=goblin['id'], caster_character_id=ezmerelda)
    command(dm, 422, 'gives a trap a shape', scene_id=sid, type='area.add', area_kind='trap', name='x',
            cells=[[42, 42, 42]], shape=ball)
    if fireball.get('id'):
        cast(dm, 200, 'casts Fireball from the goblin, by its catalog id', spell_id=fireball['id'],
             name='Cast check: Fireball', cells=[[41, 40, 43], [42, 40, 43]], caster_token_id=goblin['id'], shape=ball)
        fb = areas(dm).get('Cast check: Fireball', {})
        expect('the catalog\'s name, the goblin as caster, no character, the shape kept',
               (fb.get('spell_name'), fb.get('caster_token_id'), fb.get('caster_character_id'),
                (fb.get('shape') or {}).get('kind')), ('Fireball', goblin['id'], None, 'sphere'))
        got(s_p2, 'the Fireball, with its caster', lambda e: e.get('event') == 'area.added'
            and ((e['data'] or {}).get('payload') or {}).get('area', {}).get('caster_token_id') == goblin['id'])
        command(dm, 200, 'removes the Fireball', scene_id=sid, type='area.remove', area_id=fb.get('id'))
    else:
        print('  (no Fireball in the catalog: skipped casting by catalog id)')

    print('cast areas: following the caster')
    cast(dm, 200, 'casts Spirit Guardians around the goblin, following it', spell_name='Spirit Guardians',
         name='Cast check: Spirit Guardians', cells=[[39, 39, 42], [40, 39, 42], [41, 39, 42], [42, 39, 42]],
         caster_token_id=goblin['id'], follows_caster=True,
         shape={'kind': 'emanation', 'option': 0, 'origin': [40.5, 40.5], 'size_feet': 15})
    guardians = areas(dm).get('Cast check: Spirit Guardians', {})
    command(dm, 200, 'moves the goblin two cells right', scene_id=sid, type='token.move', token_id=goblin['id'], x=42, y=40)
    got(s_p2, 'the guardians moving with it', lambda e: e.get('event') == 'area.updated'
        and ((e['data'] or {}).get('payload') or {}).get('area', {}).get('id') == guardians.get('id'))
    moved = areas(p1).get('Cast check: Spirit Guardians', {})
    expect('its cells two to the right, and its shape', (moved.get('cells'), (moved.get('shape') or {}).get('origin')),
           ([[39, 41, 44], [40, 41, 44], [41, 41, 44], [42, 41, 44]], [42.5, 40.5]))
    command(dm, 200, 'moves it down one with a group move', scene_id=sid, type='tokens.move',
            moves=[{'token_id': goblin['id'], 'x': 42, 'y': 41}])
    expect('the guardians a row down', areas(dm).get('Cast check: Spirit Guardians', {}).get('cells'),
           [[40, 41, 44], [41, 41, 44], [42, 41, 44], [43, 41, 44]])
    command(dm, 200, 'moves it to the corner, half the guardians off the edge', scene_id=sid, type='token.move',
            token_id=goblin['id'], x=49, y=49)
    expect('cut at the edge', areas(dm).get('Cast check: Spirit Guardians', {}).get('cells'), [[48, 48, 49], [49, 48, 49]])
    command(dm, 200, 'lets it go its own way', scene_id=sid, type='area.update', area_id=guardians.get('id'),
            follows_caster=False)
    command(dm, 200, 'moves the goblin back', scene_id=sid, type='token.move', token_id=goblin['id'], x=40, y=40)
    expect('the guardians stay', areas(dm).get('Cast check: Spirit Guardians', {}).get('cells'), [[48, 48, 49], [49, 48, 49]])

    print('cast areas: players')
    cast(p2, 403, 'casts while only DMs draw spell areas', spell_name='Faerie Fire', name='Cast check: mine',
         cells=[[30, 30, 31]])
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'lets players draw spell areas', {'spell_areas': 'players'})
    cast(p2, 403, 'casts from the goblin', spell_name='Fog Cloud', name='Cast check: fog', cells=[[30, 30, 31]],
         caster_token_id=goblin['id'])
    cast(p2, 200, 'casts Faerie Fire freeform', spell_name='Faerie Fire', name='Cast check: Faerie Fire',
         cells=[[30, 30, 31]], shape={'kind': 'cube', 'option': 0, 'origin': [30, 30], 'size_feet': 10})
    mine = areas(p2).get('Cast check: Faerie Fire', {})
    expect('theirs, with no caster', (mine.get('created_by') is not None, mine.get('caster_token_id')), (True, None))
    command(p2, 200, 'hides it from the others', scene_id=sid, type='area.update', area_id=mine.get('id'), shown=False)
    expect('they still see it; the other player doesn\'t',
           ('Cast check: Faerie Fire' in areas(p2), 'Cast check: Faerie Fire' in areas(p1)), (True, False))
    command(p1, 403, 'removes it', scene_id=sid, type='area.remove', area_id=mine.get('id'))
    command(p2, 403, 'gives it the goblin as caster', scene_id=sid, type='area.update', area_id=mine.get('id'),
            caster_token_id=goblin['id'])
    cast(p2, 200, 'casts from the hawk they play', spell_name='Gust of Wind', name='Cast check: Gust',
         cells=[[44, 45, 48]], caster_token_id=hawk['id'])
    gust = areas(p2).get('Cast check: Gust', {})
    expect('Ezmerelda as its caster, through her hawk', gust.get('caster_character_id'), ezmerelda)
    for area in (mine, gust):
        command(p2, 200, f'removes {area.get("name")}', scene_id=sid, type='area.remove', area_id=area.get('id'))
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'keeps spell areas to the DMs again', {'spell_areas': 'dms'})

    print('cast areas: a copied scene keeps a copied caster')
    command(dm, 200, 'has the guardians follow the goblin again', scene_id=sid, type='area.update',
            area_id=guardians.get('id'), follows_caster=True)
    made = status(dm, 'POST', f'/vtt/scenes/{sid}/copy', 200, 'copies the scene as it is, with its spell areas',
                  {'name': 'Cast check: copy', 'markers': 'current', 'spell_areas': True})
    copy_id = ((made or {}).get('scenes') or [{}])[0].get('id')
    there = dm.call('GET', f'{vtt}/state?scene={copy_id}')[1]
    copied_goblin = [t for t in there.get('tokens', []) if t.get('name') == 'Cast check: Goblin']
    copied_area = [a for a in there.get('areas', []) if a.get('name') == 'Cast check: Spirit Guardians']
    expect('the copy\'s guardians follow the copy\'s goblin',
           ((copied_area or [{}])[0].get('caster_token_id'), (copied_area or [{}])[0].get('follows_caster')),
           ((copied_goblin or [{}])[0].get('id'), True))
    status(dm, 'DELETE', f'/vtt/scenes/{copy_id}', 200, 'trashes the copy')
    not_got(s_p2, 'the copy\'s scene.created', typed('scene.created'))

    command(dm, 200, 'removes the guardians', scene_id=sid, type='area.remove', area_id=guardians.get('id'))
    for token in (goblin, hawk):
        command(dm, 200, f'removes {token["name"]}', scene_id=sid, type='token.remove', token_id=token['id'])
