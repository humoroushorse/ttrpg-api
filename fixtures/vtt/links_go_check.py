"""Going through scene links (docs/vtt/lld-dnd.md, "Scene links", slice 2), for table_check.py: link.go sends a token to
the other end, on one scene or across, taking a character's players with it; who may send what; a link that goes
through on arrival; a fight across scenes; a numbered marker's number; and reset bringing back a token that left.
Run with p2 on scene_id, everyone's scene; it makes its own scenes and tokens and takes them away after.
"""
from checklib import expect, got, not_got, status, typed


def check_links_go(ctx, dm, p2, s_dm, s_p2, members, command):
    """dm on pod A, p2 on pod B, on scene_id; p2 plays ezmerelda, who has no token on scene_id yet"""
    vtt, vid, ezmerelda = ctx['vtt'], ctx['scene_id'], ctx['ezmerelda']
    p2_id = members['ttrpg_user2']

    def state(user, scene_id=None):
        return user.call('GET', f'{vtt}/state' + (f'?scene={scene_id}' if scene_id else ''))[1] or {}

    def token_in(st, token_id):
        return next((t for t in st.get('tokens', []) if t['id'] == token_id), None)

    def payload(e):
        return ((e or {}).get('data') or {}).get('payload') or {}

    def link(scene_id, x, y, description, far_scene_id, far_description, players='usable', through_on_arrival=False,
             **more):
        """through_on_arrival None: left out, the server's default"""
        if through_on_arrival is not None:
            more['through_on_arrival'] = through_on_arrival
        command(dm, 200, f'makes {description}', scene_id=scene_id, type='link.add', x=x, y=y, description=description,
                far_scene_id=far_scene_id, far_description=far_description, players=players, **more)
        made = got(s_dm, description, lambda e: e.get('event') == 'link.added' and any(
            end.get('description') == description for end in (payload(e).get('link') or {}).get('ends', [])))
        return (payload(made).get('link') or {}).get('id')

    def finish(link_id, scene_id, x, y):
        command(dm, 200, 'places its far end', scene_id=scene_id, type='link.update', link_id=link_id, end=1, x=x, y=y)

    def go(user, want, label, link_id, token_id, scene_id=vid):
        return command(user, want, label, scene_id=scene_id, type='link.go', link_id=link_id, token_id=token_id)

    def added_on(token_id, scene_id):
        return lambda e: e.get('event') == 'token.added' and (payload(e).get('token') or {}).get('id') == token_id \
            and (payload(e).get('token') or {}).get('scene_id') == scene_id

    def move(user, label, token_id, x, y, scene_id=vid):
        command(user, 200, label, scene_id=scene_id, type='token.move', token_id=token_id, x=x, y=y)

    print('going through links: the scenes, links and tokens')
    hall = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the hall', {'name': 'Go check: Hall', 'width_cells': 10, 'height_cells': 10})
    cellar = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the cellar', {'name': 'Go check: Cellar', 'width_cells': 6, 'height_cells': 6})
    hid, cid = hall['id'], cellar['id']
    door = link(vid, 2, 2, 'Go check: into the hall', hid, 'Go check: out to the village')
    finish(door, hid, 1, 1)
    secret = link(vid, 3, 3, 'Go check: a crack in the wall', cid, 'Go check: back up', players='hidden')
    finish(secret, cid, 5, 5)
    shown = link(vid, 4, 4, 'Go check: the DM\'s stair', hid, 'Go check: down', players='shown')
    finish(shown, hid, 2, 2)
    pit = link(vid, 6, 6, 'Go check: a pit', vid, 'Go check: the pit\'s bottom', through_on_arrival=True)
    finish(pit, vid, 9, 9)
    unfinished = link(vid, 7, 7, 'Go check: not there yet', cid, 'Go check: nowhere', through_on_arrival=None)
    expect('a link goes through on arrival unless told otherwise',
           [l.get('through_on_arrival') for l in state(dm).get('links', []) if l['id'] == unfinished], [True])
    ez = command(dm, 200, 'places Ezmerelda by the door', scene_id=vid, type='token.add', kind='character',
                 character_id=ezmerelda, x=2, y=2)['token']['id']
    ez_hall = command(dm, 200, 'places Ezmerelda in the hall too', scene_id=hid, type='token.add', kind='character',
                      character_id=ezmerelda, x=8, y=8)['token']['id']
    goblin = command(dm, 200, 'places a goblin on the crack', scene_id=vid, type='token.add', kind='marker',
                     name='Go check: Goblin', disposition='hostile', x=3, y=3)['token']
    rat = command(dm, 200, 'places a rat in the cellar', scene_id=cid, type='token.add', kind='marker',
                  name='Go check: Rat', disposition='hostile', x=0, y=5)['token']
    command(dm, 200, 'gives the rat the goblin\'s number', scene_id=cid, type='token.update', token_id=rat['id'],
            number=goblin['number'])

    print('going through links: who may send what')
    go(p2, 404, 'sends Ezmerelda through the hidden crack', secret, ez)
    go(dm, 409, 'sends Ezmerelda through an unfinished link', unfinished, ez)
    go(dm, 422, 'sends the goblin through the door it isn\'t on', door, goblin['id'])
    move(p2, 'walks Ezmerelda onto the DM\'s stair', ez, 4, 4)
    go(p2, 403, 'takes the DM\'s stair', shown, ez)
    move(p2, 'walks her back to the door', ez, 2, 2)
    move(dm, 'moves the goblin onto the door', goblin['id'], 2, 2)
    go(p2, 403, 'sends the goblin through', door, goblin['id'])
    move(dm, 'moves the goblin back onto the crack', goblin['id'], 3, 3)

    print('going through links: across, with her player')
    go(p2, 200, 'takes Ezmerelda through the door', door, ez)
    left = payload(got(s_p2, 'where she went, before following her', typed('token.went', token_id=ez)))
    expect('from the village\'s door, named as read there, to the hall\'s (named there only)',
           ((left.get('from') or {}).get('description'), (left.get('to') or {}).get('scene_id'),
            (left.get('to') or {}).get('description')), ('Go check: into the hall', hid, ''))
    got(s_p2, 'their own move to the hall', typed('member.moved', user_id=p2_id, scene_id=hid))
    for scene_id in (vid, hid):
        got(s_dm, f'where she went, on {"the village" if scene_id == vid else "the hall"}',
            lambda e, at=scene_id: e.get('event') == 'token.went' and (e['data'] or {}).get('scene_id') == at)
    got(s_dm, 'the hall\'s other Ezmerelda going', typed('token.removed', token_id=ez_hall))
    got(s_dm, 'her leaving the village', typed('token.removed', token_id=ez))
    arrived = payload(got(s_dm, 'her arriving in the hall, the same token', added_on(ez, hid))).get('token') or {}
    expect('on the hall\'s tile', (arrived.get('scene_id'), arrived.get('x'), arrived.get('y')), (hid, 1, 1))
    theirs = state(p2)
    expect('ttrpg_user2 is in the hall with her, not away',
           ((theirs.get('scene') or {}).get('id'), (token_in(theirs, ez) or {}).get('away', False)), (hid, False))
    expect('the hall has one Ezmerelda', [t['id'] for t in state(dm, hid).get('tokens', []) if t.get('character_id') == ezmerelda],
           [ez])
    go(p2, 200, 'takes her back out', door, ez, scene_id=hid)
    got(s_p2, 'their move back, with everyone', typed('member.moved', user_id=p2_id, scene_id=vid))
    expect('back in the village on the door', [(t['x'], t['y']) for t in state(p2).get('tokens', []) if t['id'] == ez],
           [(2, 2)])
    expect('nobody is moved off the active scene', state(dm).get('members') or [], [])

    print('going through links: on arrival')
    move(p2, 'walks Ezmerelda into the pit', ez, 6, 6)
    got(s_p2, 'her falling to its bottom', typed('token.moved', token_id=ez, x=9, y=9))
    fell = payload(got(s_p2, 'where she went', typed('token.went', token_id=ez, link_id=pit)))
    expect('from the pit\'s tile to its bottom', ((fell.get('from') or {}).get('x'), (fell.get('to') or {}).get('x')), (6, 9))
    expect('she stays at the bottom: landing doesn\'t send her back', (token_in(state(p2), ez) or {}).get('x'), 9)
    command(dm, 200, 'makes the DM\'s stair go through on arrival', scene_id=vid, type='link.update', link_id=shown,
            through_on_arrival=True)
    move(p2, 'walks her onto the DM\'s stair', ez, 4, 4)
    expect('a player\'s move doesn\'t use a link only the DM sends through',
           ((token_in(state(p2), ez) or {}).get('x'), (state(p2).get('scene') or {}).get('id')), (4, vid))
    command(dm, 200, 'makes the door go through on arrival', scene_id=vid, type='link.update', link_id=door,
            through_on_arrival=True)
    command(p2, 200, 'walks her onto the door (a group move)', scene_id=vid, type='tokens.move',
            moves=[{'token_id': ez, 'x': 2, 'y': 2}])
    got(s_p2, 'their move to the hall, on arrival', typed('member.moved', user_id=p2_id, scene_id=hid))
    go(p2, 200, 'takes her back out', door, ez, scene_id=hid)
    got(s_p2, 'back with everyone', typed('member.moved', user_id=p2_id, scene_id=vid))

    print('going through links: a fight across scenes, a number taken')
    command(dm, 200, 'starts a fight with the goblin', scene_id=vid, type='encounter.start', token_ids=[goblin['id']])
    for s in (s_dm, s_p2):
        got(s, 'the fight starting', typed('encounter.started'))
    go(dm, 200, 'sends the goblin through the hidden crack', secret, goblin['id'])
    got(s_p2, 'the goblin leaving the village', typed('token.removed', token_id=goblin['id']))
    hidden = payload(got(s_p2, 'that it went', typed('token.went', token_id=goblin['id'])))
    expect('nothing of the hidden crack named', ((hidden.get('from') or {}).get('description'),
                                                 (hidden.get('to') or {}).get('description')), ('', ''))
    not_got(s_p2, 'the goblin arriving in the cellar', added_on(goblin['id'], cid))
    fought = payload(got(s_dm, 'the fight hearing the goblin is elsewhere', lambda e: e.get('event') == 'encounter.updated'
                         and any(c.get('elsewhere') for c in payload(e).get('combatants', []))))
    there = token_in(state(dm, cid), goblin['id']) or {}
    expect('in the cellar, its number now the cellar\'s next', (there.get('number') not in (None, rat['number'])), True)
    expect('the fight\'s event says so, for DMs where',
           [(c.get('elsewhere'), c.get('token_scene_id')) for c in fought.get('combatants', [])], [(True, cid)])
    dm_fight = (state(dm).get('encounter') or {}).get('combatants', [])
    expect('the DMs\' village fight keeps it, elsewhere, with its face',
           [(c['token_id'], c.get('elsewhere'), c.get('token_scene_id'), bool(c.get('face'))) for c in dm_fight],
           [(goblin['id'], True, cid, True)])
    p2_fight = (state(p2).get('encounter') or {}).get('combatants', [])
    expect('players see it\'s elsewhere, not where', [(c.get('elsewhere'), c.get('token_scene_id')) for c in p2_fight],
           [(True, None)])
    command(dm, 200, 'ends the fight', scene_id=vid, type='encounter.end')
    for s in (s_dm, s_p2):
        got(s, 'the fight ending', typed('encounter.ended'))

    print('going through links: reset brings it back')
    hatch = link(hid, 0, 0, 'Go check: a hatch', cid, 'Go check: up the ladder')
    finish(hatch, cid, 0, 0)
    statue = command(dm, 200, 'puts a statue in the hall', scene_id=hid, type='token.add', kind='marker',
                     name='Go check: Statue', x=5, y=5)['token']['id']
    status(dm, 'PUT', f'/vtt/scenes/{hid}/start', 200, 'saves the hall\'s start')
    move(dm, 'moves the statue onto the hatch', statue, 0, 0, scene_id=hid)
    go(dm, 200, 'sends it down to the cellar', hatch, statue, scene_id=hid)
    expect('the statue is in the cellar', bool(token_in(state(dm, cid), statue)), True)
    status(dm, 'POST', f'/vtt/scenes/{hid}/reset', 200, 'resets the hall')
    got(s_dm, 'the statue leaving the cellar', typed('token.removed', token_id=statue))
    back = token_in(state(dm, hid), statue) or {}
    expect('the statue back at its start, the same token', (back.get('x'), back.get('y')), (5, 5))
    expect('and not in the cellar', token_in(state(dm, cid), statue), None)

    print('going through links: clearing up')
    command(dm, 200, 'removes Ezmerelda from the village', scene_id=vid, type='token.remove', token_id=ez)
    for link_id in (door, secret, shown, pit, unfinished):
        command(dm, 200, 'removes a link', scene_id=vid, type='link.remove', link_id=link_id)
    for scene in (hall, cellar):
        status(dm, 'DELETE', f'/vtt/scenes/{scene["id"]}', 200, f'trashes {scene["name"]}')
    expect('ttrpg_user2 is in the village, with no token there',
           ((state(p2).get('scene') or {}).get('id'), token_in(state(p2), ez)), (vid, None))
    # what this check didn't read stays out of the later checks' way
    for s in (s_dm, s_p2):
        s.none(lambda e: False, wait=1)
        s.pending.clear()
