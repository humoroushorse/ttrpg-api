"""The dice panel, audiences and play settings (docs/vtt/lld-dnd.md, "Dice"), for table_check.py: a roll needs no
scene and goes to its audience (everyone, the roller and the DMs, or the roller alone) as a campaign log entry, or as the
roller shares their rolls;
the expression's limits; the campaign log's rate limit and its entries; a measure shown to the DMs only, and one narrowed to them
taken off the players' maps; the campaign's play.dice, and initiative.roll's rolled only with players. Run with dm,
p2 and p1 on scene_id; it ends the fight it starts.
"""
from checklib import expect, got, not_got, status, typed
from log_check import drain, logged


def check_dice(ctx, dm, p2, p1, s_dm, s_p2, s_p1, members, command):
    """dm and p1 on pod A, p2 on pod B; members: user name to id"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']
    p2_id, p1_id = members['ttrpg_user2'], members['ttrpg_user']

    def roll(user, want, label, **body):
        return status(user, 'POST', f'{vtt}/commands', want, label, {'type': 'dice.roll', **body})

    def payload(event):
        return ((event or {}).get('data') or {}).get('payload') or {}

    def entry(event):
        return ((event or {}).get('data') or {}).get('entry') or {}

    def rolled(**want):
        return logged('log.added', kind='rolls', **want)

    def rolls(user):
        """the dice panel rolls in the user's log, newest first"""
        entries = user.call('GET', f'/campaigns/{cid}/log?kinds=rolls&limit=100')[1].get('entries', [])
        return [e for e in entries if (e.get('payload') or {}).get('source') == 'dice']

    print('dice: the panel')
    drain(s_dm, s_p2, s_p1)
    roll(p2, 200, 'rolls 1d8 3d10 4 for everyone, with no scene', expression='1d8 3d10 4')
    seen = entry(got(s_p1, 'the roll in the log (from pod B)', rolled()))
    r = seen.get('payload') or {}
    terms = r.get('terms') or []
    dice_total = sum(sum(t.get('rolls') or []) for t in terms) + 4
    dice_rolls = [t.get('rolls') or [] for t in terms]
    breakdown = (f'Manual roll: rolled 1d8 ({", ".join(map(str, dice_rolls[0]))}) + 3d10 '
                 f'({", ".join(map(str, dice_rolls[1]))}) + 4 = {r.get("total")}') if len(dice_rolls) == 3 else None
    expect('tidied, each die rolled, the total adding up, for everyone, outside a fight, each die in its text',
           (r.get('expression'), [len(t) for t in dice_rolls], r.get('total') == dice_total,
            seen.get('audience'), seen.get('encounter_id'), seen.get('body')),
           ('1d8 + 3d10 + 4', [1, 3, 0], True, 'all', None, breakdown))
    expect('each die within its sides', all(1 <= n <= t['sides'] for t in terms if t.get('sides') for n in t['rolls']), True)
    got(s_dm, 'the DM sees it', rolled(id=seen.get('id')))
    got(s_p2, 'the roller sees it', rolled(id=seen.get('id')))
    not_got(s_p1, 'a dice.rolled table event (the log carries rolls now)', typed('dice.rolled'))
    roll(p2, 200, 'rolls d20+5 with advantage for the DMs', expression='d20+5', mode='advantage', audience='dms')
    secret = entry(got(s_dm, 'the DM gets the roll for the DMs', rolled(audience='self_dms')))
    d20 = ((secret.get('payload') or {}).get('terms') or [{}])[0]
    kept = d20.get('kept')
    expect('two d20s, the higher kept', (len(d20.get('rolls') or []), kept in (0, 1),
                                         kept is not None and d20['rolls'][kept] == max(d20['rolls']),
                                         (secret.get('payload') or {}).get('total') ==
                                         (d20['rolls'][kept] + 5 if kept is not None else None)),
           (2, True, True, True))
    got(s_p2, 'and its roller', rolled(id=secret.get('id')))
    not_got(s_p1, 'the other player doesn\'t', rolled(id=secret.get('id')))
    roll(p1, 200, 'rolls 2d6 for themselves only', expression='2d6', audience='self')
    mine = entry(got(s_p1, 'their own roll', rolled(audience='self')))
    not_got(s_dm, 'the DM doesn\'t see it', rolled(id=mine.get('id')))
    not_got(s_p2, 'nor the other player', rolled(id=mine.get('id')))
    expect('each one\'s log has what they may see, newest first',
           ([x['audience'] for x in rolls(p1)[:2]], [x['audience'] for x in rolls(dm)[:2]],
            [x['audience'] for x in rolls(p2)[:2]]),
           (['self', 'all'], ['self_dms', 'all'], ['self_dms', 'all']))
    status(p2, 'PUT', f'/campaigns/{cid}/log/settings', 200, 'shares their rolls with the DMs', {'roll_share': 'dms'})
    roll(p2, 200, 'rolls 1d4, saying nothing of who sees it', expression='1d4')
    expect('it goes as they share their rolls', rolls(p2)[0]['audience'], 'self_dms')
    status(p2, 'PUT', f'/campaigns/{cid}/log/settings', 200, 'shares with everyone again', {'roll_share': 'everyone'})

    print('dice: labels, keep rules, references and purposes')
    roll(p2, 200, 'rolls 8d6[Fire] # Fireball damage', expression='8d6[Fire] # Fireball damage')
    fire = rolls(p2)[0]
    expect('for its purpose, the dice labelled', ((fire.get('payload') or {}).get('purpose'),
                                                  ((fire.get('payload') or {}).get('terms') or [{}])[0].get('label'),
                                                  fire.get('body', '').startswith('Fireball damage: rolled 8d6 (')),
           ('Fireball damage', 'Fire', True))
    roll(p2, 200, 'rolls 1d20 + 2 adv, the word for advantage', expression='1d20 + 2 adv')
    adv = (rolls(p2)[0].get('payload') or {})
    d20 = (adv.get('terms') or [{}])[0]
    expect('both d20s, one dropped, labelled advantage', (adv.get('mode'), len(d20.get('rolls') or []),
                                                          len(d20.get('dropped') or []), d20.get('label')),
           ('advantage', 2, 1, 'advantage'))
    roll(p2, 200, 'rolls 4d6kh3', expression='4d6kh3')
    four = ((rolls(p2)[0].get('payload') or {}).get('terms') or [{}])[0]
    kept = [n for i, n in enumerate(four.get('rolls') or []) if i not in (four.get('dropped') or [])]
    expect('the highest three count', (len(four.get('dropped') or []), sorted(kept) == sorted(four.get('rolls') or [])[1:],
                                       (rolls(p2)[0].get('payload') or {}).get('total') == sum(kept)), (1, True, True))
    roll(p2, 200, 'rolls 1d20 + @DEX + @PB as their one character', expression='1d20 + @DEX + @PB')
    refs = ((rolls(p2)[0].get('payload') or {}).get('terms') or [])[1:]
    expect('each filled in from the sheet and named', [(t.get('label'), isinstance(t.get('value'), int)) for t in refs],
           [('DEX', True), ('PB', True)])
    roll(dm, 422, 'rolls @DEX as a DM, speaking as nobody', expression='1d20 + @DEX')
    roll(p2, 422, 'rolls @LUCK', expression='1d20 + @LUCK')
    roll(p2, 422, 'rolls with advantage and disadvantage', expression='1d20 adv dis')
    roll(p2, 422, 'rolls 3d6 adv (no d20)', expression='3d6 adv')
    roll(p2, 422, 'rolls 1d20 + 1d20 + 2 adv (which d20?)', expression='1d20 + 1d20 + 2 adv')
    roll(p2, 200, 'rolls 1d20 + 1d4[Guidance] adv: the d20 with advantage beside a d4',
         expression='1d20 + 1d4[Guidance] adv')
    guided = (rolls(p2)[0].get('payload') or {}).get('terms') or [{}, {}]
    expect('two d20s for the d20, one d4', (len(guided[0].get('rolls') or []), len(guided[1].get('rolls') or []),
                                            guided[1].get('label')), (2, 1, 'Guidance'))
    roll(p2, 200, 'rolls 1d20 adv + 1d20: advantage on the first only', expression='1d20 adv + 1d20')
    pair = (rolls(p2)[0].get('payload') or {}).get('terms') or [{}, {}]
    expect('the first d20 twice, the second once', (len(pair[0].get('rolls') or []), pair[0].get('mode'),
                                                    len(pair[1].get('rolls') or [])), (2, 'advantage', 1))
    roll(p2, 422, 'rolls a label with no end', expression='1d6[fire')
    for bad, label in [('', 'nothing'), ('4', 'no dice'), ('1d6 * 2', 'a times'), ('101d6', '101 dice'),
                       ('1d101', 'a d101'), ('1d1', 'a d1'), ('1d6 + 1001', 'a number past 1000'),
                       ('1d2 ' * 11, 'eleven terms')]:
        roll(p2, 422, f'rolls {label}', expression=bad)
    roll(p2, 422, 'rolls 2d20 with advantage', expression='2d20', mode='advantage')
    roll(p2, 422, 'rolls for nobody', expression='1d6', audience='nobody')
    roll(p2, 422, 'rolls with a made-up mode', expression='1d20', mode='lucky')
    # quietly: a dozen checks of the same thing would bury the rest
    codes = [p1.call('POST', f'{vtt}/commands', {'type': 'dice.roll', 'expression': '1d4', 'audience': 'self'})[0]
             for _ in range(11)]
    expect('ten rolls in 10 seconds, then a 429 (the campaign log\'s rate limit)', (codes[0], codes[-1]), (200, 429))
    expect('the state no longer carries rolls', 'dice_rolls' in (p1.call('GET', f'{vtt}/state')[1] or {}), False)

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
