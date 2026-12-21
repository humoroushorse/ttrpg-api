"""The dice panel, audiences and play settings (docs/vtt/lld-dnd.md, "Dice"), for table_check.py: a roll needs no
scene and goes to its audience (everyone, the roller and the DMs, or the roller alone), in the stream and the state;
the expression's limits; the table keeping its last 50; a measure shown to the DMs only, and one narrowed to them
taken off the players' maps; the campaign's play.dice, and initiative.roll's rolled only with players. Run with dm,
p2 and p1 on scene_id; it ends the fight it starts.
"""
from checklib import expect, got, not_got, status, typed


def check_dice(ctx, dm, p2, p1, s_dm, s_p2, s_p1, members, command):
    """dm and p1 on pod A, p2 on pod B; members: user name to id"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']
    p2_id, p1_id = members['ttrpg_user2'], members['ttrpg_user']

    def roll(user, want, label, **body):
        return status(user, 'POST', f'{vtt}/commands', want, label, {'type': 'dice.roll', **body})

    def payload(event):
        return ((event or {}).get('data') or {}).get('payload') or {}

    def rolls(user):
        return user.call('GET', f'{vtt}/state')[1].get('dice_rolls', [])

    print('dice: the panel')
    roll(p2, 200, 'rolls 1d8 3d10 4 for everyone, with no scene', expression='1d8 3d10 4')
    seen = got(s_p1, 'the roll (from pod B)', typed('dice.rolled'))
    r = payload(seen)
    terms = r.get('terms') or []
    dice_total = sum(sum(t.get('rolls') or []) for t in terms) + 4
    expect('tidied, each die rolled, the total adding up, for everyone',
           (r.get('expression'), [len(t.get('rolls') or []) for t in terms], r.get('total') == dice_total,
            r.get('audience'), ((seen or {}).get('data') or {}).get('scene_id')),
           ('1d8 + 3d10 + 4', [1, 3, 0], True, 'everyone', None))
    expect('each die within its sides', all(1 <= n <= t['sides'] for t in terms if t.get('sides') for n in t['rolls']), True)
    got(s_dm, 'the DM sees it', typed('dice.rolled'))
    got(s_p2, 'the roller sees it', typed('dice.rolled'))
    roll(p2, 200, 'rolls d20+5 with advantage for the DMs', expression='d20+5', mode='advantage', audience='dms')
    secret = payload(got(s_dm, 'the DM gets the roll for the DMs', typed('dice.rolled')))
    d20 = (secret.get('terms') or [{}])[0]
    kept = d20.get('kept')
    expect('two d20s, the higher kept', (len(d20.get('rolls') or []), kept in (0, 1),
                                         kept is not None and d20['rolls'][kept] == max(d20['rolls']),
                                         secret.get('total') == (d20['rolls'][kept] + 5 if kept is not None else None)),
           (2, True, True, True))
    got(s_p2, 'and its roller', typed('dice.rolled'))
    not_got(s_p1, 'the other player doesn\'t', typed('dice.rolled'))
    roll(p1, 200, 'rolls 2d6 for themselves only', expression='2d6', audience='self')
    got(s_p1, 'their own roll', typed('dice.rolled'))
    not_got(s_dm, 'the DM doesn\'t see it', typed('dice.rolled'))
    not_got(s_p2, 'nor the other player', typed('dice.rolled'))
    expect('each one\'s state has what they may see, newest first',
           ([x['audience'] for x in rolls(p1)[:2]], [x['audience'] for x in rolls(dm)[:2]],
            [x['audience'] for x in rolls(p2)[:2]]),
           (['self', 'everyone'], ['dms', 'everyone'], ['dms', 'everyone']))
    for bad, label in [('', 'nothing'), ('4', 'no dice'), ('1d6 * 2', 'a times'), ('101d6', '101 dice'),
                       ('1d101', 'a d101'), ('1d1', 'a d1'), ('1d6 + 1001', 'a number past 1000'),
                       ('1d2 ' * 11, 'eleven terms')]:
        roll(p2, 422, f'rolls {label}', expression=bad)
    roll(p2, 422, 'rolls 2d20 with advantage', expression='2d20', mode='advantage')
    roll(p2, 422, 'rolls for nobody', expression='1d6', audience='nobody')
    roll(p2, 422, 'rolls with a made-up mode', expression='1d20', mode='lucky')
    # quietly: 50 checks of the same thing would bury the rest
    for _ in range(50):
        p1.call('POST', f'{vtt}/commands', {'type': 'dice.roll', 'expression': '1d4', 'audience': 'self'})
    expect('the table keeps its last 50', (len(rolls(p1)), all(x['expression'] == '1d4' for x in rolls(p1))), (50, True))
    expect('the others\' rolls went with them', [x['audience'] for x in rolls(dm)], [])

    print('dice: measures for the DMs')
    ruler = {'kind': 'ruler', 'from': {'x': 1.5, 'y': 1.5}, 'to': {'x': 4.5, 'y': 5.5}}

    def measures(user):
        return {m['user_id']: m for m in user.call('GET', f'{vtt}/state')[1].get('measures', [])}
    command(p2, 200, 'shows a ruler to the DMs', scene_id=sid, type='measure.show', measure=ruler, audience='dms')
    shown = payload(got(s_dm, 'the DM gets it', typed('measure.shown', user_id=p2_id)))
    expect('marked for the DMs', shown.get('audience'), 'dms')
    not_got(s_p1, 'the other player doesn\'t', typed('measure.shown', user_id=p2_id))
    expect('in the DM\'s state and its owner\'s, not the other player\'s',
           (p2_id in measures(dm), p2_id in measures(p2), p2_id in measures(p1)), (True, True, False))
    command(p2, 200, 'shows it to everyone', scene_id=sid, type='measure.show', measure=ruler)
    got(s_p1, 'now the other player sees it', typed('measure.shown', user_id=p2_id))
    command(p2, 200, 'narrows it to the DMs again', scene_id=sid, type='measure.show', measure=ruler, audience='dms')
    got(s_p1, 'it leaves the other player\'s map', typed('measure.cleared', user_id=p2_id))
    command(p2, 200, 'drags one for the DMs', scene_id=sid, type='measure.drag', measure=ruler, audience='dms')
    got(s_dm, 'the DM sees the drag', typed('measure.dragged', user_id=p2_id))
    not_got(s_p1, 'the other player doesn\'t', typed('measure.dragged', user_id=p2_id))
    command(p2, 200, 'ends the drag', scene_id=sid, type='measure.drag', measure=None, audience='dms')
    command(p2, 422, 'shows one to itself only (that stays in the browser)', scene_id=sid, type='measure.show',
            measure=ruler, audience='self')
    command(p2, 200, 'clears it', scene_id=sid, type='measure.clear')

    print('dice: play settings')
    expect('the app rolls, to begin with', dm.call('GET', f'{vtt}/state')[1].get('play', {}).get('dice'), 'app')
    goblin = command(dm, 200, 'places a goblin', scene_id=sid, type='token.add', kind='marker', name='Dice check: Goblin',
                     disposition='hostile', x=22, y=22)['token']
    command(dm, 200, 'starts a fight with it', scene_id=sid, type='encounter.start', token_ids=[goblin['id']],
            roll_markers=False)
    fight = dm.call('GET', f'{vtt}/state?scene={sid}')[1].get('encounter') or {}
    combatant = next((c for c in fight.get('combatants', []) if c['token_id'] == goblin['id']), {})
    command(dm, 422, 'enters a roll while the app rolls', scene_id=sid, type='initiative.roll',
            combatant_ids=[combatant.get('id')], rolled=[17])
    status(p2, 'PATCH', f'/campaigns/{cid}', 403, 'lets players roll their own', {'settings': {'play': {'dice': 'players'}}})
    status(dm, 'PATCH', f'/campaigns/{cid}', 422, 'sets dice to something else', {'settings': {'play': {'dice': 'dice'}}})
    status(dm, 'PATCH', f'/campaigns/{cid}', 422, 'sets a made-up play setting', {'settings': {'play': {'luck': 1}}})
    campaign = status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'lets players roll their own',
                      {'settings': {'play': {'dice': 'players'}}})
    expect('the campaign says so', (((campaign or {}).get('settings') or {}).get('play') or {}).get('dice'), 'players')
    updated = got(s_p1, 'open tables hear it', typed('play.updated'))
    expect('with the new settings', (payload(updated).get('play') or {}).get('dice'), 'players')
    status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'renames it, settings left alone', {'name': campaign.get('name')})
    not_got(s_p1, 'no play.updated for a rename', typed('play.updated'))
    expect('the state says so', p1.call('GET', f'{vtt}/state')[1].get('play', {}).get('dice'), 'players')

    def initiative():
        rows = (dm.call('GET', f'{vtt}/state?scene={sid}')[1].get('encounter') or {}).get('combatants', [])
        row = next((c for c in rows if c['id'] == combatant.get('id')), {})
        return row.get('initiative'), row.get('roll')
    command(dm, 200, 'enters a 17', scene_id=sid, type='initiative.roll', combatant_ids=[combatant.get('id')], rolled=[17])
    expect('17 it is', initiative(), (17, 17))
    command(dm, 200, 'enters 3 and 15 with advantage', scene_id=sid, type='initiative.roll',
            combatant_ids=[combatant.get('id')], mode='advantage', rolled=[3, 15])
    expect('the higher counts', initiative(), (15, 15))
    command(dm, 422, 'enters one d20 with advantage', scene_id=sid, type='initiative.roll',
            combatant_ids=[combatant.get('id')], mode='advantage', rolled=[12])
    command(dm, 422, 'enters a 21', scene_id=sid, type='initiative.roll', combatant_ids=[combatant.get('id')], rolled=[21])
    command(dm, 200, 'lets the app roll', scene_id=sid, type='initiative.roll', combatant_ids=[combatant.get('id')])
    expect('rolled, 1 to 20', 1 <= (initiative()[1] or 0) <= 20, True)
    command(dm, 200, 'ends the fight', scene_id=sid, type='encounter.end')
    command(dm, 200, 'takes the goblin away', scene_id=sid, type='token.remove', token_id=goblin['id'])
    status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'lets the app roll again', {'settings': {'play': {'dice': 'app'}}})
    got(s_p1, 'tables hear that too', typed('play.updated'))
