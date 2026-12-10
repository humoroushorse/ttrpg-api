"""Away tokens (docs/vtt/lld-dnd.md, "Away tokens"), for table_check.py's split party: a character's token is away
while none of its players is on its scene. Everyone sees it away; only DMs see where its players are.
"""

from checklib import expect, got, not_got, status


def away_change(token_id, away, **more):
    """A token.away event carrying this token's change (and, with away_in=..., exactly where)"""
    def match(e):
        if e.get('event') != 'token.away':
            return False
        for change in (e['data'] or {}).get('payload', {}).get('tokens', []):
            if change.get('token_id') == token_id and change.get('away') == away:
                return all(change.get(key) == value for key, value in more.items())
        return False
    return match


def away_of(user, vtt, token_id, scene=None):
    """(away, away_in) of a token in user's state of scene (their current one by default)"""
    query = f'?scene={scene}' if scene else ''
    token = {t['id']: t for t in user.call('GET', f'{vtt}/state{query}')[1]['tokens']}.get(token_id, {})
    return token.get('away', False), token.get('away_in')


def check_split(vtt, dm, p2, s_dm, s_p2, ismark_token, ezmerelda_token, crypt_id, tavern_id):
    """After ttrpg_user (Ismark's player) went to the crypt; ttrpg_user2 (Ezmerelda's) is still in the tavern"""
    print('away tokens: ttrpg_user is in the crypt')
    got(s_dm, 'Ismark away from the tavern, in the crypt', away_change(ismark_token, True, away_in=[crypt_id]))
    seen = got(s_p2, 'Ismark away', away_change(ismark_token, True))
    expect('a player isn\'t told where', 'away_in' in str(seen), False)
    expect('the DM\'s state: away, in the crypt', away_of(dm, vtt, ismark_token, tavern_id), (True, [crypt_id]))
    expect('the player\'s state: away, nowhere said', away_of(p2, vtt, ismark_token), (True, None))
    expect('Ezmerelda, whose player is here, isn\'t', away_of(p2, vtt, ezmerelda_token), (False, None))
    not_got(s_p2, 'a change for Ezmerelda', away_change(ezmerelda_token, True))


def check_together(vtt, dm, s_dm, ismark_token, ezmerelda_token, village_id, tavern_id):
    """After everyone went to the village: the tavern's character tokens are all away, in the village"""
    print('away tokens: everyone is in the village')
    # one event for the tavern, with both: a stream hands each event out once
    both = got(s_dm, 'Ezmerelda away from the tavern, in the village', away_change(ezmerelda_token, True, away_in=[village_id]))
    expect('and Ismark still away, now in the village, in the same event',
           away_change(ismark_token, True, away_in=[village_id])(both or {}), True)
    expect('the DM\'s state of the tavern', [away_of(dm, vtt, t, tavern_id) for t in (ismark_token, ezmerelda_token)],
           [(True, [village_id]), (True, [village_id])])


def check_editors(vtt, dm, p1, s_dm, ismark_token, ismark, p2_id):
    """During the split: Ismark's player (ttrpg_user) is in the crypt, ttrpg_user2 in the tavern with Ismark's token"""
    print('away tokens: an editor added or removed')
    status(p1, 'POST', f'/characters/{ismark}/editors', 200, 'lets ttrpg_user2 edit Ismark', {'username': 'ttrpg_user2'})
    got(s_dm, 'Ismark back: an editor is in the tavern', away_change(ismark_token, False))
    expect('the DM\'s state agrees', away_of(dm, vtt, ismark_token)[0], False)
    status(p1, 'DELETE', f'/characters/{ismark}/editors/{p2_id}', 200, 'takes ttrpg_user2 off again')
    got(s_dm, 'Ismark away again', away_change(ismark_token, True))
