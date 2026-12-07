"""The table check's monsters, on the village: monster.place from the catalog (SRD only, the campaign's edition),
what the tokens get from the stat block, what players are never sent, and a monster's initiative bonus in a
fight. Called from table_check.py after the fight, with ttrpg_user2 on the village. Needs the monsters loaded
(make load-seed-data)."""

from checklib import expect, got, not_got, typed

# a 2024 campaign's village shows hostile markers by number only, so players never get the name
MONSTER_SECRETS = ('monster_id', 'Goblin Warrior', 'Tarrasque')


def check_monsters(table, dm, p2, s_dm, s_p2, command):
    vtt, vid = table['vtt'], table['scene_id']

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=vid, **body) or {}

    def monster(name, year):
        fields = 'id,name,is_srd,dnd_version_year,hit_points,armor_class,initiative_bonus,size'
        listed = (dm.call('GET', f'/monsters/query?name={name.replace(" ", "%20")}&fields={fields}&limit=50')[1] or {})
        return next((m for m in listed.get('entities', []) if m['name'] == name and m['dnd_version_year'] == year), None)

    def fight():
        return (dm.call('GET', f'{vtt}/state?scene={vid}')[1] or {}).get('encounter')

    print('monsters from the catalog')
    warrior, hexer = monster('Goblin Warrior', 2024), monster('Goblin Hexer', 2024)
    aboleth_2014, goblin_2014 = monster('Aboleth', 2014), monster('Goblin', 2014)
    tarrasque = monster('Tarrasque', 2024)
    expect('the catalog has them (make load-seed-data)', all((warrior, hexer, aboleth_2014, goblin_2014, tarrasque)), True)
    if not all((warrior, hexer, aboleth_2014, goblin_2014, tarrasque)):
        return
    expect('SRD flags: the Goblin Warrior is in the SRD, the Goblin Hexer isn\'t', (warrior['is_srd'], hexer['is_srd']), (True, False))

    play(p2, 403, 'places monsters', type='monster.place', monster_id=warrior['id'], x=30, y=30)
    play(dm, 422, 'places a monster outside the SRD', type='monster.place', monster_id=hexer['id'], x=30, y=30)
    play(dm, 422, 'places a 2014 Aboleth (the 2024 campaign has its own)', type='monster.place', monster_id=aboleth_2014['id'], x=30, y=30)
    play(dm, 422, 'places 21 at once', type='monster.place', monster_id=warrior['id'], count=21, x=30, y=30)
    play(dm, 422, 'places one off the map', type='monster.place', monster_id=warrior['id'], x=50, y=30)
    old = play(dm, 200, 'places a 2014 Goblin (2024 has none of that name)', type='monster.place',
               monster_id=goblin_2014['id'], x=2, y=40).get('tokens', [])
    for t in old:
        play(dm, 200, 'removes it', type='token.remove', token_id=t['id'])

    placed = play(dm, 200, 'places three Goblin Warriors', type='monster.place', monster_id=warrior['id'], count=3,
                  x=30, y=30).get('tokens', [])
    expect('three tokens in the answer', len(placed), 3)
    if len(placed) != 3:
        return
    expect('each linked to the catalog, hostile, numbered, with the stat block\'s hit points and AC',
           {(t.get('monster_id'), t['kind'], t['disposition'], t['size_cells'], (t.get('health') or {}).get('hp_current'),
             (t.get('health') or {}).get('hp_max'), (t.get('health') or {}).get('armor_class')) for t in placed},
           {(warrior['id'], 'marker', 'hostile', 1, warrior['hit_points'], warrior['hit_points'], warrior['armor_class'])})
    spots = [(t['x'], t['y']) for t in placed]
    expect('the first where it was dropped, the others beside it',
           (spots[0], len(set(spots)), all(abs(x - 30) <= 1 and abs(y - 30) <= 1 for x, y in spots)), ((30, 30), 3, True))
    expect('three different numbers', len({t['number'] for t in placed}), 3)
    for t in placed:
        got(s_dm, f'#{t["number"]} added', typed('token.added', id=t['id']))
    seen = [got(s_p2, f'#{t["number"]} added, by number only', typed('token.added', id=t['id'], name='')) for t in placed]
    expect('players aren\'t sent the monster id', any('monster_id' in ((e or {}).get('data') or {}).get('payload', {}).get('token', {})
                                                      for e in seen), False)
    theirs = [t for t in (p2.call('GET', f'{vtt}/state')[1] or {}).get('tokens', []) if t['id'] in {p['id'] for p in placed}]
    expect('nor in their state', (len(theirs), any('monster_id' in t for t in theirs)), (3, False))

    big = play(dm, 200, 'places a Tarrasque with rolled hit points', type='monster.place', monster_id=tarrasque['id'],
               hit_points='rolled', x=40, y=40).get('tokens', [])
    health = (big[0].get('health') or {}) if big else {}
    expect('Gargantuan, and 34d20 + 340 hit points', (big[0]['size_cells'] if big else None,
           374 <= (health.get('hp_max') or 0) <= 1020, health.get('hp_current') == health.get('hp_max')), (4, True, True))
    not_got(s_p2, 'the Tarrasque\'s name', lambda e: 'Tarrasque' in str(e))

    print('a monster\'s initiative')
    first, second = placed[0], placed[1]
    play(dm, 200, 'starts a fight with one goblin, not rolling', type='encounter.start', token_ids=[first['id']], roll_markers=False)
    play(dm, 200, 'adds a second', type='combatant.add', token_id=second['id'])
    bonuses = {c['token_id']: c.get('initiative_bonus') for c in (fight() or {}).get('combatants', [])}
    expect('both take the stat block\'s initiative bonus', (bonuses.get(first['id']), bonuses.get(second['id'])),
           (warrior['initiative_bonus'], warrior['initiative_bonus']))
    play(dm, 200, 'ends the fight', type='encounter.end')

    for t in placed + big:
        play(dm, 200, f'removes #{t["number"]}', type='token.remove', token_id=t['id'])
