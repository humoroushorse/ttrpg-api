"""Scene links, slice 1 (docs/vtt/lld-dnd.md, "Scene links"), for table_check.py: DMs make links between two scenes
or on one, finish them on the far tile, set what players get, move and describe the ends, and remove them. Players
see a finished link that isn't hidden, and only its end on their scene. Trashing a scene hides its links, restoring
it brings them back, a resize can't leave an end off the scene, and copy scene takes the links inside the copy.
Run with p2 on scene_id; it makes its own scenes, trashes them at the end, and removes its links.
"""
from checklib import expect, got, not_got, status


def check_links(ctx, dm, p2, s_dm, s_p2, command):
    """dm on pod A, p2 on pod B, on scene_id"""
    vtt, vid = ctx['vtt'], ctx['scene_id']

    def links(user, scene_id=None):
        path = f'{vtt}/state' + (f'?scene={scene_id}' if scene_id else '')
        return (user.call('GET', path)[1] or {}).get('links', [])

    def payload(e):
        return ((e or {}).get('data') or {}).get('payload') or {}

    def added(description):
        return lambda e: e.get('event') == 'link.added' and any(
            end.get('description') == description for end in (payload(e).get('link') or {}).get('ends', []))

    def is_link(t, link_id):
        return lambda e: e.get('event') == t and (payload(e).get('link') or {}).get('id', payload(e).get('link_id')) == link_id

    print('scene links: making one')
    tower = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the tower', {'name': 'Links check: Tower', 'width_cells': 10, 'height_cells': 10})
    cellar = status(dm, 'POST', f'{vtt}/scenes', 200, 'creates the cellar inside it',
                    {'name': 'Links check: Cellar', 'parent_id': tower['id'], 'width_cells': 6, 'height_cells': 6})
    tid, cid = tower['id'], cellar['id']
    add = dict(scene_id=vid, type='link.add', x=1, y=1, description='Up the tower', far_scene_id=tid,
               far_description='Down to the village')
    command(p2, 403, 'makes a link', **add)
    command(dm, 422, 'makes one off the scene', **{**add, 'x': 500})
    command(dm, 422, 'makes one to a scene that isn\'t in the campaign', **{**add, 'far_scene_id': vid[:-4] + '0000'})
    command(dm, 422, 'makes one with no description', **{k: v for k, v in add.items() if k != 'description'})
    command(dm, 422, 'makes one players get "secret"', **{**add, 'players': 'secret'})
    made = command(dm, 200, 'makes the village\'s stairs up the tower', **add)
    link = (got(s_dm, 'the link, unfinished', added('Up the tower')) or {})
    stairs = (payload(link).get('link') or {})
    lid = stairs.get('id')
    expect('both ends, the far one with no tile yet, shown to begin with',
           (stairs.get('players'), [(e['side'], e['scene_id'], e['x'], e['description']) for e in stairs.get('ends', [])]),
           ('shown', [(0, vid, 1, 'Up the tower'), (1, tid, None, 'Down to the village')]))
    expect('the command answers with its seq', isinstance((made or {}).get('seq'), int), True)
    not_got(s_p2, 'the unfinished link', is_link('link.added', lid))
    expect('players\' state has no unfinished link', links(p2), [])
    command(dm, 409, 'makes another on the same tile', **{**add, 'far_description': 'Elsewhere'})

    print('scene links: finishing it on the far tile')
    finish = dict(type='link.update', link_id=lid, end=1, x=2, y=3)
    command(dm, 422, 'places the far end from the village', scene_id=vid, **finish)
    command(dm, 422, 'sends x and y with no end', scene_id=tid, type='link.update', link_id=lid, x=2, y=3)
    command(dm, 422, 'changes nothing', scene_id=tid, type='link.update', link_id=lid)
    command(p2, 403, 'finishes it', scene_id=vid, type='link.update', link_id=lid, players='usable')
    command(dm, 200, 'clicks the tower\'s tile', scene_id=tid, **finish)
    seen = payload(got(s_p2, 'the finished link', is_link('link.added', lid))).get('link') or {}
    expect('only their end: no far scene, no far description',
           [(e['side'], e['scene_id'], e['x'], e['y'], e['description']) for e in seen.get('ends', [])],
           [(0, vid, 1, 1, 'Up the tower')])
    expect('in their state too', [len(l['ends']) for l in links(p2)], [1])
    expect('the DMs\' tower state has it, both ends', [len(l['ends']) for l in links(dm, tid)], [2])

    print('scene links: what players get')
    command(dm, 200, 'hides it', scene_id=vid, type='link.update', link_id=lid, players='hidden')
    got(s_p2, 'it going (hidden)', is_link('link.removed', lid))
    command(dm, 200, 'lets players use it', scene_id=vid, type='link.update', link_id=lid, players='usable')
    back = payload(got(s_p2, 'it back, usable', is_link('link.added', lid))).get('link') or {}
    expect('usable', back.get('players'), 'usable')
    command(dm, 200, 'renames the village\'s end', scene_id=vid, type='link.update', link_id=lid, end=0,
            description='The tower stairs')
    renamed = payload(got(s_p2, 'the new description', is_link('link.updated', lid))).get('link') or {}
    expect('its new description', [e['description'] for e in renamed.get('ends', [])], ['The tower stairs'])
    command(dm, 200, 'renames the tower\'s end', scene_id=tid, type='link.update', link_id=lid, end=1,
            description='Back down')
    not_got(s_p2, 'the far end\'s new description', is_link('link.updated', lid))

    print('scene links: both ends on one scene')
    command(dm, 200, 'makes a trapdoor on the village', scene_id=vid, type='link.add', x=4, y=4, description='Trapdoor',
            far_scene_id=vid, far_description='Out of the trapdoor')
    door = (payload(got(s_dm, 'the trapdoor', added('Trapdoor'))).get('link') or {}).get('id')
    command(dm, 409, 'puts its far end on the stairs\' tile', scene_id=vid, type='link.update', link_id=door, end=1, x=1, y=1)
    command(dm, 200, 'puts its far end across the square', scene_id=vid, type='link.update', link_id=door, end=1, x=6, y=6)
    both = payload(got(s_p2, 'the trapdoor, both ends', is_link('link.added', door))).get('link') or {}
    expect('both ends, as both are on their scene', [(e['x'], e['y']) for e in both.get('ends', [])], [(4, 4), (6, 6)])
    command(dm, 200, 'moves the trapdoor', scene_id=vid, type='link.update', link_id=door, end=0, x=5, y=4)
    got(s_p2, 'it moved', is_link('link.updated', door))

    print('scene links: resizing, the trash, restoring')
    status(dm, 'PATCH', f'/vtt/scenes/{tid}', 409, 'shrinks the tower past the stairs\' end', {'width_cells': 2})
    status(dm, 'PATCH', f'/vtt/scenes/{tid}', 200, 'shrinks it short of it', {'width_cells': 3})
    status(dm, 'DELETE', f'/vtt/scenes/{tid}', 200, 'trashes the tower (and the cellar)')
    got(s_p2, 'the stairs going with the tower', is_link('link.removed', lid))
    got(s_dm, 'the stairs going', is_link('link.removed', lid))
    expect('the village keeps only the trapdoor', [l['id'] for l in links(p2)], [door])
    command(dm, 404, 'renames the stairs while the tower is in the trash', scene_id=vid, type='link.update', link_id=lid,
            end=0, description='Gone')
    status(dm, 'POST', f'/vtt/scenes/{tid}/restore', 200, 'restores the tower')
    got(s_p2, 'the stairs back', is_link('link.added', lid))
    expect('the village has both again', sorted(l['id'] for l in links(p2)), sorted([lid, door]))

    print('scene links: copy scene')
    command(dm, 200, 'links the tower to its cellar', scene_id=tid, type='link.add', x=0, y=0, description='Down',
            far_scene_id=cid, far_description='Up')
    hatch = (payload(got(s_dm, 'the hatch', added('Down'))).get('link') or {}).get('id')
    command(dm, 200, 'finishes it in the cellar', scene_id=cid, type='link.update', link_id=hatch, end=1, x=0, y=0)
    copied = status(dm, 'POST', f'/vtt/scenes/{tid}/copy', 200, 'copies the tower with its cellar',
                    {'name': 'Links check: Tower (copy)', 'with_children': True})
    scenes = (copied or {}).get('scenes', [])
    tower_copy, cellar_copy = (scenes + [{}, {}])[0].get('id'), (scenes + [{}, {}])[1].get('id')
    inside = links(dm, tower_copy)
    expect('the copy has the hatch to the cellar\'s copy, not the stairs to the village',
           [sorted((e['scene_id'], e['x'], e['y'], e['description']) for e in l['ends']) for l in inside],
           [sorted([(tower_copy, 0, 0, 'Down'), (cellar_copy, 0, 0, 'Up')])])
    expect('a new link', [l['id'] != hatch for l in inside], [True])
    plain = status(dm, 'POST', f'/vtt/scenes/{tid}/copy', 200, 'copies it again without links',
                   {'name': 'Links check: Tower (bare)', 'with_children': True, 'links': False})
    bare = ((plain or {}).get('scenes') or [{}])[0].get('id')
    expect('no links', links(dm, bare), [])

    print('scene links: removing them')
    command(p2, 403, 'removes the trapdoor', scene_id=vid, type='link.remove', link_id=door)
    command(dm, 404, 'removes the hatch from the village', scene_id=vid, type='link.remove', link_id=hatch)
    for name, link_id in (('stairs', lid), ('trapdoor', door)):
        command(dm, 200, f'removes the {name}', scene_id=vid, type='link.remove', link_id=link_id)
        got(s_p2, f'the {name} going', is_link('link.removed', link_id))
    expect('the village has none', links(p2), [])
    for scene in ((copied or {}).get('scenes') or [])[:1] + ((plain or {}).get('scenes') or [])[:1] + [tower]:
        status(dm, 'DELETE', f'/vtt/scenes/{scene["id"]}', 200, f'trashes {scene["name"]}')
