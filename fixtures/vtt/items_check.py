"""Items at the table (docs/vtt/lld-dnd.md, "Items at the table"), for table_check.py: what the lists read of an
item's text (recharge, spells and their cost, the last-charge rule, used up); a potion used up to its last and back
with Undo; charges spent, Undo refused to another player and done by a DM, an undo used twice or after a later
change refused; the last charge's d20; casting from a wand instead of a slot; the clock recharging at dawn, its
Undo, and with players rolling their own, the recharge waiting for their roll. Run with dm, p2 and p1 on scene_id;
it makes its own wizard and takes her away again, and puts the clock and the dice setting back.
"""
from checklib import expect, got, not_got, status, typed


def check_items(ctx, dm, p2, p1, s_dm, s_p2, s_p1, command):
    """dm and p1 on pod A, p2 on pod B"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']

    def catalog(entity, name, year=2024):
        found = dm.call('GET', f'/{entity}/query?name={name.replace(" ", "%20")}&fields=id,name,dnd_version_year&limit=20')[1]
        rows = [e for e in (found or {}).get('entities', []) if e['name'] == name]
        return next((e for e in rows if e.get('dnd_version_year') == year), rows[0] if rows else None)
    wizard, human = catalog('classes', 'Wizard'), catalog('species', 'Human')
    potion, web, fireballs = catalog('items', 'Potion of Healing'), catalog('items', 'Wand of Web'), catalog('items', 'Wand of Fireballs')
    if not (wizard and human and potion and web and fireballs):
        print('items: skipped (no Wizard, Human, Potion of Healing, Wand of Web or Wand of Fireballs in the catalog)')
        return

    def table(user, want, label, **body):
        return status(user, 'POST', f'{vtt}/commands', want, label, body) or {}

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=sid, **body) or {}

    print('items: a wizard with a potion and two wands')
    cora = status(p2, 'POST', '/characters', 200, 'creates Cora', {'name': 'Items check: Cora', 'campaign_id': cid,
                                                                  'current_level': 5})['id']
    for level in range(1, 6):
        status(p2, 'PUT', f'/characters/{cora}/levels/{level}', 200, f'plans wizard level {level}',
               {'class_id': wizard['id'], 'hp_method': 'average'})
    status(p2, 'POST', f'/characters/{cora}/choices', 200, 'makes her human',
           {'level': 1, 'kind': 'species', 'slot': 'origin:species', 'species_id': human['id']})
    status(p2, 'POST', f'/characters/{cora}/items', 200, 'gives her two potions', {'item_id': potion['id'], 'quantity': 2})
    status(p2, 'POST', f'/characters/{cora}/items', 200, 'and a Wand of Web', {'item_id': web['id']})
    detail = status(p2, 'POST', f'/characters/{cora}/items', 200, 'and a Wand of Fireballs', {'item_id': fireballs['id']})
    ids = {i.get('item_name'): i['id'] for i in (detail or {}).get('items', [])}
    for name in ('Wand of Web', 'Wand of Fireballs'):
        status(p2, 'PATCH', f'/characters/{cora}/items/{ids[name]}', 200, f'attunes to the {name}', {'attuned': True})
    sheet_wand = next((i for i in (p2.call('GET', f'/characters/{cora}')[1] or {}).get('items', []) if i['id'] == ids['Wand of Web']), {})
    expect('the sheet says when the wand recharges', sheet_wand.get('recharge'), {'dice': '1d6 + 1', 'at': 'dawn'})

    def entries():
        lists = p2.call('GET', f'{vtt}/characters/{cora}/actions')[1] or {}
        return {a['name']: a for a in lists.get('actions', []) if a.get('kind') == 'item'}

    def item_of(name):
        return (entries().get(name) or {}).get('item') or {}
    the_web, the_fireballs = item_of('Wand of Web'), item_of('Wand of Fireballs')
    expect('the wand of web reads: recharge, Web for 1, its last charge',
           (the_web.get('recharge'), [(o['name'], o['charges']) for o in the_web.get('options', [])],
            (the_web.get('last_charge') or '').startswith('On a 1')),
           ({'dice': '1d6 + 1', 'at': 'dawn'}, [('Web', 1)], True))
    fireball = next(iter(the_fireballs.get('options') or []), {})
    expect('the wand of fireballs: Fireball for 1, up to 3', (fireball.get('name'), fireball.get('charges'),
                                                               fireball.get('up_to'), bool(fireball.get('spell_id'))),
           ('Fireball', 1, 3, True))
    expect('the potions: used up, two of them', (item_of('Potion of Healing').get('used_up'),
                                                  item_of('Potion of Healing').get('quantity')), (True, 2))

    def use(user, want, label, name, **body):
        entry = entries().get(name) or {}
        return (play(user, want, label, type='action.take', character_id=cora, action='item',
                     uses=entry.get('uses', 'action'), entry_key=entry.get('key', f'item:{ids[name]}'), **body)
                .get('item') or {})

    print('items: a potion used up, and back')
    first = use(p2, 200, 'drinks a potion', 'Potion of Healing')
    expect('one left, with an undo', (first.get('quantity'), bool(first.get('undo_id'))), (1, True))
    got(s_dm, 'the DM hears her items changed', typed('items.changed', character_id=cora))
    not_got(s_p1, 'the other player doesn\'t', typed('items.changed'))
    last = use(p2, 200, 'drinks the other', 'Potion of Healing')
    expect('none left: gone from her items', (last.get('quantity'), 'Potion of Healing' in entries()), (0, False))
    play(p2, 404, 'drinks one she hasn\'t got', type='action.take', character_id=cora, action='item', uses='action',
         entry_key=f'item:{ids["Potion of Healing"]}')
    table(p2, 200, 'undoes the last', type='item.undo', undo_id=last.get('undo_id'))
    expect('one back', item_of('Potion of Healing').get('quantity'), 1)
    table(p2, 404, 'undoes it again', type='item.undo', undo_id=last.get('undo_id'))
    table(p2, 409, 'undoes the first, the potion having changed since', type='item.undo', undo_id=first.get('undo_id'))

    print('items: charges')
    spent = use(p2, 200, 'spends 2 of the wand\'s charges', 'Wand of Web', item_charges=2)
    expect('5 of 7 left', (spent.get('charges_left'), spent.get('charges_max')), (5, 7))
    table(p1, 403, 'undoes it', type='item.undo', undo_id=spent.get('undo_id'))
    table(dm, 200, 'a DM undoes it', type='item.undo', undo_id=spent.get('undo_id'))
    expect('7 again', item_of('Wand of Web').get('charges_used'), 0)
    use(p2, 409, 'spends 8', 'Wand of Web', item_charges=8)
    use(p2, 422, 'enters a last-charge roll while the app rolls', 'Wand of Web', item_charges=7, last_charge_roll=5)
    emptied = use(p2, 200, 'spends all 7', 'Wand of Web', item_charges=7)
    expect('its last charge: a d20 and what a 1 does', (1 <= (emptied.get('last_charge_roll') or 0) <= 20,
                                                        (emptied.get('last_charge') or '').startswith('On a 1')),
           (True, True))

    print('items: casting from a wand')
    cast = dict(type='spell.cast', character_id=cora, spell_id=fireball.get('spell_id'), level=3,
                item_id=ids['Wand of Fireballs'])
    play(p2, 422, 'casts from it with a slot', slot='slot', **cast)
    play(p2, 409, 'casts from it with 8 charges', item_charges=8, **cast)
    fired = play(p2, 200, 'casts Fireball from it', item_charges=1, **cast).get('item') or {}
    expect('6 of 7 left', fired.get('charges_left'), 6)

    print('items: recharging at dawn')
    table(dm, 200, 'sets 04:00 exactly', type='clock.set', day=1, minute=240, exact=True)
    table(dm, 200, 'moves on to 06:00', type='clock.set', minute=360)
    recharged = ((got(s_p2, 'her items recharge', typed('items.recharged', character_id=cora)) or {}).get('data') or {}).get('payload') or {}
    back = {i['name']: i for i in recharged.get('items', [])}
    expect('both wands, by their dice, within what was used',
           (sorted(back), 2 <= (back.get('Wand of Web', {}).get('regained') or 0) <= 7,
            back.get('Wand of Fireballs', {}).get('regained')),
           (['Wand of Fireballs', 'Wand of Web'], True, 1))
    not_got(s_p1, 'the other player isn\'t told', typed('items.recharged'))
    table(dm, 200, 'a DM undoes the recharge', type='item.undo', undo_id=recharged.get('undo_id'))
    expect('both empty again', (item_of('Wand of Web').get('charges_used'), item_of('Wand of Fireballs').get('charges_used')),
           (7, 1))
    status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'lets players roll their own', {'settings': {'play': {'dice': 'players'}}})
    table(dm, 200, 'moves on to the next dawn', type='clock.set', day=2, minute=300, exact=False)
    waiting = ((got(s_p2, 'her recharges wait', typed('items.recharged', character_id=cora)) or {}).get('data') or {}).get('payload') or {}
    expect('each waits for her roll', [i.get('pending') for i in waiting.get('items', [])], [True, True])
    expect('the lists say so', item_of('Wand of Web').get('recharge_pending'), True)
    recharge = dict(type='item.recharge', character_id=cora, character_item_id=ids['Wand of Web'])
    table(p1, 403, 'rolls her recharge', **recharge)
    table(p2, 422, 'enters a 7 on a d6', rolled=[7], **recharge)
    table(p2, 422, 'enters two dice for 1d6 + 1', rolled=[3, 4], **recharge)
    rolled = table(p2, 200, 'enters a 4', rolled=[4], **recharge).get('item') or {}
    expect('4 + 1 back: 5 of 7', (rolled.get('regained'), rolled.get('charges_left'), bool(item_of('Wand of Web').get('recharge_pending'))),
           (5, 5, False))
    table(p2, 409, 'rolls it again', **recharge)
    lucky = table(p2, 200, 'lets the app roll the other', type='item.recharge', character_id=cora,
                  character_item_id=ids['Wand of Fireballs']).get('item') or {}
    expect('all of its 1 back', (lucky.get('regained'), lucky.get('charges_left')), (1, 7))
    status(dm, 'PATCH', f'/campaigns/{cid}', 200, 'lets the app roll again', {'settings': {'play': {'dice': 'app'}}})
    table(dm, 200, 'puts the clock back', type='clock.set', day=1, minute=420, exact=False)
    status(p2, 'DELETE', f'/campaigns/{cid}/characters/{cora}', 200, 'takes Cora out of the campaign')
    status(p2, 'DELETE', f'/characters/{cora}', 200, 'deletes Cora')
