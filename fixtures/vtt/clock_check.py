"""The campaign's clock (docs/vtt/lld-dnd.md, "Clock"), for table_check.py: where a clock never set is; only DMs move
it, with no scene; clock.set and clock.next, and the dawns, dusks and midnights each change went past, once each; a
DM's rest moving an exact clock on and a player's not; the campaign's own parts of the day, checked, and the clock
following their names. Run with dm, p2 (who plays ezmerelda) and p1; it puts the parts back.
"""
from checklib import expect, got, not_got, status, typed


def check_clock(ctx, dm, p2, p1, s_dm, s_p2, s_p1, command):
    """dm and p1 on pod A, p2 on pod B"""
    vtt, cid, ezmerelda, sid = ctx['vtt'], ctx['campaign_id'], ctx['ezmerelda'], ctx['scene_id']

    def clock_command(user, want, label, **body):
        return status(user, 'POST', f'{vtt}/commands', want, label, body)

    def changed(label):
        """the change, off every stream: the DM's payload, the players' from the other pod and this one"""
        out = ((got(s_dm, label, typed('clock.changed')) or {}).get('data') or {}).get('payload') or {}
        got(s_p2, label, typed('clock.changed'))
        got(s_p1, label, typed('clock.changed'))
        return out

    def clock(user=p1):
        return user.call('GET', f'{vtt}/state')[1].get('clock')

    print('clock')
    expect('a clock never set: day 1, morning, no exact time', clock(),
           {'day': 1, 'minute': 420, 'exact': False, 'part': 'Morning'})
    expect('the default parts, Twilight among them',
           [p['name'] for p in p1.call('GET', f'{vtt}/state')[1]['play']['day_parts']],
           ['Midnight', 'Dawn', 'Morning', 'Midday', 'Afternoon', 'Dusk', 'Twilight', 'Evening', 'Night'])
    clock_command(p2, 403, 'moves the clock on', type='clock.next')
    clock_command(dm, 200, 'moves it on, with no scene', type='clock.next')
    moved = changed('the change')
    expect('to midday, nothing passed', (moved.get('clock'), moved.get('passed')),
           ({'day': 1, 'minute': 660, 'exact': False, 'part': 'Midday'}, []))
    clock_command(dm, 200, 'sets 18:30 exactly', type='clock.set', minute=18 * 60 + 30, exact=True)
    moved = changed('the change')
    expect('Twilight, past dusk', ((moved.get('clock') or {}).get('part'), moved.get('passed')),
           ('Twilight', [{'kind': 'dusk', 'day': 1}]))
    clock_command(dm, 422, 'sets 18:20', type='clock.set', minute=18 * 60 + 20)
    clock_command(dm, 422, 'sets day 0', type='clock.set', day=0)
    clock_command(dm, 200, 'sets the same again', type='clock.set', minute=18 * 60 + 30, exact=True)
    not_got(s_p1, 'no change, no news', typed('clock.changed'))
    command(p2, 200, 'rests Ezmerelda long, alone', scene_id=sid, type='rest', rest='long', character_ids=[ezmerelda])
    expect('a player\'s rest leaves the clock', clock()['minute'], 18 * 60 + 30)
    command(dm, 200, 'rests the party long', scene_id=sid, type='rest', rest='long', character_ids=[ezmerelda])
    moved = changed('the change')
    expect('8 hours on: 02:30 the next day, past midnight', (moved.get('clock'), moved.get('passed')),
           ({'day': 2, 'minute': 150, 'exact': True, 'part': 'Midnight'}, [{'kind': 'midnight', 'day': 2}]))
    clock_command(dm, 200, 'jumps to day 6 at Dawn', type='clock.set', day=6, minute=300, exact=False)
    moved = changed('the change')
    expect('each passed once, the latest', sorted((p['kind'], p['day']) for p in moved.get('passed') or []),
           [('dawn', 6), ('dusk', 5), ('midnight', 6)])
    command(dm, 200, 'rests the party short', scene_id=sid, type='rest', rest='short', character_ids=[ezmerelda])
    not_got(s_p1, 'a clock with no exact time stays put', typed('clock.changed'))
    clock_command(dm, 200, 'goes back to day 1', type='clock.set', day=1)
    expect('going back passes nothing', changed('the change').get('passed'), [])

    print('clock: the campaign\'s parts of the day')
    parts = [{'name': 'Small hours', 'start': 0}, {'name': 'Sunrise', 'start': 360, 'role': 'dawn'},
             {'name': 'Day', 'start': 480}, {'name': 'Gloaming', 'start': 1200, 'role': 'dusk'}]
    for bad, label in [([{**parts[0], 'start': 10}], 'a start off the quarter hour'),
                       (parts + [{'name': 'Dawn too', 'start': 420, 'role': 'dawn'}], 'two dawns'),
                       (parts + [{'name': 'Day', 'start': 600}], 'a name twice'),
                       (parts + [{'name': 'Again', 'start': 0}], 'a start twice'),
                       ([], 'no parts'),
                       ([{'name': '', 'start': 0}], 'a part with no name')]:
        status(dm, 'PATCH', f'/campaigns/{cid}', 422, f'sets parts with {label}', {'settings': {'play': {'day_parts': bad}}})
    status(p2, 'PATCH', f'/campaigns/{cid}', 403, 'sets the parts', {'settings': {'play': {'day_parts': parts}}})
    shuffled = [parts[2], parts[0], parts[3], parts[1]]
    campaign = status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'names its own parts, out of order',
                      {'settings': {'play': {'day_parts': shuffled}}})
    expect('kept sorted by start, dice left alone',
           ([p['name'] for p in (((campaign or {}).get('settings') or {}).get('play') or {}).get('day_parts', [])],
            (((campaign or {}).get('settings') or {}).get('play') or {}).get('dice')),
           (['Small hours', 'Sunrise', 'Day', 'Gloaming'], 'app'))
    got(s_p1, 'tables hear it', typed('play.updated'))
    expect('the clock goes by the new names (05:00 is still the small hours)', clock()['part'], 'Small hours')
    clock_command(dm, 200, 'moves it on', type='clock.next')
    expect('to Sunrise', (changed('the change').get('clock') or {}).get('part'), 'Sunrise')
    clock_command(dm, 200, 'sets evening exactly', type='clock.set', minute=21 * 60, exact=True)
    expect('past the new dusk', changed('the change').get('passed'), [{'kind': 'dusk', 'day': 1}])
    status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'goes back to the default parts', {'settings': {'play': {'day_parts': None}}})
    got(s_p1, 'tables hear that too', typed('play.updated'))
    expect('by the default names again: 21:00 is Evening', clock()['part'], 'Evening')
