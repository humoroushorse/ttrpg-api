"""Player view (docs/vtt/lld-dnd.md, "Player view"), for table_check.py: a DM reads the state, the stream and a card as
one of the players would (view_as, on the scene the DM has open), or as a new player. Only DMs may, only as a player,
and nothing is written. The view stays on its scene when the player is moved, and says where they really are.
Run with p2 on scene_id, everyone's scene; it puts its own tokens down and removes them.
"""
import json
import uuid

from checklib import Stream, expect, got, not_got, status, typed


def check_player_view(ctx, dm, p2, members, command):
    """dm on pod A, p2 on pod B, both on scene_id; p2 plays ezmerelda"""
    vtt, vid, cid, crypt, ezmerelda = ctx['vtt'], ctx['scene_id'], ctx['campaign_id'], ctx['crypt_id'], ctx['ezmerelda']
    p2_id, dm_id = members['ttrpg_user2'], members['ttrpg_dm']

    def state(user, query=''):
        return user.call('GET', f'{vtt}/state{query}')[1] or {}

    def view(who, scene=None):
        return f'?view_as={who}' + (f'&scene={scene}' if scene else '')

    def seq():
        return state(dm).get('seq')

    def tokens(st):
        return sorted(json.dumps(t, sort_keys=True) for t in st.get('tokens', []))

    print('player view: who may, and as whom')
    status(p2, 'GET', f'{vtt}/state{view(dm_id, vid)}', 403, 'reads the state as the DM')
    status(p2, 'GET', f'{vtt}/state{view("new", vid)}', 403, 'reads the state as a new player')
    status(p2, 'GET', f'{vtt}/events?after=0&view_as=new&scene={vid}', 403, 'opens a stream as a new player')
    status(p2, 'GET', f'{vtt}/characters/{ezmerelda}{view("new")}', 403, 'reads a card as a new player')
    status(dm, 'GET', f'{vtt}/state{view(dm_id, vid)}', 422, 'views the table as a DM')
    status(dm, 'GET', f'{vtt}/state{view(uuid.uuid4(), vid)}', 422, 'views it as someone outside the campaign')
    status(dm, 'GET', f'{vtt}/state{view("someone", vid)}', 422, 'views it as "someone"')
    status(dm, 'GET', f'{vtt}/state{view(p2_id)}', 422, 'views it with no scene')
    status(dm, 'GET', f'{vtt}/events?after=0&view_as={p2_id}', 422, 'opens a view\'s stream with no scene')
    status(dm, 'GET', f'{vtt}/events?after=0&scene={vid}', 422, 'opens their own stream on a scene')

    print('player view: the state and the card as the player has them')
    own_card = status(p2, 'GET', f'{vtt}/characters/{ezmerelda}', 200, 'reads Ezmerelda\'s card')
    before = seq()
    own = state(p2)
    seen = status(dm, 'GET', f'{vtt}/state{view(p2_id, vid)}', 200, 'reads the village as ttrpg_user2')
    expect('the player\'s own state, tokens, areas, links and fight as they have them',
           (seen.get('role'), seen.get('user_id'), tokens(seen), seen.get('areas'), seen.get('links'),
            seen.get('encounter'), seen.get('settings')),
           (own.get('role'), own.get('user_id'), tokens(own), own.get('areas'), own.get('links'),
            own.get('encounter'), own.get('settings')))
    expect('where they really are', seen.get('viewing'), {'user_id': p2_id, 'scene_id': vid, 'curtained': False})
    expect('no DM details', ('members' in seen, 'curtain' in seen, seen.get('active_scene_id')), (False, False, None))
    expect('the player\'s own state names no view', 'viewing' in own, False)
    there = status(dm, 'GET', f'{vtt}/state{view(p2_id, crypt)}', 200, 'reads the crypt as ttrpg_user2')
    expect('the crypt, as a player sees it, saying they\'re in the village',
           ((there.get('scene') or {}).get('id'), [t for t in there.get('tokens', []) if t.get('layer') == 'dm'],
            (there.get('viewing') or {}).get('scene_id')), (crypt, [], vid))
    fresh = status(dm, 'GET', f'{vtt}/state{view("new", vid)}', 200, 'reads the village as a new player')
    own_ids = {t['id'] for t in own.get('tokens', [])}
    expect('a new player: a player nobody is, seeing no more than ttrpg_user2 and moving nothing',
           (fresh.get('role'), fresh.get('user_id') in members.values(),
            {t['id'] for t in fresh.get('tokens', [])} <= own_ids, any(t.get('can_move') for t in fresh.get('tokens', []))),
           ('player', False, True, False))
    as_p2 = status(dm, 'GET', f'{vtt}/characters/{ezmerelda}{view(p2_id)}', 200, 'reads Ezmerelda\'s card as ttrpg_user2')
    expect('their own card', as_p2, own_card)
    as_new = status(dm, 'GET', f'{vtt}/characters/{ezmerelda}{view("new")}', 200, 'reads it as a new player')
    expect('a new player can\'t change her', (as_new or {}).get('can_edit'), False)
    expect('nothing written by the reads', seq(), before)

    print('player view: the stream as the player has it, staying on its scene')
    after = seq()
    s_view = Stream(dm, cid, after=after, view_as=p2_id, scene=vid)
    s_new = Stream(dm, cid, after=after, view_as='new', scene=vid)
    wight = command(dm, 200, 'puts a hostile Wight in the village', scene_id=vid, type='token.add', kind='marker',
                    name='Player view check: Wight', disposition='hostile', x=40, y=40)['token']
    lurker = command(dm, 200, 'hides a lurker on the DM layer', scene_id=vid, type='token.add', kind='marker',
                     name='Player view check: Lurker', layer='dm', disposition='hostile', x=41, y=40)['token']
    rat = command(dm, 200, 'puts a rat in the crypt', scene_id=crypt, type='token.add', kind='marker',
                  name='Player view check: Rat', x=1, y=1)['token']
    for s in (s_view, s_new):
        shown = (((got(s, 'the Wight', typed('token.added', id=wight['id'])) or {}).get('data') or {}).get('payload') or {})
        expect('numbered, its name kept from players', (shown.get('token') or {}).get('name'), '')
        not_got(s, 'the lurker', typed('token.added', id=lurker['id']))
        not_got(s, 'the crypt\'s rat', typed('token.added', id=rat['id']))
    viewed, theirs = state(dm, view(p2_id, vid)), state(p2)
    expect('with tokens down, the view\'s tokens are the player\'s, the Wight but not the lurker',
           (tokens(viewed) == tokens(theirs), wight['id'] in {t['id'] for t in viewed.get('tokens', [])},
            lurker['id'] in {t['id'] for t in viewed.get('tokens', [])}), (True, True, False))
    status(dm, 'PUT', f'{vtt}/members/{p2_id}/scene', 200, 'moves ttrpg_user2 to the crypt', {'scene_id': crypt})
    got(s_view, 'their move, naming the village it stays on', typed('member.moved', user_id=p2_id, scene_id=vid))
    not_got(s_new, 'ttrpg_user2\'s move', typed('member.moved'))
    expect('the view says they\'re in the crypt now', (state(dm, view(p2_id, vid)).get('viewing') or {}).get('scene_id'),
           crypt)
    command(dm, 200, 'moves the rat', scene_id=crypt, type='token.move', token_id=rat['id'], x=2, y=1)
    not_got(s_view, 'the crypt\'s rat moving', typed('token.moved', token_id=rat['id']))
    command(dm, 200, 'moves the Wight', scene_id=vid, type='token.move', token_id=wight['id'], x=40, y=41)
    got(s_view, 'the village\'s Wight moving', typed('token.moved', token_id=wight['id']))
    status(dm, 'PUT', f'{vtt}/members/{p2_id}/scene', 200, 'brings ttrpg_user2 back', {'scene_id': None})
    got(s_view, 'their move back', typed('member.moved', user_id=p2_id, scene_id=vid))
    for token in (wight, lurker):
        command(dm, 200, f'removes {token["name"]}', scene_id=vid, type='token.remove', token_id=token['id'])
    command(dm, 200, 'removes the rat', scene_id=crypt, type='token.remove', token_id=rat['id'])
    got(s_view, 'the Wight going', typed('token.removed', token_id=wight['id']))
    names = ('Player view check: Wight', 'Player view check: Lurker', 'Player view check: Rat', lurker['id'], rat['id'])
    leaked = sorted({x for s in (s_view, s_new) for x in names if x in s.everything()})
    expect('true names, the DM layer or another scene in a view\'s stream', leaked, [])
    expect('ttrpg_user2 is back in the village', (state(p2).get('scene') or {}).get('id'), vid)
    for s in (s_view, s_new):
        s.close()
