"""The DM's curtain (docs/vtt/lld-dnd.md, "DM curtain"), for table_check.py: players behind it get no scene and
none of its events, only their own characters; a player whose side of it changes reloads. Run on a scene all three
are on, with nothing placed at rows 30 to 40; it removes what it places. A player's stream closes when they reload,
so it returns the two players' new streams.
"""

import uuid

from checklib import Stream, expect, got, not_got, status, typed


def check_curtain(ctx, dm, p2, p1, s_dm, s_p2, s_p1, ezmerelda, members, command):
    """dm and p1 on pod A, p2 on pod B; p2 plays Ezmerelda"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']

    def put(user, want, label, body):
        return status(user, 'PUT', f'{vtt}/curtain', want, label, body)

    def state(user):
        return user.call('GET', f'{vtt}/state')[1]

    def reloaded(s, label):
        got(s, f'reload ({label})', typed('reload'))
        expect(f'{s.user.name}\'s stream ends', s.ended(), True)

    def reopen(user):
        return Stream(user, cid, after=state(user)['seq'])

    print('the curtain')
    own = command(dm, 200, 'places Ezmerelda', scene_id=sid, type='token.add', kind='character', character_id=ezmerelda,
                  x=30, y=35)['token']
    put(p2, 403, 'puts the curtain down', {'down': True})
    put(dm, 422, 'lifts it for a DM', {'down': True, 'lifted_user_ids': [members['ttrpg_dm']]})
    put(dm, 422, 'lifts it for someone outside the campaign', {'down': True, 'lifted_user_ids': [str(uuid.uuid4())]})
    put(dm, 422, 'lifts it for someone while putting it up', {'down': False, 'lifted_user_ids': [members['ttrpg_user']]})
    put(dm, 422, 'leaves out down', {})

    down = put(dm, 200, 'puts it down for everyone', {'down': True})['seq']
    got(s_dm, 'curtain.changed', typed('curtain.changed', down=True))
    reloaded(s_p2, 'pod B')
    reloaded(s_p1, 'pod A')
    expect('the same curtain again changes nothing', put(dm, 200, 'puts it down again', {'down': True}).get('seq'), None)
    behind = state(p2)
    expect('behind it: no scene, no tokens, only their own character',
           (behind.get('scene'), behind.get('tokens'), behind.get('curtained'), behind.get('character_ids')),
           (None, [], True, [ezmerelda]))
    expect('nor any scene listed', p2.call('GET', f'{vtt}/scenes')[1]['entities'], [])
    expect('the DM\'s state has the curtain', state(dm).get('curtain'), {'down': True, 'lifted_user_ids': []})
    old = Stream(p2, cid, after=down - 1)
    reloaded(old, 'a replay from before it came down')
    s_p2, s_p1 = reopen(p2), reopen(p1)

    print('behind the curtain')
    goblin = command(dm, 200, 'places a goblin', scene_id=sid, type='token.add', kind='marker',
                     name='Table check: goblin behind the curtain', disposition='hostile', x=31, y=35)['token']
    command(dm, 200, 'moves it', scene_id=sid, type='token.move', token_id=goblin['id'], x=32, y=35)
    status(dm, 'POST', f'{vtt}/commands', 200, 'pings', {'type': 'ping', 'scene_id': sid, 'x': 30, 'y': 30})
    status(p1, 'POST', f'/characters/{ctx["ismark"]}/editors', 200, 'shares Ismark with ttrpg_user2 behind the curtain',
           {'username': 'ttrpg_user2'})
    reloaded(s_p2, 'a character shared with them')
    expect('their cards now include Ismark', sorted(state(p2).get('character_ids', [])), sorted([ezmerelda, ctx['ismark']]))
    status(p1, 'DELETE', f'/characters/{ctx["ismark"]}/editors/{members["ttrpg_user2"]}', 200, 'takes it back')
    s_p2 = reopen(p2)
    status(dm, 'PUT', f'{vtt}/active-scene', 200, 'takes the scene down', {'scene_id': None})
    status(p2, 'POST', f'{vtt}/commands', 200, 'gives Ezmerelda 2 temporary hit points with no scene up',
           {'type': 'health.update', 'character_id': ezmerelda, 'hp_temp': 2})
    status(p2, 'POST', f'{vtt}/commands', 422, 'moves a token with no scene up',
           {'type': 'token.move', 'token_id': own['id'], 'x': 30, 'y': 36})
    status(dm, 'PUT', f'{vtt}/active-scene', 200, 'puts the scene back up', {'scene_id': sid})
    ruler = {'kind': 'ruler', 'from': {'x': 30, 'y': 30}, 'to': {'x': 33, 'y': 30}}
    status(dm, 'POST', f'{vtt}/commands', 200, 'drags a ruler', {'type': 'measure.drag', 'scene_id': sid, 'measure': ruler})
    status(dm, 'POST', f'{vtt}/commands', 200, 'shows it', {'type': 'measure.show', 'scene_id': sid, 'measure': ruler})
    for s in (s_p2, s_p1):
        not_got(s, 'the goblin', typed('token.added', id=goblin['id']))
        not_got(s, 'its move', typed('token.moved', token_id=goblin['id']))
        not_got(s, 'the ping', typed('ping'))
        not_got(s, 'the ruler as it\'s dragged', typed('measure.dragged'))
        not_got(s, 'the ruler kept', typed('measure.shown'))
    status(p2, 'POST', f'{vtt}/commands', 403, 'shows a measure',
           {'type': 'measure.show', 'scene_id': sid, 'measure': ruler})
    refused = command(p2, 403, 'moves Ezmerelda\'s token', scene_id=sid, type='token.move', token_id=own['id'], x=30, y=36)
    expect('the curtain is why', 'curtain' in (refused or {}).get('detail', ''), True)
    status(p2, 'POST', f'{vtt}/commands', 403, 'pings', {'type': 'ping', 'scene_id': sid, 'x': 1, 'y': 1})
    status(p2, 'POST', f'{vtt}/commands', 422, 'moves a token naming no scene',
           {'type': 'token.move', 'token_id': own['id'], 'x': 30, 'y': 36})
    status(p2, 'POST', f'{vtt}/commands', 200, 'gives Ezmerelda 3 temporary hit points, naming no scene',
           {'type': 'health.update', 'character_id': ezmerelda, 'hp_temp': 3})
    got(s_p2, 'their own character\'s change', typed('character.updated', character_id=ezmerelda))
    not_got(s_p1, 'someone else\'s character', typed('character.updated', character_id=ezmerelda))
    got(s_dm, 'the change', typed('character.updated', character_id=ezmerelda))

    print('lifting the curtain')
    put(dm, 200, 'lifts it for ttrpg_user2', {'down': True, 'lifted_user_ids': [members['ttrpg_user2']]})
    reloaded(s_p2, 'lifted for them')
    not_got(s_p1, 'that it was lifted for someone', lambda e: e.get('event') in ('reload', 'curtain.changed'))
    seen = state(p2)
    expect('ttrpg_user2 is back on the scene, the goblin on it',
           (seen.get('curtained'), (seen.get('scene') or {}).get('id'), goblin['id'] in {t['id'] for t in seen['tokens']}),
           (None, sid, True))
    expect('ttrpg_user is still behind it', state(p1).get('curtained'), True)
    expect('the DM sees who it\'s lifted for', state(dm).get('curtain'), {'down': True, 'lifted_user_ids': [members['ttrpg_user2']]})
    s_p2 = reopen(p2)
    put(dm, 200, 'lifts it for everyone', {'down': False})
    reloaded(s_p1, 'lifted for everyone')
    not_got(s_p2, 'a reload (it was already lifted for them)', typed('reload'))
    expect('ttrpg_user is back on the scene', ((state(p1).get('scene') or {}).get('id')), sid)
    s_p1 = reopen(p1)

    status(p2, 'POST', f'{vtt}/commands', 200, 'takes the temporary hit points off again',
           {'type': 'health.update', 'character_id': ezmerelda, 'hp_temp': 0})
    expect('the DM\'s ruler is in their state again', [m['user_id'] for m in state(p1).get('measures', [])],
           [state(dm)['user_id']])
    command(dm, 200, 'clears the ruler', scene_id=sid, type='measure.clear')
    command(dm, 200, 'removes the goblin', scene_id=sid, type='token.remove', token_id=goblin['id'])
    command(dm, 200, 'removes Ezmerelda\'s token', scene_id=sid, type='token.remove', token_id=own['id'])
    return s_p2, s_p1
