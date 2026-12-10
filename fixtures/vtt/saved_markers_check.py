"""Saved markers (docs/vtt/lld-dnd.md, "Saved markers"), for table_check.py: a campaign's DMs save a marker and place
copies of it in a scene, numbered when hostile; players never see the list. Run on a scene all three are on; it
removes what it adds.
"""
import uuid

from checklib import expect, got, status, typed


def check_saved_markers(ctx, dm, p2, s_dm, s_p2, command):
    vtt, sid = ctx['vtt'], ctx['scene_id']
    print('saved markers')
    status(p2, 'GET', f'{vtt}/saved-markers', 403, 'lists the saved markers')
    status(p2, 'POST', f'{vtt}/saved-markers', 403, 'saves a marker', {'name': 'Mine'})
    status(dm, 'POST', f'{vtt}/saved-markers', 422, 'saves one with no name', {'disposition': 'hostile'})
    status(dm, 'POST', f'{vtt}/saved-markers', 422, 'saves one from a monster that isn\'t there',
           {'name': 'Ghost', 'monster_id': str(uuid.uuid4())})
    status(dm, 'POST', f'{vtt}/saved-markers', 422, 'saves one the size of a house', {'name': 'House', 'size_cells': 99})
    goblin = status(dm, 'POST', f'{vtt}/saved-markers', 201, 'saves a goblin',
                    {'name': 'Table check: Goblin', 'hp_max': 7, 'armor_class': 15})
    expect('hostile, one cell, seen by everyone by default',
           (goblin.get('disposition'), goblin.get('size_cells'), goblin.get('layer'), goblin.get('seen_by')),
           ('hostile', 1, 'tokens', 'everyone'))
    guard = status(dm, 'POST', f'{vtt}/saved-markers', 201, 'saves a town guard',
                   {'name': 'Table check: Guard', 'disposition': 'friendly', 'size_cells': 1})
    listed = status(dm, 'GET', f'{vtt}/saved-markers', 200, 'lists them')
    expect('in the order saved', [m['name'] for m in listed.get('entities', [])],
           ['Table check: Goblin', 'Table check: Guard'])
    status(p2, 'PATCH', f'/vtt/saved-markers/{goblin["id"]}', 404, 'renames the goblin', {'name': 'Mine now'})
    status(p2, 'DELETE', f'/vtt/saved-markers/{goblin["id"]}', 404, 'deletes the goblin')
    changed = status(dm, 'PATCH', f'/vtt/saved-markers/{goblin["id"]}', 200, 'gives the goblin 9 hit points',
                     {'hp_max': 9})
    expect('only that changed', (changed.get('name'), changed.get('hp_max'), changed.get('armor_class')),
           ('Table check: Goblin', 9, 15))

    print('saved markers: placing copies')
    command(p2, 403, 'places the goblin', scene_id=sid, type='saved_marker.place', saved_marker_id=goblin['id'],
            x=20, y=20)
    command(dm, 422, 'places one that isn\'t saved', scene_id=sid, type='saved_marker.place',
            saved_marker_id=str(uuid.uuid4()), x=20, y=20)
    placed = command(dm, 200, 'places three goblins', scene_id=sid, type='saved_marker.place',
                     saved_marker_id=goblin['id'], count=3, x=20, y=20)
    tokens = (placed or {}).get('tokens', [])
    numbers = sorted(t.get('number') for t in tokens)
    expect('three hostile markers, numbered in a row', (len(tokens), numbers == list(range(numbers[0], numbers[0] + 3))
                                                       if numbers else False), (3, True))
    expect('with its hit points full and its AC', {(t['health'] or {}).get('hp_current') for t in tokens}, {9})
    got(s_p2, 'a goblin arriving, as just its number', typed('token.added', name='', disposition='hostile'))
    one_guard = command(dm, 200, 'places the guard', scene_id=sid, type='saved_marker.place',
                        saved_marker_id=guard['id'], x=24, y=20)
    expect('a friendly one isn\'t numbered', [t.get('number') for t in (one_guard or {}).get('tokens', [])], [None])
    status(dm, 'DELETE', f'/vtt/saved-markers/{goblin["id"]}', 204, 'deletes the saved goblin')
    status(dm, 'DELETE', f'/vtt/saved-markers/{goblin["id"]}', 404, 'deletes it again')
    expect('the goblins placed stay on the map', all(t['id'] in {x['id'] for x in dm.call('GET', f'{vtt}/state')[1]['tokens']}
                                                     for t in tokens), True)
    for t in tokens + (one_guard or {}).get('tokens', []):
        command(dm, 200, f'removes {t["name"] or "a placed marker"}', scene_id=sid, type='token.remove', token_id=t['id'])
    status(dm, 'DELETE', f'/vtt/saved-markers/{guard["id"]}', 204, 'deletes the saved guard')
    expect('none left', status(dm, 'GET', f'{vtt}/saved-markers', 200, 'lists them').get('entities'), [])
