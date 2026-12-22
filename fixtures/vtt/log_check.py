"""The campaign log (docs/vtt/lld-dnd.md, "Campaign log"), for table_check.py: messages and whispers, who each reaches
on the campaign's stream (across pods) and in the log's pages, who speaks as what, a message sent again written once,
editing and deleting (the sender's; a DM's delete), paging and kinds, a DM's clears, the rate limit, and each member's
roll_share. Run with dm and p1 on pod A and p2 on pod B; it clears the log it wrote.
"""

import time
import uuid

from checklib import Stream, expect, got, not_got, status


def logged(t, **want):
    """a log event of type t whose entry (or the event itself, for entry_id) has want"""
    def match(e):
        if e.get('event') != t:
            return False
        data = e.get('data') or {}
        fields = data.get('entry') or data
        return all(fields.get(k) == v for k, v in want.items())
    return match


def check_log(ctx, dm, p2, p1, out, members):
    """dm and p1 on pod A, p2 and out (not in the campaign) on pod B"""
    cid, ezmerelda = ctx['campaign_id'], ctx['ezmerelda']
    log = f'/campaigns/{cid}/log'
    p1_id, p2_id = members['ttrpg_user'], members['ttrpg_user2']
    feeds = {u.name: Stream(u, cid, path=f'/campaigns/{cid}/events') for u in (dm, p2, p1)}
    f_dm, f_p2, f_p1 = feeds['ttrpg_dm'], feeds['ttrpg_user2'], feeds['ttrpg_user']

    def page(user, query=''):
        return user.call('GET', f'{log}{query}')[1] or {}

    def ids(user, query=''):
        return [e['id'] for e in page(user, query).get('entries', [])]

    print('log: settings')
    expect('roll_share starts as everyone', p2.call('GET', f'{log}/settings')[1], {'roll_share': 'everyone'})
    status(p2, 'PUT', f'{log}/settings', 200, 'shares rolls with the DMs only', {'roll_share': 'dms'})
    expect('and it stays', p2.call('GET', f'{log}/settings')[1], {'roll_share': 'dms'})
    expect('one member\'s choice isn\'t another\'s', p1.call('GET', f'{log}/settings')[1], {'roll_share': 'everyone'})
    status(p2, 'PUT', f'{log}/settings', 422, 'shares rolls with nobody', {'roll_share': 'nobody'})
    status(p2, 'PUT', f'{log}/settings', 200, 'shares with everyone again', {'roll_share': 'everyone'})
    status(out, 'GET', f'{log}/settings', 404, 'reads the settings (not in the campaign)')

    print('log: messages')
    op = str(uuid.uuid4())
    hello = status(p2, 'POST', log, 200, 'says hello', {'body': '  Hello, table  '}, {'Op-Id': op})
    expect('everyone\'s, trimmed, spoken as their one character',
           (hello.get('kind'), hello.get('audience'), hello.get('body'), hello.get('speaker'), hello.get('character_id'),
            hello.get('user_id'), hello.get('edited_at'), hello.get('recipients')),
           ('chat', 'all', 'Hello, table', 'Table check: Ezmerelda', ezmerelda, p2_id, None, []))
    again = status(p2, 'POST', log, 200, 'sends it again with the same Op-Id', {'body': 'Hello, table'}, {'Op-Id': op})
    expect('written once', again.get('id'), hello.get('id'))
    seen = got(f_p1, 'the message, from the other pod', logged('log.added', id=hello.get('id')))
    expect('without its audience', 'for' in ((seen or {}).get('data') or {}), False)
    got(f_dm, 'the message', logged('log.added', id=hello.get('id')))
    got(f_p2, 'their own message', logged('log.added', id=hello.get('id')))
    not_got(f_p1, 'it twice', logged('log.added', id=hello.get('id')))
    dm_says = status(dm, 'POST', log, 200, 'says something', {'body': 'Roll for it.'})
    expect('a DM speaks under their own name', (dm_says.get('speaker'), dm_says.get('character_id')), ('ttrpg_dm', None))
    for body, label in [({'body': '   '}, 'an empty message'), ({'body': 'x' * 2001}, '2,001 characters'),
                        ({'body': 'hi', 'loud': True}, 'a field the API doesn\'t have'),
                        ({'body': 'hi', 'recipients': [p2_id]}, 'a whisper to themselves only'),
                        ({'body': 'hi', 'recipients': [str(uuid.uuid4())]}, 'a whisper to someone not in the campaign')]:
        status(p2, 'POST', log, 422, f'sends {label}', body)
    status(p2, 'POST', log, 200, 'sends 2,000 characters', {'body': 'y' * 2000})
    spoken = status(p2, 'POST', log, 200, 'speaks as their character', {'body': 'Onward', 'character_id': ezmerelda})
    expect('as it', (spoken.get('speaker'), spoken.get('character_id')), ('Table check: Ezmerelda', ezmerelda))
    status(p2, 'POST', log, 422, 'speaks as a character that isn\'t theirs',
           {'body': 'Onward', 'character_id': ctx['ismark']})
    status(p2, 'POST', log, 422, 'speaks as a character that doesn\'t exist',
           {'body': 'Onward', 'character_id': str(uuid.uuid4())})
    status(out, 'POST', log, 404, 'says something (not in the campaign)', {'body': 'hi'})
    status(out, 'GET', log, 404, 'reads the log (not in the campaign)')

    print('log: whispers')
    secret = status(p2, 'POST', log, 200, 'whispers to p1', {'body': 'Psst', 'recipients': [p1_id, p1_id, p2_id]})
    expect('to p1 alone (once, not the sender)', (secret.get('audience'), secret.get('recipients')), ('users', [p1_id]))
    got(f_p1, 'the whisper', logged('log.added', id=secret.get('id')))
    got(f_p2, 'their own whisper', logged('log.added', id=secret.get('id')))
    not_got(f_dm, 'a whisper they weren\'t sent', logged('log.added', id=secret.get('id')))
    expect('in the sender\'s and the recipient\'s pages, not the DM\'s',
           (secret['id'] in ids(p2), secret['id'] in ids(p1), secret['id'] in ids(dm)), (True, True, False))
    to_dm = status(p1, 'POST', log, 200, 'whispers to the DM', {'body': 'I pocket it', 'recipients': [members['ttrpg_dm']]})
    got(f_dm, 'the whisper to them', logged('log.added', id=to_dm.get('id')))
    not_got(f_p2, 'a whisper to the DM', logged('log.added', id=to_dm.get('id')))

    print('log: editing and deleting')
    status(p1, 'PATCH', f'{log}/{hello["id"]}', 403, 'edits someone else\'s message', {'body': 'mine now'})
    status(dm, 'PATCH', f'{log}/{hello["id"]}', 403, 'edits a player\'s message (a DM)', {'body': 'mine now'})
    status(dm, 'PATCH', f'{log}/{secret["id"]}', 404, 'edits a whisper they can\'t see', {'body': 'mine now'})
    status(p2, 'PATCH', f'{log}/{hello["id"]}', 422, 'empties their message', {'body': ''})
    edited = status(p2, 'PATCH', f'{log}/{hello["id"]}', 200, 'edits their message', {'body': 'Hello, everyone'})
    expect('the new text, marked edited', (edited.get('body'), edited.get('edited_at') is not None), ('Hello, everyone', True))
    got(f_p1, 'the edit, from the other pod', logged('log.updated', id=hello['id'], body='Hello, everyone'))
    status(p1, 'DELETE', f'{log}/{hello["id"]}', 403, 'deletes someone else\'s message')
    status(p1, 'DELETE', f'{log}/{secret["id"]}', 403, 'deletes a whisper they were sent')
    status(dm, 'DELETE', f'{log}/{secret["id"]}', 404, 'deletes a whisper they can\'t see (a DM)')
    status(dm, 'DELETE', f'{log}/{hello["id"]}', 204, 'deletes a player\'s message (a DM)')
    gone = got(f_p2, 'that it\'s gone, from the other pod', logged('log.removed', entry_id=hello['id']))
    expect('by its id only', 'entry' in ((gone or {}).get('data') or {}), False)
    expect('gone from the log', hello['id'] in ids(p1), False)
    status(p2, 'DELETE', f'{log}/{secret["id"]}', 204, 'deletes their whisper')
    got(f_p1, 'that the whisper is gone', logged('log.removed', entry_id=secret['id']))
    not_got(f_dm, 'that a whisper they never saw is gone', logged('log.removed', entry_id=secret['id']))
    status(p2, 'DELETE', f'{log}/{secret["id"]}', 404, 'deletes it again')

    print('log: pages and kinds')
    first = page(dm, '?limit=1')
    expect('a page of one, newest first, with more', (len(first.get('entries', [])), first.get('more')), (1, True))
    older = ids(dm, f'?limit=1&before={first["entries"][0]["id"]}')
    expect('the next page is older', len(older) == 1 and older[0] < first['entries'][0]['id'], True)
    expect('after the newest: nothing', ids(dm, f'?after={first["entries"][0]["id"]}'), [])
    expect('only rolls: none yet', ids(dm, '?kinds=rolls'), [])
    expect('only chat, asked twice: the same', ids(dm, '?kinds=chat,chat'), ids(dm, '?kinds=chat'))
    status(dm, 'GET', f'{log}?kinds=gossip', 422, 'asks for a kind that isn\'t one')
    status(dm, 'GET', f'{log}?limit=101', 422, 'asks for 101 a page')

    print('log: the rate limit')
    for n in range(10):
        p1.call('POST', log, {'body': f'spam {n}'})
    status(p1, 'POST', log, 429, 'sends an 11th message in 10 seconds', {'body': 'spam 10'})
    status(p2, 'POST', log, 200, 'someone else still can', {'body': 'Calm down'})

    print('log: clearing')
    status(p1, 'POST', f'{log}/clear', 403, 'clears the log (a player)', {})
    status(dm, 'POST', f'{log}/clear', 422, 'clears a kind that isn\'t one', {'kinds': ['gossip']})
    status(dm, 'POST', f'{log}/clear', 422, 'clears entries older than 0 days', {'older_than_days': 0})
    expect('older than a week: nothing yet', status(dm, 'POST', f'{log}/clear', 200, 'clears what\'s older than a week',
                                                   {'older_than_days': 7}), {'removed': 0})
    cleared = status(dm, 'POST', f'{log}/clear', 200, 'clears the chat, whispers included', {'kinds': ['chat']})
    expect('every message went', (cleared.get('removed', 0) > 0, ids(p1, '?kinds=chat'), ids(dm, '?kinds=chat')),
           (True, [], []))
    got(f_p2, 'that the log was cleared, from the other pod', logged('log.cleared'))
    got(f_p1, 'that the log was cleared', logged('log.cleared'))
    for feed in feeds.values():
        feed.close()


def drain(*streams):
    """Forget what the streams were sent so far, so the checks after match only what comes next."""
    for stream in streams:
        stream.next(lambda e: False, timeout=0.5)
        stream.pending.clear()


def check_play_log(ctx, dm, p2, p1, s_dm, s_p2, s_p1, command):
    """What happens at the table, in the log and on the table's stream: dice panel rolls and whispers to their
    audiences, the clock and rests, and a fight: a marker's initiative to the DMs, the fight's entries gone when it
    ends, and its summary. Run with dm and p1 on pod A and p2 on pod B, on scene_id, after check_items."""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']
    ezmerelda, p1_id = ctx['ezmerelda'], ctx['p1_id']
    log = f'/campaigns/{cid}/log'

    def entry(e):
        return ((e or {}).get('data') or {}).get('entry') or {}

    def ids(user, query=''):
        return [e['id'] for e in (user.call('GET', f'{log}{query}')[1] or {}).get('entries', [])]

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=sid, **body)

    print('log: at the table')
    # the dice checks just rolled for this player: let the rate limit's 10 seconds pass
    time.sleep(10)
    drain(s_dm, s_p2, s_p1)
    play(p2, 200, 'rolls 1d6 for everyone', type='dice.roll', expression='1d6')
    rolled = entry(got(s_p1, 'the roll in the log, on the table\'s stream, from the other pod',
                       logged('log.added', kind='rolls')))
    expect('a dice panel roll, by its roller, outside a fight',
           ((rolled.get('payload') or {}).get('source'), rolled.get('speaker'), rolled.get('encounter_id')),
           ('dice', 'Table check: Ezmerelda', None))
    play(p2, 200, 'rolls 1d6 for themselves', type='dice.roll', expression='1d6', audience='self')
    mine = entry(got(s_p2, 'their own roll', logged('log.added', kind='rolls', audience='self')))
    not_got(s_dm, 'a roll only its roller sees', logged('log.added', id=mine.get('id')))
    secret = status(p2, 'POST', log, 200, 'whispers to p1', {'body': 'Behind you', 'recipients': [p1_id]})
    got(s_p1, 'the whisper, on the table\'s stream', logged('log.added', id=secret['id']))
    not_got(s_dm, 'a whisper they weren\'t sent, on the table\'s stream', logged('log.added', id=secret['id']))
    play(dm, 200, 'moves the clock to the next part of the day', type='clock.next')
    moved = entry(got(s_p1, 'the clock in the log', logged('log.added', kind='rest_time')))
    expect('said as the DM moving it', ((moved.get('body') or '').startswith('moved the clock to day'),
                                        moved.get('speaker')), (True, 'ttrpg_dm'))
    drain(s_dm)
    play(p2, 200, 'takes a short rest', type='rest', rest='short', character_ids=[ezmerelda])
    rest = entry(got(s_dm, 'the rest in the log', logged('log.added', kind='rest_time')))
    expect('who rested', rest.get('body'), 'Table check: Ezmerelda took a short rest')

    print('log: a fight')
    bandit = play(dm, 200, 'places a bandit', type='token.add', kind='marker', name='Log check: Bandit',
                  disposition='hostile', x=23, y=23)['token']
    drain(s_dm, s_p1)
    play(dm, 200, 'starts a fight, rolling for markers', type='encounter.start', token_ids=[bandit['id']],
         roll_markers=True)
    initiative = entry(got(s_dm, 'the bandit\'s initiative', logged('log.added', kind='rolls', audience='dms')))
    expect('in the fight, to the DMs', (initiative.get('encounter_id') is not None, initiative.get('audience')),
           (True, 'dms'))
    expect('under its name', initiative.get('speaker', '').startswith('Log check: Bandit'), True)
    not_got(s_p1, 'a marker\'s initiative', logged('log.added', kind='rolls'))
    play(p2, 200, 'rolls during the fight', type='dice.roll', expression='1d8')
    in_fight = entry(got(s_p1, 'the roll', logged('log.added', kind='rolls', audience='all')))
    expect('a combat entry', in_fight.get('encounter_id'), initiative.get('encounter_id'))
    expect('outside the fight\'s entries when asked', in_fight['id'] in ids(p1, '?campaign_only=true'), False)
    seq = (dm.call('GET', f'{vtt}/state?scene={sid}')[1].get('encounter') or {}).get('turn_seq')
    play(dm, 200, 'starts the first round', type='turn.next', **{'from': seq})
    drain(s_p1)
    play(dm, 200, 'ends the fight', type='encounter.end')
    got(s_p1, 'that the log lost entries', logged('log.cleared'))
    summary = entry(got(s_p1, 'the fight\'s summary', logged('log.added', kind='combat')))
    expect('rounds and game time, as a campaign entry',
           (summary.get('body'), summary.get('encounter_id'), (summary.get('payload') or {}).get('summary')),
           ('Combat ended after 1 round (6 seconds of game time).', None, 'combat'))
    expect('the fight\'s entries went', (in_fight['id'] in ids(p1), initiative['id'] in ids(dm)), (False, False))
    expect('the roll before it stays', rolled['id'] in ids(p1), True)
    play(dm, 200, 'takes the bandit away', type='token.remove', token_id=bandit['id'])
    status(dm, 'POST', f'{log}/clear', 200, 'clears the log', {})
