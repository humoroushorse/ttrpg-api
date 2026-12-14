"""Actions and movement on a turn (docs/vtt/lld-dnd.md, "Actions and movement on a turn"), for table_check.py: a
character's action lists and stars; action.take marking the action (Dash adding speed, Dodge its effect); a cast
marking what it used; moves on its turn counted by their path against its speed, a player's past it refused and asked
of the DM, who allows or refuses; Undo giving the movement back; standing up for half its speed; an instantaneous
spell's shape gone when the turn moves on; the turn's start clearing it all, and going back putting it back. Run with
dm and p2 on scene_id and no fight there; it makes its own rogue and takes her away again.
"""
from checklib import expect, got, status, typed


def check_turns(ctx, dm, p2, s_dm, s_p2, command):
    """dm on pod A, p2 on pod B"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']

    def catalog(entity, name, year=2024):
        found = dm.call('GET', f'/{entity}/query?name={name.replace(" ", "%20")}&fields=id,name,dnd_version_year&limit=20')[1]
        rows = [e for e in (found or {}).get('entities', []) if e['name'] == name]
        return next((e for e in rows if e.get('dnd_version_year') == year), rows[0] if rows else None)

    rogue, human, fireball = catalog('classes', 'Rogue'), catalog('species', 'Human'), catalog('spells', 'Fireball')
    shield, bless = catalog('spells', 'Shield'), catalog('spells', 'Bless')
    if not (rogue and human and fireball and shield and bless):
        print('turns: skipped (no Rogue, Human, Fireball, Shield or Bless in the catalog)')
        return

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=sid, **body) or {}

    print('turns: a 2nd-level human rogue')
    tess = status(p2, 'POST', '/characters', 200, 'creates Tess',
                  {'name': 'Turn check: Tess', 'campaign_id': cid, 'current_level': 2})['id']
    for level in (1, 2):
        status(p2, 'PUT', f'/characters/{tess}/levels/{level}', 200, f'plans rogue level {level}',
               {'class_id': rogue['id'], 'hp_method': 'average'})
    status(p2, 'POST', f'/characters/{tess}/choices', 200, 'makes her human',
           {'level': 1, 'kind': 'species', 'slot': 'origin:species', 'species_id': human['id']})
    token = play(dm, 200, 'places Tess', type='token.add', kind='character', character_id=tess, x=20, y=20)['token']

    lists = status(p2, 'GET', f'{vtt}/characters/{tess}/actions', 200, 'reads her actions')
    actions = {(a['uses'], a['code']) for a in (lists or {}).get('actions', [])}
    expect('the standard actions, and Cunning Action as bonus actions',
           (('action', 'dash') in actions, ('action', 'study') in actions, ('bonus_action', 'disengage') in actions),
           (True, True, True))
    kinds = {(a['kind'], a['name']) for a in (lists or {}).get('actions', [])}
    expect('her Unarmed Strike among her attacks', ('attack', 'Unarmed Strike') in kinds, True)
    status(p2, 'PUT', f'{vtt}/characters/{tess}/actions/action:dodge', 204, 'stars Dodge', {'favorite': True})
    warrior = catalog('monsters', 'Goblin Warrior')
    if warrior:
        placed = play(dm, 200, 'places a goblin warrior', type='monster.place', monster_id=warrior['id'], count=1, x=30,
                      y=30, hit_points='average', layer='tokens', srd_only=True).get('tokens') or [{}]
        goblin_lists = status(dm, 'GET', f'{vtt}/tokens/{placed[0].get("id")}/actions', 200, 'reads the goblin\'s actions')
        theirs = {(a['uses'], a['name']) for a in (goblin_lists or {}).get('actions', []) if a['kind'] == 'feature'}
        expect('its Scimitar and Nimble Escape from its stat block',
               (('action', 'Scimitar') in theirs, ('bonus_action', 'Nimble Escape') in theirs), (True, True))
        status(p2, 'GET', f'{vtt}/tokens/{placed[0].get("id")}/actions', 403, 'reads the goblin\'s actions')
        play(dm, 200, 'removes the goblin', type='token.remove', token_id=placed[0].get('id'))
    status(p2, 'PUT', f'{vtt}/characters/{tess}/actions/fly', 422, 'stars a made-up key', {'favorite': True})
    starred = [a['code'] for a in (p2.call('GET', f'{vtt}/characters/{tess}/actions')[1] or {}).get('actions', [])
               if a['favorite']]
    expect('Dodge starred', starred, ['dodge'])

    print('turns: her turn')
    play(dm, 200, 'starts a fight with Tess alone', type='encounter.start', token_ids=[token['id']])

    def fight():
        return (dm.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('encounter') or {}

    def her():
        return next((c for c in fight().get('combatants', []) if c['token_id'] == token['id']), {})

    play(p2, 200, 'rolls for her', type='initiative.roll', combatant_ids=[her().get('id')])
    play(dm, 200, 'begins: her turn', type='turn.next', **{'from': fight().get('turn_seq')})
    expect('her speed, nothing used', (her().get('speed'), her().get('movement_used'), her().get('action_used')),
           (30, 0, False))

    play(p2, 200, 'moves 2 squares right along a path', type='token.move', token_id=token['id'], x=22, y=20,
         path=[[20, 20], [21, 20], [22, 20]])
    expect('10 ft used', her().get('movement_used'), 10)
    play(p2, 422, 'moves along a path with a jump', type='token.move', token_id=token['id'], x=24, y=20,
         path=[[22, 20], [24, 20]])
    play(p2, 200, 'moves 2 more the straight way', type='token.move', token_id=token['id'], x=24, y=22)
    expect('20 ft used', her().get('movement_used'), 20)
    refused = p2.call('POST', f'{vtt}/commands', {'scene_id': sid, 'type': 'token.move', 'token_id': token['id'],
                                                   'x': 24, 'y': 26})
    expect('20 ft more with 10 left: refused, to ask the DM', (refused[0], (refused[1] or {}).get('code')),
           (409, 'PAST_SPEED'))
    play(p2, 200, 'asks the DM', type='move.request', token_id=token['id'], x=24, y=26)
    asked = got(s_dm, 'the request', typed('move.requested', token_id=token['id']))
    request = ((asked or {}).get('data') or {}).get('payload') or {}
    expect('20 ft asked, 10 left', (request.get('feet'), request.get('left')), (20, 10))
    play(p2, 422, 'asks for a move it has the movement for', type='move.request', token_id=token['id'], x=24, y=23)
    play(p2, 403, 'refuses its own request', type='move.refuse', request_id=request.get('request_id'),
         user_id=request.get('user_id'), token_id=token['id'])
    play(dm, 200, 'refuses it', type='move.refuse', request_id=request.get('request_id'), user_id=request.get('user_id'),
         token_id=token['id'])
    got(s_p2, 'no', typed('move.refused', request_id=request.get('request_id')))
    allowed = play(dm, 200, 'makes the move after all', type='token.move', token_id=token['id'], x=24, y=26,
                   request_id=request.get('request_id'))
    expect('with a warning', len(allowed.get('warnings') or []), 1)
    got(s_p2, 'the move, naming the request', typed('token.moved', request_id=request.get('request_id')))
    expect('40 ft used', her().get('movement_used'), 40)
    play(p2, 409, 'undoes the DM\'s move', type='move.undo')
    play(dm, 200, 'undoes their move', type='move.undo')
    expect('20 ft given back', her().get('movement_used'), 20)
    play(p2, 200, 'undoes her own last move', type='move.undo')
    expect('10 ft used, and back where she was', (her().get('movement_used'),
           [t for t in (dm.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('tokens', [])
            if t['id'] == token['id']][0].get('x')), (10, 22))

    print('turns: actions')
    play(p2, 200, 'dashes', type='action.take', character_id=tess, action='dash')
    expect('the action used, 30 ft more', (her().get('action_used'), her().get('movement_extra')), (True, 30))
    again = play(p2, 200, 'dodges too', type='action.take', character_id=tess, action='dodge')
    expect('warned: the action is used', again.get('warnings'), ['Action already used this turn'])
    effects = [e['name'] for e in ((p2.call('GET', f'{vtt}/characters/{tess}')[1] or {}).get('health') or {}).get('effects', [])]
    expect('Dodging', 'Dodging' in effects, True)
    play(p2, 200, 'disengages as a bonus action', type='action.take', character_id=tess, action='disengage',
         uses='bonus_action')
    play(p2, 422, 'takes a made-up action', type='action.take', character_id=tess, action='fly')
    play(p2, 422, 'uses a feature without naming it', type='action.take', character_id=tess, action='feature')
    play(p2, 200, 'throws a punch', type='action.take', character_id=tess, action='attack',
         entry_key='attack:unarmed-strike')
    used = [a['key'] for a in (p2.call('GET', f'{vtt}/characters/{tess}/actions')[1] or {}).get('actions', [])
            if a.get('used_at')]
    expect('the punch is recently used, by its own entry', 'attack:unarmed-strike' in used, True)
    play(p2, 200, 'gets knocked prone', type='effect.add', character_id=tess, effect_kind='condition', condition='prone')
    play(p2, 200, 'stands up', type='stand.up', character_id=tess)
    expect('half her speed spent', her().get('movement_used'), 25)
    play(p2, 409, 'stands up again', type='stand.up', character_id=tess)
    play(p2, 200, 'sets her movement by hand', type='combatant.update', combatant_id=her().get('id'), movement_used=5)
    play(p2, 403, 'gives herself more', type='combatant.update', combatant_id=her().get('id'), movement_extra=60)

    print('turns: a spell with no duration')
    play(dm, 200, 'casts Fireball for her, without a slot', type='spell.cast', character_id=tess, spell_id=fireball['id'],
         level=3, slot='none', uses='action', area={'cells': [[30, 30, 32], [31, 30, 32]]})
    areas = [a for a in (dm.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('areas', []) if a.get('spell_name') == 'Fireball']
    actives = [s for s in (p2.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('active_spells', [])
               if s['character_id'] == tess]
    expect('its shape until the turn moves on, and no active spell',
           ([a.get('ends_with_turn') for a in areas], actives), ([True], []))
    got(s_p2, 'that she cast it', typed('spell.instant', spell_name='Fireball'))
    recent = [s['name'] for s in (p2.call('GET', f'{vtt}/characters/{tess}/actions')[1] or {}).get('spells', [])
              if s.get('used_at')]
    expect('Fireball isn\'t one of hers, so not in her lists', recent, [])

    def actives():
        return {s['spell_name']: s for s in (p2.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('active_spells', [])
                if s['character_id'] == tess}

    print('turns: durations')
    play(dm, 200, 'casts Shield for her (a round), without a slot', type='spell.cast', character_id=tess,
         spell_id=shield['id'], level=1, slot='none', uses='reaction', duration_amount=1, duration_unit='rounds')
    play(dm, 200, 'and Bless (a minute)', type='spell.cast', character_id=tess, spell_id=bless['id'], level=1,
         slot='none', concentration=True, duration_amount=1, duration_unit='minutes')
    now = fight().get('round')
    expect('both count down: Shield to her next turn, Bless to her turn 10 rounds on',
           ((actives().get('Shield', {}).get('deadline') or {}).get('round'),
            (actives().get('Bless', {}).get('deadline') or {}).get('round')), (now + 1, now + 10))

    print('turns: the next turn')
    play(dm, 200, 'goes to the next round (her turn again)', type='turn.next', **{'from': fight().get('turn_seq')})
    got(s_p2, 'Shield ended, its time up', typed('spell.ended', spell_name='Shield', reason='expired'))
    expect('Bless goes on', sorted(actives()), ['Bless'])
    expect('everything cleared', (her().get('action_used'), her().get('bonus_action_used'), her().get('movement_used'),
                                  her().get('movement_extra')), (False, False, 0, 0))
    expect('the Fireball gone', [a for a in (dm.call('GET', f'{vtt}/state?scene={sid}')[1] or {}).get('areas', [])
                                 if a.get('spell_name') == 'Fireball'], [])
    play(dm, 200, 'goes back a turn', type='turn.previous', **{'from': fight().get('turn_seq')})
    expect('what she used is back', (her().get('action_used'), her().get('bonus_action_used'), her().get('movement_used'),
                                     her().get('movement_extra')), (True, True, 5, 30))
    play(dm, 200, 'ends the fight', type='encounter.end')
    left = actives().get('Bless', {})
    expect('Bless keeps the 10 rounds it has left, no longer counting', (left.get('rounds_left'), left.get('deadline')),
           (10, None))
    play(p2, 200, 'takes a short rest', type='rest', rest='short', character_ids=[tess])
    got(s_p2, 'Bless ended with the rest', typed('spell.ended', spell_name='Bless', reason='expired'))
    play(dm, 200, 'removes Tess\'s token', type='token.remove', token_id=token['id'])
    status(p2, 'DELETE', f'/campaigns/{cid}/characters/{tess}', 200, 'takes Tess out of the campaign')
    status(p2, 'DELETE', f'/characters/{tess}', 200, 'deletes Tess')
