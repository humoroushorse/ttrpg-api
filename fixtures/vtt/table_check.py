"""Checks the tabletop through two running go_dnd instances (two pods behind no load balancer), as four
signed-in users: ttrpg_dm runs a new campaign on pod A, ttrpg_user2 plays on pod B, ttrpg_user plays on
pod A, and ttrpg_user3 is an outsider on pod B. The DM and both players keep an event stream open, so
each step checks what every one of them was sent (and wasn't), not just the HTTP answers.

    TTRPG_PASSWORD=... python3 table_check.py            (every test user shares the password)
    DND_API_A=http://localhost:8014/api/v1  DND_API_B=http://localhost:8015/api/v1   (the defaults)

Both instances need the same NATS and database. It creates the campaign "Table check <time>", three
characters and some scenes, and deletes the campaign at the end. The fight is in encounters_check.py, monsters
in monsters_check.py, who sees a token in seen_by_check.py, group moves in group_move_check.py, the curtain in
curtain_check.py, away tokens in away_check.py, areas in areas_check.py, cast areas in casts_check.py, casting and active spells in spells_check.py, actions and movement on a turn in turn_check.py, limited uses and item charges in uses_check.py, group inventory in inventory_check.py, the campaign log in log_check.py, the dice panel and play settings in dice_check.py, the campaign's clock in clock_check.py, items at the table in items_check.py, summons in summons_check.py, shared measures in measures_check.py, saved markers in saved_markers_check.py, copy scene in copy_check.py, scene links in links_check.py and links_go_check.py, player view in player_view_check.py, and what
they share in checklib.py.
"""

import json
import os
import sys
import time
import uuid

import checklib
from checklib import Stream, User, expect, got, not_got, status, typed
import away_check
from areas_check import check_areas
from casts_check import check_casts
from spells_check import check_spells
from turn_check import check_turns
from uses_check import check_uses
from inventory_check import check_inventory
from log_check import check_log, check_play_log
from dice_check import check_dice
from clock_check import check_clock
from items_check import check_items
from summons_check import check_summons
from copy_check import check_copy
from links_check import check_links
from links_go_check import check_links_go
from player_view_check import check_player_view
from curtain_check import check_curtain
from encounters_check import SECRETS, check_encounters
from group_move_check import check_group_moves
from measures_check import check_measures
from saved_markers_check import check_saved_markers
from monsters_check import MONSTER_SECRETS, check_monsters
from seen_by_check import check_seen_by

POD_A = os.environ.get('DND_API_A', 'http://localhost:8014/api/v1')
POD_B = os.environ.get('DND_API_B', 'http://localhost:8015/api/v1')


def main():
    dm, p2 = User('ttrpg_dm', POD_A), User('ttrpg_user2', POD_B)
    p1, out = User('ttrpg_user', POD_A), User('ttrpg_user3', POD_B)
    print(f'pods: A {POD_A} (ttrpg_dm, ttrpg_user), B {POD_B} (ttrpg_user2, ttrpg_user3)')

    print('a campaign, two players, their characters')
    c = status(dm, 'POST', '/campaigns', 200, 'creates a campaign', {'name': f'Table check {time.strftime("%H:%M:%S")}'})
    cid, vtt = c['id'], f'/vtt/campaigns/{c["id"]}'
    token = status(dm, 'POST', f'/campaigns/{cid}/invites', 200, 'makes a link', {'expires_in': '1h'})['token']
    status(p2, 'POST', f'/invite-links/{token}/accept', 200, 'joins')
    status(p1, 'POST', f'/invite-links/{token}/accept', 200, 'joins')
    ezmerelda = status(p2, 'POST', '/characters', 200, 'creates Ezmerelda', {'name': 'Table check: Ezmerelda', 'campaign_id': cid})['id']
    ismark = status(p1, 'POST', '/characters', 200, 'creates Ismark', {'name': 'Table check: Ismark', 'campaign_id': cid})['id']
    stranger = status(out, 'POST', '/characters', 200, 'creates a character elsewhere', {'name': 'Table check: stranger'})['id']
    members = {m['username']: m['user_id'] for m in dm.call('GET', f'/campaigns/{cid}/members')[1]['entities']}

    print('before there is a table')
    status(out, 'GET', f'{vtt}/scenes', 404, 'lists the scenes (not in the campaign)')
    st = status(p2, 'GET', f'{vtt}/state', 200, 'reads the state')
    expect('no scene yet', (st.get('scene'), st.get('seq')), (None, 0))
    expect('the state names the caller as events do', st.get('user_id'), members['ttrpg_user2'])
    status(p2, 'POST', f'{vtt}/scenes', 403, 'creates a scene', {'name': 'x', 'width_cells': 5, 'height_cells': 5})
    status(dm, 'POST', f'{vtt}/scenes', 422, 'creates a scene with no size', {'name': 'x'})

    print('a scene tree: Barovia > Village > Tavern, Barovia > Crypt')
    barovia = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates Barovia (overland, gridless, miles)', {
        'name': 'Barovia', 'grid_type': 'none', 'width_cells': 40, 'height_cells': 30, 'cell_px': 100,
        'grid_distance': 1, 'grid_units': 'mi', 'background_sources': [
            {'url': 'https://example.test/barovia.avif', 'type': 'image/avif'}, {'url': 'https://example.test/barovia.png'}]})
    village = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the village', {'name': 'Village of Barovia', 'parent_id': barovia['id'], 'width_cells': 50, 'height_cells': 50})
    tavern = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the tavern', {'name': 'Blood on the Vine', 'parent_id': village['id'], 'width_cells': 20, 'height_cells': 15, 'cell_px': 70.5})
    crypt = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the crypt', {'name': 'Crypt', 'parent_id': barovia['id'], 'width_cells': 20, 'height_cells': 20})
    expect('defaults', (tavern['grid_type'], tavern['grid_distance'], tavern['grid_units'], tavern['settings']['token_reveal']), ('square', 5, 'ft', 'numbers'))
    status(dm, 'PATCH', f'/vtt/scenes/{village["id"]}', 422, 'moves the village under its own tavern', {'parent_id': tavern['id']})
    status(dm, 'PATCH', f'/vtt/scenes/{tavern["id"]}', 422, 'sets a javascript: background', {'background_sources': [{'url': 'javascript:alert(1)'}]})
    status(out, 'PATCH', f'/vtt/scenes/{tavern["id"]}', 404, 'renames a scene (not in the campaign)', {'name': 'mine'})
    scenes = status(dm, 'GET', f'{vtt}/scenes', 200, 'lists the scenes')
    expect('four scenes, none active', (len(scenes['entities']), scenes['active_scene_id']), (4, None))

    print('streams: one per user, two pods')
    s_dm = Stream(dm, cid, after=dm.call('GET', f'{vtt}/state')[1]['seq'])
    s_p2 = Stream(p2, cid, after=p2.call('GET', f'{vtt}/state')[1]['seq'])
    s_p1 = Stream(p1, cid, after=p1.call('GET', f'{vtt}/state')[1]['seq'])
    expect('stream headers', (s_dm.headers.get('Content-Type'), s_dm.headers.get('Cache-Control'), s_dm.headers.get('X-Accel-Buffering')),
           ('text/event-stream', 'no-cache, no-transform', 'no'))
    def retry_ms(s, timeout=2):
        deadline = time.time() + timeout
        while not s.text and time.time() < deadline:
            time.sleep(0.02)
        key, _, value = (s.text[0] if s.text else '').partition(':')
        return int(value) if key == 'retry' else None
    expect('each stream asks for a random reconnect wait (TABLE_STREAM_RETRY_MIN to _MAX, 2 to 10 s by default)',
           all(w is not None and 2000 <= w <= 10000 for w in map(retry_ms, (s_dm, s_p2, s_p1))), True)
    status(out, 'GET', f'{vtt}/events?after=0', 404, 'opens the stream (not in the campaign)')
    status(p2, 'GET', f'{vtt}/events', 422, 'opens the stream without a seq')

    print('the DM opens the tavern')
    status(dm, 'PUT', f'{vtt}/active-scene', 200, 'activates the tavern', {'scene_id': tavern['id']})
    for s in (s_dm, s_p2, s_p1):
        got(s, 'scene.activated', typed('scene.activated', scene_id=tavern['id']))
    expect('a player\'s copy has no DM details', 'previous_scene_id' in s_p2.everything(), False)
    listed = status(p2, 'GET', f'{vtt}/scenes', 200, 'lists the scenes')
    expect('a player sees only the tavern, outside the tree', [(e['name'], e['parent_id']) for e in listed['entities']], [('Blood on the Vine', None)])
    expect('the scene is in the player\'s state', p2.call('GET', f'{vtt}/state')[1]['scene']['name'], 'Blood on the Vine')
    now = p2.call('GET', f'{vtt}/state')[1]['seq']
    expect('a state asked to include the latest seq does',
           status(p2, 'GET', f'{vtt}/state?min_seq={now}', 200, 'reads the state with min_seq').get('seq', -1) >= now, True)
    status(p2, 'GET', f'{vtt}/state?min_seq=-1', 422, 'reads the state with a negative min_seq')
    status(dm, 'GET', f'{vtt}/state?scene={uuid.uuid4()}', 404, 'opens a scene that doesn\'t exist (checked on the primary too)')

    print('tokens')
    sid = tavern['id']

    def command(user, want, label, **body):
        return status(user, 'POST', f'{vtt}/commands', want, label, {'scene_id': body.pop('scene_id', sid), **body})

    t2 = command(dm, 200, 'places Ezmerelda', type='token.add', kind='character', character_id=ezmerelda, x=2, y=2)['token']
    t1 = command(dm, 200, 'places Ismark', type='token.add', kind='character', character_id=ismark, x=3, y=2)['token']
    spawn = command(dm, 200, 'places a hostile marker', type='token.add', kind='marker', name='Vampire Spawn', disposition='hostile', x=10, y=5)['token']
    spawn2 = command(dm, 200, 'places another', type='token.add', kind='marker', name='Vampire Spawn', disposition='hostile', x=11, y=5)['token']
    ambush = command(dm, 200, 'hides one on the DM layer', type='token.add', kind='marker', name='Ambush', layer='dm', disposition='hostile', x=12, y=5)['token']
    raven = command(dm, 200, 'places Ezmerelda\'s raven', type='token.add', kind='marker', name='Raven', controller_character_id=ezmerelda, disposition='party', size_cells=0.5, x=2.5, y=3)['token']
    expect('the sheet\'s name, party, #none', (t2['name'], t2['disposition'], t2['number']), ('Table check: Ezmerelda', 'party', None))
    expect('hostile markers are numbered, players see only "#n"', (spawn['number'], spawn['player_name'], spawn2['number']), (1, '', 2))
    command(p2, 403, 'places a token', type='token.add', kind='marker', name='mine', x=1, y=1)
    command(dm, 409, 'places Ezmerelda twice in a scene', type='token.add', kind='character', character_id=ezmerelda, x=5, y=5)
    command(dm, 422, 'places a character from outside the campaign', type='token.add', kind='character', character_id=stranger, x=5, y=5)
    command(dm, 422, 'places a token off the map', type='token.add', kind='marker', name='x', x=19.5, y=1)
    command(dm, 422, 'sends a field token.move doesn\'t take', type='token.move', token_id=spawn['id'], x=1, y=1, name='x')

    got(s_p2, 'the hostile marker as just #1', typed('token.added', id=spawn['id'], name='', number=1))
    got(s_p2, 'Ezmerelda', typed('token.added', id=t2['id'], can_move=True))
    got(s_p2, 'Ismark, not movable by them', typed('token.added', id=t1['id'], can_move=False))
    got(s_p2, 'the raven, movable by them', typed('token.added', id=raven['id'], can_move=True))
    not_got(s_p2, 'the DM-layer token', typed('token.added', id=ambush['id']))
    got(s_dm, 'the DM-layer token', typed('token.added', id=ambush['id'], name='Ambush'))
    got(s_dm, 'the true name', typed('token.added', id=spawn['id'], name='Vampire Spawn', player_name=''))

    print('moves, across pods')
    seq = command(p2, 200, 'moves Ezmerelda (on pod B)', type='token.move', token_id=t2['id'], x=4, y=4)['seq']
    got(s_dm, 'the move from pod B (on pod A)', typed('token.moved', token_id=t2['id'], x=4))
    got(s_p1, 'the move from pod B (on pod A)', typed('token.moved', token_id=t2['id'], x=4))
    got(s_p2, 'their own move back', lambda e: e.get('event') == 'token.moved' and e.get('id') == str(seq))
    command(p2, 200, 'moves the raven they control', type='token.move', token_id=raven['id'], x=3.5, y=3.5)
    command(p2, 403, 'moves Ismark', type='token.move', token_id=t1['id'], x=5, y=5)
    command(p2, 403, 'moves the vampire spawn', type='token.move', token_id=spawn['id'], x=5, y=5)
    command(p2, 404, 'moves the hidden token', type='token.move', token_id=ambush['id'], x=5, y=5)
    command(p1, 403, 'moves Ezmerelda', type='token.move', token_id=t2['id'], x=5, y=5)
    command(dm, 200, 'moves the vampire spawn', type='token.move', token_id=spawn['id'], x=9, y=5)
    retry = str(uuid.uuid4())
    first = command(p2, 200, 'moves with a command_id', type='token.move', token_id=t2['id'], x=6, y=6, command_id=retry)['seq']
    again = command(p2, 200, 'retries the same command', type='token.move', token_id=t2['id'], x=7, y=7, command_id=retry)['seq']
    where = [t for t in p2.call('GET', f'{vtt}/state')[1]['tokens'] if t['id'] == t2['id']][0]
    expect('a retry answers with the first seq and changes nothing', (again == first, where['x']), (True, 6))
    expect('players\' tokens in state, with can_move',
           sorted((t['name'], t['can_move']) for t in p2.call('GET', f'{vtt}/state')[1]['tokens']),
           sorted([('', False), ('', False), ('Raven', True), ('Table check: Ezmerelda', True), ('Table check: Ismark', False)]))

    print('pings')
    status(p2, 'POST', f'{vtt}/commands', 200, 'pings', {'type': 'ping', 'scene_id': sid, 'x': 5, 'y': 5})
    ping = got(s_dm, 'the ping', typed('ping', x=5))
    expect('a ping has no seq', ping is not None and 'id' not in ping, True)
    got(s_p1, 'the ping', typed('ping', x=5))
    codes = [p2.call('POST', f'{vtt}/commands', {'type': 'ping', 'scene_id': sid, 'x': 1, 'y': 1})[0] for _ in range(14)]
    expect('pinging nonstop is slowed down', 429 in codes, True)

    print('names and layers revealed and hidden')
    command(dm, 200, 'names the spawn for players', type='token.update', token_id=spawn['id'], player_name='Hooded figure', player_disposition='friendly')
    got(s_p2, 'the shown name and disposition', typed('token.updated', id=spawn['id'], name='Hooded figure', disposition='friendly'))
    command(dm, 200, 'reveals the ambush as "Shadow"', type='token.update', token_id=ambush['id'], layer='tokens', player_name='Shadow')
    got(s_p2, 'the revealed token', typed('token.added', id=ambush['id'], name='Shadow'))
    command(dm, 200, 'hides it again', type='token.update', token_id=ambush['id'], layer='dm')
    got(s_p2, 'it gone', typed('token.removed', token_id=ambush['id']))
    command(dm, 409, 'gives the second spawn the first one\'s number', type='token.update', token_id=spawn2['id'], number=1)

    print('start layout and reset')
    status(p2, 'PUT', f'/vtt/scenes/{sid}/start', 403, 'saves the start layout')
    status(out, 'PUT', f'/vtt/scenes/{sid}/start', 404, 'saves the start layout (not in the campaign)')
    status(dm, 'POST', f'/vtt/scenes/{sid}/reset', 409, 'resets a scene with no start saved')
    saved = status(dm, 'PUT', f'/vtt/scenes/{sid}/start', 200, 'saves the tavern as it is now as its start')
    expect('the scene says when', saved.get('start_saved_at') is not None, True)
    got(s_dm, 'scene.start_saved with all six tokens, the hidden one too', typed('scene.start_saved', scene_id=sid, tokens=6))
    not_got(s_p2, 'scene.start_saved', typed('scene.start_saved'))
    expect('players don\'t see whether a scene has a start', p2.call('GET', f'{vtt}/scenes')[1]['entities'][0].get('start_saved_at'), None)
    command(p2, 200, 'moves Ezmerelda off her start', type='token.move', token_id=t2['id'], x=1, y=1)
    command(dm, 200, 'moves the spawn', type='token.move', token_id=spawn['id'], x=1, y=10)
    command(dm, 200, 'removes the second spawn', type='token.remove', token_id=spawn2['id'])
    command(dm, 200, 'places a goblin after the start', type='token.add', kind='marker', name='Goblin', disposition='hostile', x=15, y=10)
    status(p2, 'POST', f'/vtt/scenes/{sid}/reset', 403, 'resets the scene')
    status(out, 'POST', f'/vtt/scenes/{sid}/reset', 404, 'resets the scene (not in the campaign)')
    status(dm, 'POST', f'/vtt/scenes/{sid}/reset', 200, 'resets the tavern')
    for s in (s_dm, s_p2, s_p1):
        got(s, 'scene.reset', typed('scene.reset', scene_id=sid))
    back = {t['id']: t for t in dm.call('GET', f'{vtt}/state')[1]['tokens']}
    expect('the start\'s six tokens are back under their ids, the goblin gone',
           sorted(back) == sorted([t2['id'], t1['id'], spawn['id'], spawn2['id'], ambush['id'], raven['id']]), True)
    expect('each where it started', [(back[i]['x'], back[i]['y']) for i in (t2['id'], spawn['id'], raven['id'])],
           [(6, 6), (9, 5), (3.5, 3.5)])
    expect('the removed spawn came back as itself', (back[spawn2['id']]['number'], back[spawn2['id']]['name']), (2, 'Vampire Spawn'))
    expect('the hidden one is back, still hidden from players',
           ambush['id'] in {t['id'] for t in p2.call('GET', f'{vtt}/state')[1]['tokens']}, False)

    print('reconnecting replays what was missed')
    last = max(int(e['id']) for e in s_p2.seen if 'id' in e)
    s_p2.close()
    command(dm, 200, 'moves the spawn while ttrpg_user2 is away', type='token.move', token_id=spawn['id'], x=8, y=5)
    command(dm, 200, 'and again', type='token.move', token_id=spawn['id'], x=7, y=5)
    s_p2 = Stream(p2, cid, after=0, last_event_id=last)
    got(s_p2, 'the first missed move', typed('token.moved', token_id=spawn['id'], x=8))
    got(s_p2, 'the second', typed('token.moved', token_id=spawn['id'], x=7))
    ahead = Stream(p2, cid, last_event_id=last + 1000)
    got(ahead, 'reload when asking for a seq the log doesn\'t have', typed('reload'))
    expect('that stream ends', ahead.ended(), True)

    print('split party: ttrpg_user goes to the crypt')
    status(dm, 'PUT', f'{vtt}/members/{members["ttrpg_user"]}/scene', 200, 'moves ttrpg_user to the crypt', {'scene_id': crypt['id']})
    got(s_p1, 'where they went', typed('member.moved', scene_id=crypt['id']))
    not_got(s_p2, 'where someone else went', typed('member.moved'))
    away_check.check_split(vtt, dm, p2, s_dm, s_p2, t1['id'], t2['id'], crypt['id'], sid)
    away_check.check_editors(vtt, dm, p1, s_dm, t1['id'], ismark, members['ttrpg_user2'])
    status(dm, 'PUT', f'{vtt}/members/{members["ttrpg_dm"]}/scene', 422, 'moves a DM', {'scene_id': crypt['id']})
    skeleton = command(dm, 200, 'places a skeleton in the crypt', type='token.add', scene_id=crypt['id'], kind='marker', name='Skeleton', disposition='hostile', x=1, y=1)['token']
    got(s_p1, 'the crypt\'s token', typed('token.added', id=skeleton['id'], name=''))
    not_got(s_p2, 'the crypt\'s token', typed('token.added', id=skeleton['id']))
    command(dm, 200, 'moves Ezmerelda in the tavern', type='token.move', token_id=t2['id'], x=9, y=9)
    not_got(s_p1, 'the tavern\'s move', typed('token.moved', token_id=t2['id'], x=9))
    expect('their state is the crypt', p1.call('GET', f'{vtt}/state')[1]['scene']['name'], 'Crypt')
    status(p1, 'GET', f'{vtt}/state?scene={sid}', 404, 'reads the tavern')
    command(p1, 404, 'moves Ismark in the tavern', type='token.move', token_id=t1['id'], x=5, y=5)
    status(dm, 'DELETE', f'/vtt/scenes/{crypt["id"]}', 409, 'trashes the crypt with a player on it')
    status(dm, 'DELETE', f'/vtt/scenes/{barovia["id"]}', 409, 'trashes Barovia (the active scene is in it)')
    expect('the DM sees who is where', dm.call('GET', f'{vtt}/state')[1]['members'], [{'user_id': members['ttrpg_user'], 'scene_id': crypt['id']}])
    status(dm, 'PUT', f'{vtt}/active-scene', 200, 'moves everyone to the village', {'scene_id': village['id']})
    got(s_p1, 'everyone together again', typed('scene.activated', scene_id=village['id']))
    away_check.check_together(vtt, dm, s_dm, t1['id'], t2['id'], village['id'], sid)
    expect('ttrpg_user is in the village', p1.call('GET', f'{vtt}/state')[1]['scene']['name'], 'Village of Barovia')
    expect('the crypt goes to the trash', status(dm, 'DELETE', f'/vtt/scenes/{crypt["id"]}', 200, 'trashes the crypt'), [crypt['id']])
    expect('three scenes left', len(dm.call('GET', f'{vtt}/scenes')[1]['entities']), 3)

    print('the trash')
    status(p2, 'GET', f'{vtt}/trash', 403, 'lists the trash')
    trash = status(dm, 'GET', f'{vtt}/trash', 200, 'lists the trash')
    expect('the crypt is in it, with when, and how long it\'s kept',
           ([s['name'] for s in trash['entities']], bool(trash['entities'] and trash['entities'][0].get('deleted_at')), trash.get('keep_days')),
           (['Crypt'], True, 30))
    status(p2, 'POST', f'/vtt/scenes/{crypt["id"]}/restore', 403, 'restores the crypt')
    status(dm, 'POST', f'/vtt/scenes/{tavern["id"]}/restore', 404, 'restores a scene that isn\'t in the trash')
    back = status(dm, 'POST', f'/vtt/scenes/{crypt["id"]}/restore', 200, 'restores the crypt')
    expect('it\'s back under Barovia, with its skeleton', (back.get('parent_id'), back.get('deleted_at'),
           [t['name'] for t in dm.call('GET', f'{vtt}/state?scene={crypt["id"]}')[1]['tokens']]),
           (barovia['id'], None, ['Skeleton']))
    got(s_dm, 'scene.restored', typed('scene.restored', scene_id=crypt['id']))
    not_got(s_p2, 'scene.restored', typed('scene.restored'))
    expect('four scenes again, the trash empty', (len(dm.call('GET', f'{vtt}/scenes')[1]['entities']),
           dm.call('GET', f'{vtt}/trash')[1]['entities']), (4, []))
    status(dm, 'PATCH', f'/vtt/scenes/{crypt["id"]}', 200, 'changes the crypt\'s map, grid color and reveal', {
        'background_sources': [{'url': 'https://example.test/crypt.webp'}], 'settings': {'grid_color': '#ffffff', 'token_reveal': 'names'}})
    crypt_now = [s for s in dm.call('GET', f'{vtt}/scenes')[1]['entities'] if s['id'] == crypt['id']][0]
    expect('only what was sent changed', (crypt_now['background_sources'], crypt_now['settings']),
           ([{'url': 'https://example.test/crypt.webp'}],
            {'token_reveal': 'names', 'grid_color': '#ffffff', 'grid_opacity': 0.25}))

    vid = village['id']
    check_seen_by({'vtt': vtt, 'scene_id': vid}, dm, p2, p1, s_dm, s_p2, s_p1, ezmerelda, ismark, members, command)
    check_group_moves({'vtt': vtt, 'scene_id': vid}, dm, p2, p1, s_dm, s_p2, s_p1, ezmerelda, command)
    check_areas({'vtt': vtt, 'scene_id': vid, 'crypt_id': crypt['id']}, dm, p2, p1, s_dm, s_p2, ezmerelda, ismark, command)
    check_casts({'vtt': vtt, 'scene_id': vid}, dm, p2, p1, s_dm, s_p2, ezmerelda, command)
    check_spells({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid}, dm, p2, p1, s_dm, s_p2, s_p1, command, out)
    check_turns({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid}, dm, p2, s_dm, s_p2, command)
    check_uses({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid}, dm, p2, p1, command)
    check_inventory({'campaign_id': cid}, dm, p2, p1, s_dm)
    check_log({'campaign_id': cid, 'ezmerelda': ezmerelda, 'ismark': ismark}, dm, p2, p1, out, members)
    check_dice({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid}, dm, p2, p1, s_dm, s_p2, s_p1, members, command)
    check_clock({'vtt': vtt, 'campaign_id': cid, 'ezmerelda': ezmerelda, 'scene_id': vid}, dm, p2, p1, s_dm, s_p2, s_p1,
                command)
    check_items({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid}, dm, p2, p1, s_dm, s_p2, s_p1, command)
    check_play_log({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid, 'ezmerelda': ezmerelda, 'p1_id': members['ttrpg_user']},
                   dm, p2, p1, s_dm, s_p2, s_p1, command)
    check_summons({'vtt': vtt, 'scene_id': vid}, dm, p2, out, s_dm, ezmerelda, ismark, command)
    check_measures({'vtt': vtt, 'scene_id': vid}, dm, p2, p1, s_dm, s_p2, s_p1, members, command)
    check_saved_markers({'vtt': vtt, 'scene_id': vid}, dm, p2, s_dm, s_p2, command)
    check_copy({'vtt': vtt, 'campaign_id': cid}, dm, p2, out, s_dm, s_p2, ezmerelda, command)
    check_links({'vtt': vtt, 'scene_id': vid}, dm, p2, s_dm, s_p2, command)
    check_player_view({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid, 'crypt_id': crypt['id'], 'ezmerelda': ezmerelda},
                      dm, p2, members, command)
    check_links_go({'vtt': vtt, 'scene_id': vid, 'ezmerelda': ezmerelda}, dm, p2, s_dm, s_p2, members, command)
    s_p2, s_p1 = check_curtain({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid, 'ismark': ismark}, dm, p2, p1, s_dm, s_p2, s_p1,
                               ezmerelda, members, command)

    print('who places tokens: arrival and summons')
    expect('the table starts DM-placed, no player summons', p2.call('GET', f'{vtt}/state')[1].get('settings'),
           {'arrival': 'dm', 'summons': 'dms', 'summons_per_character': 8, 'marker_health': 'cue', 'spell_areas': 'dms',
            'cast_without_slot': 'players'})
    status(p2, 'PATCH', f'{vtt}/settings', 403, 'changes the table\'s settings', {'arrival': 'players'})
    status(dm, 'PATCH', f'/vtt/scenes/{vid}', 422, 'sets an arrival zone the old way', {'settings': {'arrival_zone': None}})
    command(dm, 200, 'gives the village a 2 × 2 arrival zone', scene_id=vid, type='area.add', area_kind='arrival',
            name='Arrival zone', cells=[[1, 1, 2], [2, 1, 2]])
    command(dm, 409, 'gives it a second one', scene_id=vid, type='area.add', area_kind='arrival', name='Again', cells=[[5, 5, 5]])
    command(dm, 422, 'gives it a zone off the grid', scene_id=vid, type='area.add', area_kind='other', name='Off',
            cells=[[0, -1, 1]])
    command(p2, 403, 'places Ezmerelda while the DM places characters', scene_id=vid, type='token.add', kind='character', character_id=ezmerelda, x=1, y=1)
    arrival_kinds = lambda: [a['kind'] for a in p2.call('GET', f'{vtt}/state')[1].get('areas', [])]
    expect('players don\'t see the arrival zone while the DM places characters', arrival_kinds(), [])
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'lets players place their own and their summons, two each',
           {'arrival': 'players', 'summons': 'players', 'summons_per_character': 2})
    expect('they do once they place their own', arrival_kinds(), ['arrival'])
    got(s_p2, 'table.updated', typed('table.updated'))
    command(p2, 422, 'places Ezmerelda outside the arrival zone', scene_id=vid, type='token.add', kind='character', character_id=ezmerelda, x=10, y=10)
    command(p2, 403, 'places Ezmerelda with a name', scene_id=vid, type='token.add', kind='character', character_id=ezmerelda, x=1, y=1, name='x')
    own = command(p2, 200, 'places Ezmerelda in the zone', scene_id=vid, type='token.add', kind='character', character_id=ezmerelda, x=1, y=1).get('token', {})
    expect('her own token, movable by her', (own.get('character_id'), own.get('can_move')), (ezmerelda, True))
    command(p2, 403, 'places Ismark', scene_id=vid, type='token.add', kind='character', character_id=ismark, x=2, y=1)
    wolf = command(p2, 200, 'summons a wolf for Ezmerelda', scene_id=vid, type='token.add', kind='marker', name='Wolf', controller_character_id=ezmerelda, x=5, y=5).get('token', {})
    expect('a summon is on the party\'s side and theirs to move', (wolf.get('disposition'), wolf.get('can_move'), wolf.get('number')), ('party', True, None))
    command(p2, 200, 'summons a second', scene_id=vid, type='token.add', kind='marker', name='Wolf', controller_character_id=ezmerelda, x=6, y=5)
    command(p2, 409, 'summons a third (the table allows two)', scene_id=vid, type='token.add', kind='marker', name='Wolf', controller_character_id=ezmerelda, x=7, y=5)
    command(p2, 403, 'summons one that nobody controls', scene_id=vid, type='token.add', kind='marker', name='Wolf', x=7, y=5)
    command(p2, 403, 'summons one shown to others under another name', scene_id=vid, type='token.add', kind='marker', name='Wolf', controller_character_id=ezmerelda, player_name='Dog', x=7, y=5)
    command(p2, 200, 'dismisses a wolf', scene_id=vid, type='token.remove', token_id=wolf['id'])
    command(p2, 403, 'removes Ezmerelda\'s own token', scene_id=vid, type='token.remove', token_id=own['id'])

    status(dm, 'PATCH', f'{vtt}/settings', 200, 'places arriving characters automatically', {'arrival': 'auto'})
    status(dm, 'PUT', f'{vtt}/members/{members["ttrpg_user"]}/scene', 200, 'moves ttrpg_user to the crypt', {'scene_id': crypt['id']})
    got(s_dm, 'Ismark placed in the crypt as ttrpg_user arrives', lambda e: e.get('event') == 'token.added'
        and (e['data'] or {}).get('scene_id') == crypt['id'] and (e['data']['payload'].get('token') or {}).get('character_id') == ismark)
    placed = command(dm, 200, 'places the party in the village', scene_id=vid, type='party.place')
    village_tokens = {t.get('character_id'): t for t in dm.call('GET', f'{vtt}/state?scene={vid}')[1]['tokens'] if t.get('character_id')}
    expect('Ismark joins Ezmerelda in the zone; she stays where she was', (placed.get('seq') is not None,
           (village_tokens.get(ismark, {}).get('x'), village_tokens.get(ismark, {}).get('y')),
           (village_tokens.get(ezmerelda, {}).get('x'), village_tokens.get(ezmerelda, {}).get('y'))),
           (True, (2, 1), (1, 1)))
    expect('placing the party again places nobody', command(dm, 200, 'places the party again', scene_id=vid, type='party.place').get('seq'), None)

    print('hit points, effects, concentration')
    card = status(p2, 'GET', f'{vtt}/characters/{ezmerelda}', 200, 'opens Ezmerelda\'s card')
    expect('her own: numbers, the sheet, and she may change them',
           (card.get('can_edit'), card.get('stats') is not None, (card.get('health') or {}).get('hp_max', 0) >= 1), (True, True, True))
    top = card['health']['hp_max']
    kept = got(s_dm, 'the maximum and AC kept for the token', typed('character.updated', character_id=ezmerelda))
    expect('the DM sees her AC', kept is not None and 'armor_class' in kept['data']['payload']['health'], True)
    other = status(p2, 'GET', f'{vtt}/characters/{ismark}', 200, 'opens Ismark\'s card')
    expect('someone else\'s: a cue, no numbers, no sheet (party sheets are summary)',
           (other.get('can_edit'), other.get('stats'), 'hp_current' in (other.get('health') or {})), (False, None, False))
    status(out, 'GET', f'{vtt}/characters/{ezmerelda}', 404, 'opens a card (not in the campaign)')

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=vid, **body)
    play(p2, 403, 'damages Ismark', type='health.update', character_id=ismark, damage=1)
    play(p2, 200, 'gets 2 temporary hit points', type='health.update', character_id=ezmerelda, hp_temp=2)
    play(p2, 200, 'takes 3 damage', type='health.update', character_id=ezmerelda, damage=3)
    mine = got(s_p2, 'their own numbers', lambda e: e.get('event') == 'character.updated'
               and (e['data']['payload'].get('health') or {}).get('hp_temp') == 0
               and (e['data']['payload'].get('health') or {}).get('hp_current') != top)
    expect('the temporary 2 went first, then 1 hit point',
           ((mine or {}).get('data') or {}).get('payload', {}).get('health', {}).get('hp_current'), max(top - 1, 0))
    cue = got(s_p1, 'a cue for Ezmerelda, without numbers', typed('character.updated', character_id=ezmerelda))
    expect('another player\'s copy has no numbers and no AC',
           cue is not None and ('hp_current' in json.dumps(cue['data']) or 'armor_class' in json.dumps(cue['data'])), False)
    play(p2, 200, 'undoes the damage', type='health.undo', character_id=ezmerelda)
    undone = [t for t in p2.call('GET', f'{vtt}/state')[1]['tokens'] if t.get('character_id') == ezmerelda][0].get('health') or {}
    expect('back to full, with the 2 temporary', (undone.get('hp_current'), undone.get('hp_temp')), (top, 2))

    play(p2, 422, 'gives her a made-up condition', type='effect.add', character_id=ezmerelda, effect_kind='condition', condition='cursed')
    play(p2, 200, 'is knocked prone', type='effect.add', character_id=ezmerelda, effect_kind='condition', condition='prone')
    got(s_p1, 'the condition', lambda e: e.get('event') == 'character.updated'
        and [x['name'] for x in e['data']['payload']['health']['effects']] == ['Prone'])
    play(p2, 403, 'adds an effect only the DMs see', type='effect.add', character_id=ezmerelda, name='Secret', visibility='dms')
    play(dm, 200, 'curses her where only DMs see', type='effect.add', character_id=ezmerelda, name='Curse of Strahd', polarity='bad', visibility='dms')
    not_got(s_p2, 'the DM\'s curse', lambda e: 'Curse of Strahd' in json.dumps(e.get('data')))
    play(p2, 403, 'blesses Ismark as Ismark', type='effect.add', character_id=ismark, effect_kind='spell', name='Bless',
         source_character_id=ismark, concentration=True)
    play(p2, 200, 'blesses Ismark as Ezmerelda, on concentration', type='effect.add', character_id=ismark, effect_kind='spell',
         name='Bless', polarity='good', source_character_id=ezmerelda, concentration=True, duration_amount=1, duration_unit='minutes')
    play(p2, 200, 'blesses herself too', type='effect.add', character_id=ezmerelda, effect_kind='spell', name='Bless',
         polarity='good', source_character_id=ezmerelda, concentration=True)
    ez = (p2.call('GET', f'{vtt}/characters/{ezmerelda}')[1].get('health') or {})
    expect('she concentrates on Bless', ez.get('concentrating_on'), 'Bless')
    play(p2, 200, 'starts Hex instead: Bless ends on both', type='effect.add', character_id=ismark, effect_kind='spell',
         name='Hex', polarity='bad', source_character_id=ezmerelda, concentration=True)
    names = lambda cid: sorted(e['name'] for e in (dm.call('GET', f'{vtt}/characters/{cid}')[1].get('health') or {}).get('effects', []))
    expect('Ismark has only Hex, Ezmerelda her own effects', (names(ismark), names(ezmerelda)), (['Hex'], ['Curse of Strahd', 'Prone']))
    play(p2, 200, 'drops concentration', type='concentration.drop', character_id=ezmerelda)
    expect('Hex is gone, and so is her concentration', (names(ismark), (p2.call('GET', f'{vtt}/characters/{ezmerelda}')[1].get('health') or {}).get('concentrating_on')),
           ([], None))

    goblin = command(dm, 200, 'places a goblin in the village', scene_id=vid, type='token.add', kind='marker', name='Goblin',
                     disposition='hostile', x=12, y=12)['token']
    play(dm, 422, 'damages it before it has hit points', type='health.update', token_id=goblin['id'], damage=1)
    play(dm, 200, 'gives it 7 hit points and AC 15', type='health.update', token_id=goblin['id'], hp_max=7, armor_class=15)
    play(p2, 403, 'damages the goblin', type='health.update', token_id=goblin['id'], damage=1)
    play(dm, 200, 'hits it for 1', type='health.update', token_id=goblin['id'], damage=1)
    seen = [t for t in p2.call('GET', f'{vtt}/state')[1]['tokens'] if t['id'] == goblin['id']][0].get('health') or {}
    expect('a player sees the goblin\'s cue, not its numbers or AC', (seen.get('cue'), 'hp_current' in seen, 'armor_class' in seen),
           ('wounded', False, False))
    status(dm, 'PATCH', f'{vtt}/settings', 200, 'hides enemies\' health from players', {'marker_health': 'hidden'})
    seen = [t for t in p2.call('GET', f'{vtt}/state')[1]['tokens'] if t['id'] == goblin['id']][0].get('health') or {}
    expect('now a locked bar', seen.get('cue'), 'hidden')
    play(p2, 200, 'puts Faerie Fire on the goblin as Ezmerelda', type='effect.add', token_id=goblin['id'], effect_kind='spell',
         name='Faerie Fire', polarity='bad', source_character_id=ezmerelda)
    play(dm, 200, 'heals the goblin fully', type='health.update', token_id=goblin['id'], heal=100)
    play(dm, 200, 'removes it', type='token.remove', token_id=goblin['id'])

    check_encounters({'vtt': vtt, 'scene_id': vid, 'campaign_id': cid, 'tavern_id': sid, 'members': members},
                     dm, p2, s_dm, s_p2, s_p1, ezmerelda, command,
                     other_pod=User('ttrpg_user2', POD_A))
    check_monsters({'vtt': vtt, 'scene_id': vid}, dm, p2, s_dm, s_p2, command)

    print('roles')
    status(dm, 'PATCH', f'/campaigns/{cid}/members/{members["ttrpg_user2"]}', 200, 'makes ttrpg_user2 a DM', {'role': 'dm'})
    got(s_p2, 'a reload as their new role', typed('reload'))
    expect('their stream ends', s_p2.ended(), True)
    s_p2 = dm_stream_of_p2 = Stream(p2, cid, after=p2.call('GET', f'{vtt}/state')[1]['seq'])
    command(dm, 200, 'moves the hidden ambush', type='token.move', token_id=ambush['id'], x=13, y=5)
    got(s_p2, 'the DM layer, as a DM now', typed('token.moved', token_id=ambush['id']))
    status(dm, 'PATCH', f'/campaigns/{cid}/members/{members["ttrpg_user2"]}', 200, 'makes them a player again', {'role': 'player'})
    got(s_p2, 'a reload as a player', typed('reload'))
    s_p2 = Stream(p2, cid, after=p2.call('GET', f'{vtt}/state')[1]['seq'])

    print('leaving takes characters and tokens along')
    status(p1, 'DELETE', f'/campaigns/{cid}/members/{members["ttrpg_user"]}', 200, 'leaves')
    got(s_dm, 'Ismark\'s token removed', typed('token.removed', token_id=t1['id']))
    got(s_dm, 'that they left', typed('member.left', user_id=members['ttrpg_user']))
    got(s_p1, 'that they left', typed('member.left', user_id=members['ttrpg_user']))
    expect('their stream ends', s_p1.ended(), True)
    status(dm, 'DELETE', f'/campaigns/{cid}/members/{members["ttrpg_user2"]}', 200, 'removes ttrpg_user2')
    got(s_dm, 'the raven losing its controller', typed('token.updated', id=raven['id'], controller_character_id=None))
    got(s_p2, 'that they were removed', typed('member.left', user_id=members['ttrpg_user2']))
    expect('their stream ends', s_p2.ended(), True)

    print('what the players never received, on any stream opened as a player')
    # ttrpg_user2's stream while they were a DM may see everything; every other player stream may not, nor a DM's
    # player view
    as_player = [s for s in Stream.opened if (s.user.name != 'ttrpg_dm' or s.as_player) and s is not dm_stream_of_p2]
    expect('player streams that were sent tokens at all (so the next check means something)',
           sum('token.added' in s.everything() for s in as_player) >= 2, True)
    secrets = ('Vampire Spawn', 'Ambush', 'Skeleton', 'previous_scene_id', 'player_name', 'player_disposition', *SECRETS,
               *MONSTER_SECRETS)
    leaked = sorted({f'{s.user.name}: {x}' for s in as_player for x in secrets if x in s.everything()})
    expect('true names or DM-only fields in a player\'s stream', leaked, [])

    print('deleting the campaign closes the table')
    status(dm, 'DELETE', f'/campaigns/{cid}', 200, 'deletes the campaign')
    got(s_dm, 'campaign.deleted', typed('campaign.deleted'))
    expect('the DM\'s stream ends', s_dm.ended(), True)

    print('ALL AS EXPECTED' if not checklib.failures else f'{checklib.failures} unexpected')
    return 1 if checklib.failures else 0


if __name__ == '__main__':
    sys.exit(main())
