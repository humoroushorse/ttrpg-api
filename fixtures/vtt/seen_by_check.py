"""Who sees a token (docs/vtt/lld-dnd.md, "Who sees a token"), for table_check.py: `seen_by: players_of_it`,
a token never hidden from whoever plays it, and hidden tokens arriving and going as who plays a character
changes. Run on a scene all three are on, with nothing placed there yet; it removes what it places.
"""

from checklib import expect, got, not_got, status, typed


def check_seen_by(ctx, dm, p2, p1, s_dm, s_p2, s_p1, ezmerelda, ismark, members, command):
    """dm and p1 on pod A, p2 on pod B; p2 plays Ezmerelda, p1 plays Ismark"""
    vtt, sid = ctx['vtt'], ctx['scene_id']

    def on(user, scene=sid):
        return {t['id']: t for t in user.call('GET', f'{vtt}/state?scene={scene}')[1]['tokens']}

    print('who sees a token: only whoever plays it')
    familiar = command(dm, 200, 'places a familiar Ezmerelda controls', scene_id=sid, type='token.add', kind='marker',
                       name='Table check: familiar', controller_character_id=ezmerelda, x=4, y=4)['token']
    got(s_p2, 'the familiar', typed('token.added', id=familiar['id']))
    got(s_p1, 'the familiar', typed('token.added', id=familiar['id']))
    command(p2, 403, 'sets who sees the familiar', scene_id=sid, type='token.update', token_id=familiar['id'],
            seen_by='players_of_it')
    command(dm, 422, 'sets who sees it to someone made up', scene_id=sid, type='token.update', token_id=familiar['id'],
            seen_by='someone')
    command(dm, 200, 'shows it only to whoever plays it', scene_id=sid, type='token.update', token_id=familiar['id'],
            seen_by='players_of_it')
    got(s_p2, 'it still, saying who sees it', typed('token.updated', id=familiar['id'], seen_by='players_of_it'))
    got(s_p1, 'it gone', typed('token.removed', token_id=familiar['id']))
    expect('in the state of whoever plays it, not the other player\'s',
           (on(p2).get(familiar['id'], {}).get('seen_by'), familiar['id'] in on(p1)), ('players_of_it', False))

    command(p2, 200, 'moves the familiar (on pod B)', scene_id=sid, type='token.move', token_id=familiar['id'], x=5, y=4)
    got(s_dm, 'the move (on pod A)', typed('token.moved', token_id=familiar['id'], x=5))
    not_got(s_p1, 'the move (on pod A)', typed('token.moved', token_id=familiar['id']))

    print('who sees a token: who plays the character changes')
    status(p2, 'POST', f'/characters/{ezmerelda}/editors', 200, 'lets ttrpg_user edit Ezmerelda', {'username': 'ttrpg_user'})
    arrived = got(s_p1, 'the familiar, now theirs to play', typed('token.added', id=familiar['id'], can_move=True))
    expect('it arrives whole', ((arrived or {}).get('data') or {}).get('payload', {}).get('token', {}).get('name'),
           'Table check: familiar')
    status(p2, 'DELETE', f'/characters/{ezmerelda}/editors/{members["ttrpg_user"]}', 200, 'takes ttrpg_user off the editors')
    got(s_p1, 'it gone again', typed('token.removed', token_id=familiar['id']))

    print('who sees a token: never hidden from whoever plays it')
    whisper = command(dm, 200, 'hides a marker Ismark controls on the DM layer', scene_id=sid, type='token.add',
                      kind='marker', name='Table check: whisper', controller_character_id=ismark, layer='dm', x=8, y=8)['token']
    got(s_p1, 'their own hidden marker', typed('token.added', id=whisper['id'], name='Table check: whisper'))
    not_got(s_p2, 'someone else\'s hidden marker', typed('token.added', id=whisper['id']))

    command(dm, 200, 'shows the familiar to everyone again', scene_id=sid, type='token.update', token_id=familiar['id'],
            seen_by='everyone')
    got(s_p1, 'the familiar back', typed('token.added', id=familiar['id']))

    command(dm, 200, 'removes the familiar', scene_id=sid, type='token.remove', token_id=familiar['id'])
    command(dm, 200, 'removes the whisper', scene_id=sid, type='token.remove', token_id=whisper['id'])
    got(s_p1, 'the whisper gone', typed('token.removed', token_id=whisper['id']))
    not_got(s_p2, 'the whisper\'s removal', typed('token.removed', token_id=whisper['id']))
    expect('ttrpg_user2 never learned of the whisper', 'Table check: whisper' in s_p2.everything(), False)
