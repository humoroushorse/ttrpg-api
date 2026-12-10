"""Group moves (docs/vtt/lld-dnd.md, "Selecting several"), for table_check.py: one `tokens.move`, all of them or
none, and a `token.moved` for each token a viewer sees. Run on a scene all three are on, with nothing placed at
rows 20 to 30; it removes what it places.
"""

import uuid

from checklib import expect, got, not_got, typed


def check_group_moves(ctx, dm, p2, p1, s_dm, s_p2, s_p1, ezmerelda, command):
    """dm and p1 on pod A, p2 on pod B; p2 plays Ezmerelda"""
    vtt, sid = ctx['vtt'], ctx['scene_id']

    def at(user, *tokens):
        state = {t['id']: t for t in user.call('GET', f'{vtt}/state?scene={sid}')[1]['tokens']}
        return [(state[t['id']]['x'], state[t['id']]['y']) if t['id'] in state else None for t in tokens]

    def move(user, want, label, *moves):
        return command(user, want, label, scene_id=sid, type='tokens.move',
                       moves=[{'token_id': t['id'], 'x': x, 'y': y} for t, x, y in moves])

    print('group moves')
    place = lambda name, x, **more: command(dm, 200, f'places {name}', scene_id=sid, type='token.add', kind='marker',
                                            name=f'Table check: {name}', x=x, y=20, **more)['token']
    zombie, ghoul = place('zombie', 20, disposition='hostile'), place('ghoul', 21, disposition='hostile')
    lurker = place('lurker', 22, disposition='hostile', layer='dm')
    hound = place('hound', 23, controller_character_id=ezmerelda)

    seq = move(dm, 200, 'moves three at once, one hidden', (zombie, 20, 25), (ghoul, 21, 25), (lurker, 22, 25))['seq']
    # a stream hands each event out once: the one with the answer's seq first
    last = got(s_dm, 'a move with the answer\'s seq', lambda e: e.get('event') == 'token.moved' and e.get('id') == str(seq))
    expect('the answer\'s seq is the last of the three', (last or {}).get('data', {}).get('payload', {}).get('token_id'), lurker['id'])
    for t in (zombie, ghoul):
        got(s_dm, f'the {t["name"]} moved', typed('token.moved', token_id=t['id'], y=25))
    for s, pod in ((s_p2, 'pod B'), (s_p1, 'pod A')):
        got(s, f'the zombie\'s move ({pod})', typed('token.moved', token_id=zombie['id'], y=25))
        got(s, f'the ghoul\'s move ({pod})', typed('token.moved', token_id=ghoul['id'], y=25))
        not_got(s, f'the hidden one\'s move ({pod})', typed('token.moved', token_id=lurker['id']))

    move(p2, 403, 'moves their hound and the zombie together', (hound, 23, 26), (zombie, 20, 26))
    move(p2, 404, 'moves their hound and the hidden lurker together', (hound, 23, 26), (lurker, 22, 26))
    expect('a refused move moves none of them', at(dm, hound, zombie, lurker), [(23, 20), (20, 25), (22, 25)])
    move(dm, 422, 'moves the ghoul off the scene with the zombie', (zombie, 20, 27), (ghoul, 49.5, 27))
    expect('nor does one that doesn\'t fit', at(dm, zombie, ghoul), [(20, 25), (21, 25)])
    move(dm, 422, 'moves the zombie twice in one command', (zombie, 20, 27), (zombie, 20, 28))
    command(dm, 422, 'moves 51 at once', scene_id=sid, type='tokens.move',
            moves=[{'token_id': str(uuid.uuid4()), 'x': 1, 'y': 1} for _ in range(51)])
    command(dm, 422, 'moves none', scene_id=sid, type='tokens.move', moves=[])
    command(dm, 422, 'sends a field a move doesn\'t take', scene_id=sid, type='tokens.move',
            moves=[{'token_id': zombie['id'], 'x': 1, 'y': 1, 'layer': 'dm'}])

    move(p2, 200, 'moves their hound alone (on pod B)', (hound, 24, 26))
    got(s_dm, 'the hound\'s move (on pod A)', typed('token.moved', token_id=hound['id'], x=24))
    expect('nothing else moved', at(dm, zombie, ghoul, lurker, hound), [(20, 25), (21, 25), (22, 25), (24, 26)])

    for t in (zombie, ghoul, lurker, hound):
        command(dm, 200, f'removes the {t["name"]}', scene_id=sid, type='token.remove', token_id=t['id'])
