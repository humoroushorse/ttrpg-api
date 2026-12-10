"""Shared measures (docs/vtt/lld-core.md, "Measures"), for table_check.py: one a user, seen by everyone on the
scene with who drew it, kept until cleared (a DM clears anyone's) or its owner leaves the scene; one being dragged
goes out live and isn't kept. A DM's goes out without its warnings. Run on a scene all three are on; it clears what
it shows.
"""
import time

from checklib import expect, got, not_got, status, typed


def check_measures(ctx, dm, p2, p1, s_dm, s_p2, s_p1, members, command):
    """dm and p1 on pod A, p2 on pod B; members: user name to id"""
    vtt, sid = ctx['vtt'], ctx['scene_id']

    def measures(user):
        return {m['user_id']: m for m in user.call('GET', f'{vtt}/state')[1].get('measures', [])}

    def shown(user_id):
        return typed('measure.shown', user_id=user_id)

    p2_id, p1_id = members['ttrpg_user2'], members['ttrpg_user']
    dm_id = dm.call('GET', f'{vtt}/state')[1]['user_id']
    ruler = {'kind': 'ruler', 'from': {'x': 1.5, 'y': 1.5}, 'stops': [{'x': 4.5, 'y': 1.5}], 'to': {'x': 4.5, 'y': 5.5}}
    print('shared measures')
    command(p2, 200, 'shows a ruler with a stop', scene_id=sid, type='measure.show', measure=ruler)
    seen = got(s_p1, 'the ruler (from pod B)', shown(p2_id))
    payload = ((seen or {}).get('data') or {}).get('payload') or {}
    expect('with who drew it, as drawn', (bool(payload.get('name')), payload.get('measure')), (True, ruler))
    got(s_dm, 'the ruler', shown(p2_id))
    expect('it\'s in the state, with its name', (list(measures(p1)), bool(measures(p1).get(p2_id, {}).get('name'))),
           ([p2_id], True))
    command(p2, 422, 'shows a hexagon', scene_id=sid, type='measure.show', measure={**ruler, 'kind': 'hexagon'})
    command(p2, 422, 'shows one starting off the scene', scene_id=sid, type='measure.show',
            measure={**ruler, 'from': {'x': -3, 'y': 1}})
    command(p2, 422, 'gives a cone a stop', scene_id=sid, type='measure.show', measure={**ruler, 'kind': 'cone'})
    command(p2, 422, 'shows nothing', scene_id=sid, type='measure.show')

    print('shared measures: dragged live, not kept')
    circle = {'kind': 'circle', 'from': {'x': 6, 'y': 6}, 'to': {'x': 8, 'y': 6}}
    command(p1, 200, 'drags a circle', scene_id=sid, type='measure.drag', measure=circle)
    got(s_p2, 'the circle as it\'s dragged (on pod B)', lambda e: e.get('event') == 'measure.dragged'
        and ((e['data'] or {}).get('payload') or {}).get('measure') == circle)
    expect('a drag isn\'t kept', p1_id in measures(dm), False)
    command(p1, 200, 'lets go without keeping it', scene_id=sid, type='measure.drag', measure=None)
    got(s_p2, 'that it ended', lambda e: e.get('event') == 'measure.dragged'
        and ((e['data'] or {}).get('payload') or {}).get('measure') is None
        and ((e['data'] or {}).get('payload') or {}).get('user_id') == p1_id)
    codes = [p1.call('POST', f'{vtt}/commands', {'type': 'measure.drag', 'scene_id': sid, 'measure': circle})[0]
             for _ in range(40)]
    expect('a flood of drags is slowed (429)', 429 in codes, True)
    # the limiter refills
    time.sleep(1)

    print('shared measures: a DM\'s goes out without its warnings')
    warned = {'kind': 'squares', 'from': {'x': 0, 'y': 8}, 'to': {'x': 4, 'y': 8}, 'blocked': [{'x': 2, 'y': 8}],
              'warning': 'through the hidden ogre'}
    command(dm, 200, 'shows steps through a hidden ogre', scene_id=sid, type='measure.show', measure=warned)
    seen = got(s_p2, 'the DM\'s steps', shown(dm_id))
    sent = (((seen or {}).get('data') or {}).get('payload') or {}).get('measure') or {}
    expect('without the warning or the red squares', ('warning' in sent, 'blocked' in sent), (False, False))
    command(p2, 200, 'shows steps through a goblin', scene_id=sid, type='measure.show',
            measure={**warned, 'warning': 'through Goblin #1'})
    seen = got(s_p1, 'a player\'s steps', shown(p2_id))
    expect('a player\'s keep theirs', ((((seen or {}).get('data') or {}).get('payload') or {}).get('measure') or {})
           .get('warning'), 'through Goblin #1')

    print('shared measures: clearing')
    command(p1, 403, 'clears someone else\'s', scene_id=sid, type='measure.clear', user_id=p2_id)
    command(dm, 200, 'clears ttrpg_user2\'s', scene_id=sid, type='measure.clear', user_id=p2_id)
    got(s_p1, 'that it\'s gone', typed('measure.cleared', user_id=p2_id))
    expect('only the DM\'s left', list(measures(p1)), [dm_id])
    expect('clearing none changes nothing',
           command(p2, 200, 'clears theirs again', scene_id=sid, type='measure.clear').get('seq'), None)
    command(dm, 200, 'clears their own', scene_id=sid, type='measure.clear')
    got(s_p2, 'the DM\'s gone', typed('measure.cleared', user_id=dm_id))

    print('shared measures: gone when its owner leaves the scene')
    command(p1, 200, 'shows a cone', scene_id=sid, type='measure.show',
            measure={'kind': 'cone', 'from': {'x': 3, 'y': 3}, 'to': {'x': 6, 'y': 3}})
    got(s_p2, 'the cone', shown(p1_id))
    other = [s for s in dm.call('GET', f'{vtt}/scenes')[1]['entities'] if s['id'] != sid][0]
    status(dm, 'PUT', f'{vtt}/members/{p1_id}/scene', 200, f'moves ttrpg_user to {other["name"]}',
           {'scene_id': other['id']})
    got(s_p2, 'that ttrpg_user\'s cone went with them', typed('measure.cleared', user_id=p1_id))
    status(dm, 'PUT', f'{vtt}/members/{p1_id}/scene', 200, 'brings them back', {'scene_id': None})
    not_got(s_p2, 'a second clearing', typed('measure.cleared', user_id=p1_id))
    expect('no measures left', (measures(dm), measures(p2)), ({}, {}))
