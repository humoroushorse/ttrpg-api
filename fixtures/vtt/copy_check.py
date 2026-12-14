"""Copy scene (docs/vtt/lld-dnd.md, "Copy scene"), for table_check.py: a DM copies a prepared scene, with the
scenes inside it, within the campaign and into another one they run. Markers come from the start layout or as they
are, with new ids, full hit points and no effects; character tokens stay behind; areas and spell areas as asked.
It makes its own scenes and trashes them at the end, and deletes the campaigns it makes.
"""
import time
import uuid
from checklib import expect, got, not_got, status, typed


def check_copy(ctx, dm, p2, out, s_dm, s_p2, ezmerelda, command):
    vtt, cid = ctx['vtt'], ctx['campaign_id']
    print('copy scene: a prepared keep with a cellar inside it')
    keep = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the keep', {
        'name': 'Copy check: Keep', 'width_cells': 12, 'height_cells': 10, 'grid_distance': 10, 'grid_units': 'ft',
        'background_sources': [{'url': 'https://example.test/keep.webp'}], 'settings': {'grid_color': '#336699'}})
    cellar = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the cellar inside it',
                    {'name': 'Cellar', 'parent_id': keep['id'], 'width_cells': 6, 'height_cells': 6})
    kid = keep['id']
    hero = command(dm, 200, 'places Ezmerelda in the keep', scene_id=kid, type='token.add', kind='character',
                   character_id=ezmerelda, x=1, y=1)['token']
    goblin = command(dm, 200, 'places a goblin', scene_id=kid, type='token.add', kind='marker', name='Goblin',
                     disposition='hostile', x=5, y=5)['token']
    command(dm, 200, 'gives it 7 hit points and AC 15', scene_id=kid, type='health.update', token_id=goblin['id'],
            hp_max=7, armor_class=15)
    raven = command(dm, 200, 'places Ezmerelda\'s raven', scene_id=kid, type='token.add', kind='marker', name='Raven',
                    controller_character_id=ezmerelda, disposition='party', size_cells=0.5, x=2, y=1)['token']
    command(dm, 200, 'marks difficult terrain', scene_id=kid, type='area.add', area_kind='difficult_terrain',
            name='Rubble', cells=[[3, 3, 4]])
    command(dm, 200, 'draws Ezmerelda\'s Web', scene_id=kid, type='area.add', area_kind='spell', name='Web (Ezmerelda)',
            caster_character_id=ezmerelda, spell_name='Web', cells=[[6, 6, 7]])
    status(dm, 'PUT', f'/vtt/scenes/{kid}/start', 200, 'saves the keep\'s start')
    command(dm, 200, 'wounds the goblin', scene_id=kid, type='health.update', token_id=goblin['id'], damage=3)
    command(dm, 200, 'knocks it prone', scene_id=kid, type='effect.add', token_id=goblin['id'], effect_kind='condition',
            condition='prone')
    command(dm, 200, 'moves it', scene_id=kid, type='token.move', token_id=goblin['id'], x=8, y=8)
    command(dm, 200, 'places a wolf after the start', scene_id=kid, type='token.add', kind='marker', name='Wolf',
            disposition='hostile', x=9, y=2)
    command(dm, 200, 'places a rat in the cellar (no start)', scene_id=cellar['id'], type='token.add', kind='marker',
            name='Rat', disposition='hostile', x=1, y=1)

    def tokens(scene_id):
        return dm.call('GET', f'{vtt}/state?scene={scene_id}')[1].get('tokens', [])

    def areas(scene_id):
        return sorted(a['name'] for a in dm.call('GET', f'{vtt}/state?scene={scene_id}')[1].get('areas', []))

    copy = f'/vtt/scenes/{kid}/copy'
    print('copy scene: who may, and what\'s refused')
    status(p2, 'POST', copy, 404, 'copies the keep (a scene they aren\'t on)', {'name': 'Mine'})
    status(out, 'POST', copy, 404, 'copies the keep (not in the campaign)', {'name': 'Mine'})
    status(dm, 'POST', copy, 422, 'copies it with no name', {})
    status(dm, 'POST', copy, 422, 'copies it with markers "all"', {'name': 'x', 'markers': 'all'})
    status(dm, 'POST', copy, 422, 'copies it under a scene that isn\'t there', {'name': 'x', 'parent_id': str(uuid.uuid4())})
    status(dm, 'POST', copy, 422, 'sends a field it doesn\'t take', {'name': 'x', 'tokens': True})

    print('copy scene: from the start, with the cellar and the spell areas')
    made = status(dm, 'POST', copy, 200, 'copies the keep from its start, with what\'s inside it',
                  {'name': 'Copy check: Keep (copy)', 'with_children': True, 'spell_areas': True})
    scenes = made.get('scenes', [])
    expect('two scenes, the keep\'s copy first', [s.get('name') for s in scenes], ['Copy check: Keep (copy)', 'Cellar'])
    root, inner = (scenes + [{}, {}])[:2]
    expect('at the top, with the map, grid and settings',
           (root.get('parent_id'), root.get('background_sources'), root.get('grid_distance'),
            (root.get('settings') or {}).get('grid_color'), root.get('width_cells')),
           (None, [{'url': 'https://example.test/keep.webp'}], 10, '#336699', 12))
    expect('the cellar inside the copy, keeping its name', inner.get('parent_id'), root.get('id'))
    expect('both have a start, so they can be reset', all(s.get('start_saved_at') for s in scenes), True)
    for s in scenes:
        got(s_dm, f'scene.created for {s.get("name")}', typed('scene.created', scene_id=s.get('id')))
    not_got(s_p2, 'scene.created', typed('scene.created'))
    copied = {t['name']: t for t in tokens(root.get('id'))}
    expect('the start\'s markers, no character token, no wolf placed since', sorted(copied), ['Goblin', 'Raven'])
    cgob = copied.get('Goblin', {})
    expect('new ids', {t['id'] for t in copied.values()} & {goblin['id'], raven['id'], hero['id']}, set())
    expect('the goblin where it started, its number, full hit points, its AC, no effects',
           (cgob.get('x'), cgob.get('y'), cgob.get('number'), (cgob.get('health') or {}).get('hp_current'),
            (cgob.get('health') or {}).get('armor_class'), (cgob.get('health') or {}).get('effects') or []),
           (5, 5, goblin['number'], 7, 15, []))
    expect('the raven keeps its controller within the campaign', copied.get('Raven', {}).get('controller_character_id'),
           ezmerelda)
    expect('the cellar\'s rat, as it is (the cellar has no start)', [t['name'] for t in tokens(inner.get('id'))], ['Rat'])
    expect('the areas and the spell area', areas(root.get('id')), ['Rubble', 'Web (Ezmerelda)'])
    expect('the original is untouched', sorted(t['name'] for t in tokens(kid)),
           ['Goblin', 'Raven', 'Table check: Ezmerelda', 'Wolf'])
    status(dm, 'POST', f'/vtt/scenes/{root.get("id")}/reset', 200, 'resets the copy at once')

    print('copy scene: as they are now, or none, under a scene')
    now = status(dm, 'POST', copy, 200, 'copies the keep as it is now, without areas, under the cellar',
                 {'name': 'Copy check: Now', 'markers': 'current', 'areas': False, 'parent_id': cellar['id']})
    now_scene = (now.get('scenes') or [{}])[0]
    expect('one scene, under the cellar', (len(now.get('scenes') or []), now_scene.get('parent_id')), (1, cellar['id']))
    current = {t['name']: t for t in tokens(now_scene.get('id'))}
    expect('the markers as they are, the wolf too', sorted(current), ['Goblin', 'Raven', 'Wolf'])
    cur = current.get('Goblin', {})
    expect('the goblin where it is now, but healed and not prone',
           (cur.get('x'), (cur.get('health') or {}).get('hp_current'), (cur.get('health') or {}).get('effects') or []),
           (8, 7, []))
    expect('no areas', areas(now_scene.get('id')), [])
    bare = status(dm, 'POST', copy, 200, 'copies only the map and grid', {'name': 'Copy check: Bare', 'markers': 'none'})
    bare_scene = (bare.get('scenes') or [{}])[0]
    expect('no tokens and no start', (tokens(bare_scene.get('id')), bare_scene.get('start_saved_at')), ([], None))
    status(dm, 'POST', f'/vtt/scenes/{bare_scene.get("id")}/reset', 409, 'resets the bare copy')

    print('copy scene: into another campaign')
    other = status(dm, 'POST', '/campaigns', 200, 'creates a second campaign',
                   {'name': f'Copy check {time.strftime("%H:%M:%S")}'})
    theirs = status(p2, 'POST', '/campaigns', 200, 'creates one of their own',
                    {'name': f'Copy check theirs {time.strftime("%H:%M:%S")}'})
    status(dm, 'POST', copy, 422, 'takes the spell areas to another campaign',
           {'name': 'x', 'campaign_id': other['id'], 'spell_areas': True})
    status(dm, 'POST', copy, 404, 'copies into a campaign they aren\'t in', {'name': 'x', 'campaign_id': theirs['id']})
    status(dm, 'POST', copy, 422, 'copies under a scene of this campaign into the other',
           {'name': 'x', 'campaign_id': other['id'], 'parent_id': kid})
    away = status(dm, 'POST', copy, 200, 'copies the keep into it',
                  {'name': 'Copy check: Keep', 'campaign_id': other['id']})
    away_scene = (away.get('scenes') or [{}])[0]
    expect('it lands in that campaign', away_scene.get('campaign_id'), other['id'])
    not_got(s_dm, 'scene.created for another campaign', typed('scene.created', scene_id=away_scene.get('id')))
    there = {t['name']: t for t in dm.call('GET', f'/vtt/campaigns/{other["id"]}/state?scene={away_scene.get("id")}')[1]
             .get('tokens', [])}
    expect('the start\'s markers, the raven without its controller (not that campaign\'s character)',
           (sorted(there), there.get('Raven', {}).get('controller_character_id')), (['Goblin', 'Raven'], None))
    status(dm, 'DELETE', f'/campaigns/{other["id"]}', 200, 'deletes the second campaign')
    status(p2, 'DELETE', f'/campaigns/{theirs["id"]}', 200, 'deletes theirs')

    for scene in (root, bare_scene, keep):
        status(dm, 'DELETE', f'/vtt/scenes/{scene.get("id")}', 200, f'trashes {scene.get("name")}')
