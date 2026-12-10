"""The table check's fight, on the village: who's in it, who rolls, turns and their effects, a combatant
players knew going to the DM layer (and staying known across a reload, on the other pod too), the DMs'
prompt at 0 hit points, away in a fight, and the end. Called from table_check.py with ttrpg_user2 on the village and
ttrpg_user in the crypt."""

import away_check
from checklib import Stream, expect, got, not_got, status, typed

# what the players must never be sent: the fight's markers' true names
SECRETS = ('Orc chief', 'Orc scout', 'Lurker in the dark')


def payload(e):
    return ((e or {}).get('data') or {}).get('payload') or {}


def updated_with(combatant_id, **want):
    """An encounter.updated carrying the combatant, with the given values."""
    def match(e):
        if e.get('event') != 'encounter.updated':
            return False
        return any(c['id'] == combatant_id and all(c.get(k) == v for k, v in want.items())
                   for c in payload(e).get('combatants', []))
    return match


def removed(combatant_id):
    return lambda e: e.get('event') == 'encounter.updated' and combatant_id in payload(e).get('removed', [])


def check_away_in_fight(table, dm, p2, s_dm, s_p2, play, fight, turn_seq, her_token, ez, orc_c, order):
    """Moved to Away, turns skip it; its player leaving keeps it in the fight; their coming back brings it back"""
    vtt, members = table['vtt'], table['members']
    print('away in a fight')
    play(p2, 403, 'moves the orc to Away', type='combatant.update', combatant_id=orc_c, moved_away=True)
    play(dm, 200, 'moves the orc to Away', type='combatant.update', combatant_id=orc_c, moved_away=True)
    got(s_p2, 'the orc moved to Away', updated_with(orc_c, moved_away=True))
    turns = set()
    for _ in range(len(order)):
        dm.call('POST', f'{vtt}/commands', {'scene_id': table['scene_id'], 'type': 'turn.next', 'from': turn_seq()})
        turns.add((fight(dm) or {}).get('turn_combatant_id'))
    expect('a round of turns skips the orc, and no one else', (orc_c in turns, len(turns) >= 2), (False, True))
    play(dm, 200, 'brings the orc back into the fight', type='combatant.update', combatant_id=orc_c, moved_away=False)
    got(s_p2, 'the orc back, asked for initiative again', updated_with(orc_c, moved_away=False, rolled=False))
    play(dm, 200, 'rolls for the orc again', type='initiative.roll', combatant_ids=[orc_c])

    status(dm, 'PUT', f'{vtt}/members/{members["ttrpg_user2"]}/scene', 200, 'sends ttrpg_user2 to the tavern mid-fight',
           {'scene_id': table['tavern_id']})
    got(s_dm, 'Ezmerelda away from the village', away_check.away_change(her_token, True))
    still = {c['id']: c for c in (fight(dm) or {}).get('combatants', [])}
    expect('she stays in the fight, not moved to Away', (ez in still, still.get(ez, {}).get('moved_away')), (True, False))
    print('a fight on another scene')
    elsewhere = (p2.call('GET', f'{vtt}/state')[1] or {}).get('fights_elsewhere') or []
    faces = [c.get('face', {}).get('name') for f in elsewhere for c in f.get('combatants', [])]
    expect('from the tavern, ttrpg_user2 still has the village fight, with who\'s in it',
           (len(elsewhere), (elsewhere[0] if elsewhere else {}).get('scene_id'), 'Table check: Ezmerelda' in faces),
           (1, table['scene_id'], True))
    expect('the fight\'s markers by what players see, never their true names', any(n in SECRETS for n in faces), False)
    dm.call('POST', f'{vtt}/commands', {'scene_id': table['scene_id'], 'type': 'turn.next', 'from': turn_seq()})
    got(s_p2, 'its turns, on the tavern', typed('encounter.turned'))
    play(p2, 200, 'marks Ezmerelda\'s reaction from the tavern', type='combatant.update', combatant_id=ez, reaction_used=True)
    play(p2, 404, 'moves a token in the village from the tavern', type='token.move', token_id=her_token, x=2, y=2)
    play(dm, 200, 'moves her to Away', type='combatant.update', combatant_id=ez, moved_away=True)
    status(dm, 'PUT', f'{vtt}/members/{members["ttrpg_user2"]}/scene', 200, 'brings ttrpg_user2 back with everyone',
           {'scene_id': None})
    got(s_dm, 'her back in the fight with her player, asked for initiative again',
        updated_with(ez, moved_away=False, rolled=False))
    play(p2, 200, 'rolls for Ezmerelda again', type='initiative.roll', combatant_ids=[ez])


def check_encounters(table, dm, p2, s_dm, s_p2, s_p1, ezmerelda, command, other_pod):
    vtt, vid, cid = table['vtt'], table['scene_id'], table['campaign_id']

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=vid, **body)

    def fight(user):
        return (user.call('GET', f'{vtt}/state?scene={vid}')[1] or {}).get('encounter')

    def turn_seq():
        return (fight(dm) or {}).get('turn_seq') or 0

    def effects(character_id):
        card = dm.call('GET', f'{vtt}/characters/{character_id}')[1] or {}
        return {e['name']: e for e in (card.get('health') or {}).get('effects', [])}

    print('a fight in the village')
    orc = play(dm, 200, 'places an orc', type='token.add', kind='marker', name='Orc chief', disposition='hostile', x=10, y=10)['token']
    scout = play(dm, 200, 'places a scout', type='token.add', kind='marker', name='Orc scout', disposition='hostile', x=14, y=14)['token']
    lurker = play(dm, 200, 'hides a lurker on the DM layer', type='token.add', kind='marker', name='Lurker in the dark',
                  disposition='hostile', layer='dm', x=16, y=16)['token']
    tokens = (dm.call('GET', f'{vtt}/state?scene={vid}')[1] or {}).get('tokens', [])
    wolf = next(t for t in tokens if t['name'] == 'Wolf')
    her = next(t for t in tokens if t.get('character_id') == ezmerelda)

    play(p2, 403, 'starts a fight', type='encounter.start')
    play(dm, 200, 'starts a fight with everyone players see', type='encounter.start')
    enc = payload(got(s_dm, 'encounter.started', typed('encounter.started'))).get('encounter') or {}
    by_token = {c['token_id']: c for c in enc.get('combatants', [])}
    expect('Ezmerelda, her wolf and both orcs fight; not Ismark (his player is in the crypt) or the lurker',
           sorted(by_token), sorted([her['id'], wolf['id'], orc['id'], scout['id']]))
    if sorted(by_token) != sorted([her['id'], wolf['id'], orc['id'], scout['id']]):
        return
    ez, wolf_c, orc_c, scout_c = (by_token[t]['id'] for t in (her['id'], wolf['id'], orc['id'], scout['id']))
    expect('round 0: the orcs rolled, Ezmerelda and her wolf not yet',
           (enc.get('round'), by_token[orc['id']]['rolled'], by_token[her['id']]['rolled'], by_token[wolf['id']]['rolled']),
           (0, True, False, False))
    theirs = {c['id']: c for c in (payload(got(s_p2, 'encounter.started', typed('encounter.started'))).get('encounter') or {}).get('combatants', [])}
    expect('a player sees that the orc rolled, not its number', (theirs.get(orc_c, {}).get('rolled'), theirs.get(orc_c, {}).get('initiative')),
           (True, None))
    not_got(s_p1, 'a fight on another scene', typed('encounter.started'))
    play(dm, 409, 'starts a second fight on the scene', type='encounter.start')

    print('initiative')
    play(p2, 403, 'rolls for the orc', type='initiative.roll', combatant_ids=[orc_c])
    play(p2, 200, 'rolls for Ezmerelda', type='initiative.roll', combatant_ids=[ez])
    mine = got(s_p2, 'her roll, the d20 too', lambda e: updated_with(ez)(e) and any(
        c['id'] == ez and c.get('roll') and c.get('initiative') is not None for c in payload(e)['combatants']))
    expect('players see a character\'s number', mine is not None, True)
    play(p2, 409, 'rolls for her again', type='initiative.roll', combatant_ids=[ez])
    play(dm, 200, 'adds the lurker, rolling', type='combatant.add', token_id=lurker['id'], roll=True)
    added = got(s_dm, 'the lurker in the fight', lambda e: e.get('event') == 'encounter.updated'
                and any(c['token_id'] == lurker['id'] for c in payload(e).get('combatants', [])))
    lurker_c = next((c['id'] for c in payload(added).get('combatants', []) if c['token_id'] == lurker['id']), None)
    not_got(s_p2, 'the lurker', updated_with(lurker_c))

    play(p2, 200, 'rolls for her wolf', type='initiative.roll', combatant_ids=[wolf_c])
    play(p2, 403, 'moves Ezmerelda in the order', type='combatant.update', combatant_id=ez, before_combatant_id=None)
    play(p2, 403, 'sorts the order', type='initiative.sort')
    play(dm, 200, 'drags the first combatant to the end', type='combatant.update',
         combatant_id=(fight(dm) or {})['combatants'][0]['id'], before_combatant_id=None)
    play(dm, 200, 'sorts by initiative', type='initiative.sort')
    rolled = [(c['initiative'], c.get('initiative_bonus', 0)) for c in (fight(dm) or {}).get('combatants', [])]
    expect('highest initiative first, the bonus breaking ties', rolled, sorted(rolled, reverse=True))
    # an order the rest relies on: the orcs and the lurker first, then the wolf, then Ezmerelda
    play(dm, 200, 'drags Ezmerelda to the end', type='combatant.update', combatant_id=ez, before_combatant_id=None)
    play(dm, 200, 'drags the wolf just before her', type='combatant.update', combatant_id=wolf_c, before_combatant_id=ez)
    order = [c['id'] for c in (fight(dm) or {}).get('combatants', [])]
    expect('the last two are the wolf and Ezmerelda', order[-2:], [wolf_c, ez])
    expect('the player\'s order is the same, without the lurker',
           [c['id'] for c in (fight(p2) or {}).get('combatants', [])], [i for i in order if i != lurker_c])

    print('turns')
    play(p2, 403, 'begins the fight', type='turn.next', **{'from': turn_seq()})
    play(dm, 409, 'begins from a turn that isn\'t the current one', type='turn.next', **{'from': turn_seq() + 1})
    play(dm, 200, 'begins: round 1 starts', type='turn.next', **{'from': turn_seq()})
    got(s_p2, 'round 1', typed('encounter.turned', round=1))
    expect('the first turn is the first in the order', (fight(dm) or {}).get('turn_combatant_id'), order[0])
    play(p2, 403, 'ends a turn she doesn\'t play', type='turn.next', **{'from': turn_seq()})
    play(p2, 200, 'marks Ezmerelda\'s reaction used', type='combatant.update', combatant_id=ez, reaction_used=True)
    play(p2, 403, 'marks the orc\'s', type='combatant.update', combatant_id=orc_c, reaction_used=True)
    play(p2, 200, 'casts Shield (1 round) as Ezmerelda', type='effect.add', character_id=ezmerelda, effect_kind='spell',
         name='Shield', polarity='good', source_character_id=ezmerelda, duration_amount=1, duration_unit='rounds')
    expect('Shield counts down to her turn', ((effects(ezmerelda).get('Shield') or {}).get('deadline') or {}).get('combatant_id'), ez)
    # on to her turn this round: Shield ends at its start, and her reaction comes back. She ends her
    # wolf's turn on the way
    for _ in range(len(order)):
        if (fight(dm) or {}).get('turn_combatant_id') == wolf_c:
            break
        dm.call('POST', f'{vtt}/commands', {'scene_id': vid, 'type': 'turn.next', 'from': turn_seq()})
    play(p2, 200, 'ends her wolf\'s turn', type='turn.next', **{'from': turn_seq()})
    hers = got(s_p2, 'her turn, Shield ending with it', lambda e: e.get('event') == 'encounter.turned'
               and payload(e).get('turn_combatant_id') == ez and 'Shield' in [x['name'] for x in payload(e).get('ended', [])])
    expect('her reaction came back', (payload(hers).get('reaction_cleared'), 'Shield' in effects(ezmerelda)), (ez, False))
    play(p2, 200, 'ends her own turn', type='turn.next', **{'from': turn_seq()})
    play(p2, 403, 'goes back a turn', type='turn.previous', **{'from': turn_seq()})
    play(dm, 200, 'goes back to her turn', type='turn.previous', **{'from': turn_seq()})
    play(dm, 200, 'goes back once more, before her turn', type='turn.previous', **{'from': turn_seq()})
    now = fight(dm) or {}
    expect('Shield and her used reaction are back', ('Shield' in effects(ezmerelda),
           next((c['reaction_used'] for c in now.get('combatants', []) if c['id'] == ez), None)), (True, True))
    got(s_p2, 'a turn back', typed('encounter.turned', back=True))

    print('a combatant players knew goes to the DM layer')
    play(dm, 200, 'hides the scout', type='token.update', token_id=scout['id'], layer='dm')
    got(s_p2, 'the scout\'s token gone', typed('token.removed', token_id=scout['id']))
    got(s_p2, 'the scout still in the fight, hidden', updated_with(scout_c, hidden=True))
    for who, label in ((p2, 'on pod B'), (other_pod, 'on pod A')):
        listed = {c['id']: c for c in (fight(who) or {}).get('combatants', [])}
        expect(f'after a reload {label}: the scout hidden in their order, the lurker never there',
               (listed.get(scout_c, {}).get('hidden'), lurker_c in listed), (True, False))
    look = next((c.get('look') or {} for c in (fight(p2) or {}).get('combatants', []) if c['id'] == scout_c), {})
    expect('as they last saw it: "#n", no name', (look.get('name'), look.get('number')), ('', scout['number']))
    s_other = Stream(other_pod, cid, after=other_pod.call('GET', f'{vtt}/state')[1]['seq'])
    play(dm, 200, 'reveals the scout', type='token.update', token_id=scout['id'], layer='tokens')
    got(s_other, 'the scout back in view, on a stream opened on the other pod', updated_with(scout_c, hidden=False))
    s_other.close()

    check_away_in_fight(table, dm, p2, s_dm, s_p2, play, fight, turn_seq, her['id'], ez, orc_c, order)

    print('0 hit points, and leaving the fight')
    play(dm, 200, 'gives the orc 5 hit points', type='health.update', token_id=orc['id'], hp_max=5)
    play(dm, 200, 'drops it to 0', type='health.update', token_id=orc['id'], damage=10)
    down = got(s_dm, 'the prompt to take it out', typed('combatant.down', combatant_id=orc_c))
    expect('a prompt, not saved: no seq', down is not None and 'id' not in down, True)
    not_got(s_p2, 'the DMs\' prompt', typed('combatant.down'))
    play(p2, 403, 'takes the orc out of the fight', type='combatant.remove', combatant_id=orc_c)
    play(dm, 200, 'takes the orc out', type='combatant.remove', combatant_id=orc_c)
    got(s_p2, 'the orc out of the order', removed(orc_c))
    play(p2, 200, 'sends the wolf home', type='combatant.remove', combatant_id=wolf_c)
    play(dm, 200, 'hides the scout again', type='token.update', token_id=scout['id'], layer='dm')
    play(dm, 200, 'removes the hidden scout\'s token', type='token.remove', token_id=scout['id'])
    got(s_p2, 'the hidden scout out of their order, though not told its token went', removed(scout_c))

    print('the end of the fight')
    play(dm, 200, 'blesses Ezmerelda for a minute', type='effect.add', character_id=ezmerelda, effect_kind='spell',
         name='Bless', polarity='good', duration_amount=1, duration_unit='minutes')
    play(p2, 403, 'ends the fight', type='encounter.end')
    play(dm, 200, 'ends the fight', type='encounter.end')
    got(s_p2, 'encounter.ended', typed('encounter.ended'))
    bless = effects(ezmerelda).get('Bless') or {}
    expect('Bless is a label again: a minute, no deadline', (bless.get('deadline'), bless.get('duration')),
           (None, {'amount': 1, 'unit': 'minutes'}))
    expect('no fight in the state', fight(p2), None)
    play(dm, 200, 'removes the orc', type='token.remove', token_id=orc['id'])
    play(dm, 200, 'removes the lurker', type='token.remove', token_id=lurker['id'])
