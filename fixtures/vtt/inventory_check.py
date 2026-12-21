"""Group inventory (docs/vtt/lld-dnd.md, "Group inventory"), for table_check.py: items and coins moved between
characters and the party's stash, all of a stack or some, stacks merging; who may give away what; an item with charges
moving whole with its charges; the DMs' pins, quest items and hidden holders; splitting the stash's coins with the
rest left in it; and every change on the campaign's own stream, heard on the other pod, never on the table's. Run with
dm and p1 on pod A and p2 on pod B; it makes its own two characters and takes them away again.
"""
from checklib import Stream, expect, got, not_got, status

INVENTORY = 'inventory.changed'


def changed(**want):
    def match(e):
        if e.get('event') != INVENTORY:
            return False
        return all((e['data'] or {}).get(k) == v for k, v in want.items())
    return match


def check_inventory(ctx, dm, p2, p1, s_dm):
    """dm and p1 on pod A, p2 on pod B; s_dm: the DM's table stream"""
    cid = ctx['campaign_id']

    def catalog(entity, name, year=2024):
        found = dm.call('GET', f'/{entity}/query?name={name.replace(" ", "%20")}&fields=id,name,dnd_version_year&limit=20')[1]
        rows = [e for e in (found or {}).get('entities', []) if e['name'] == name]
        return next((e for e in rows if e.get('dnd_version_year') == year), rows[0] if rows else None)
    potion, wand = catalog('items', 'Potion of Healing'), catalog('items', 'Wand of Web')
    if not (potion and wand):
        print('inventory: skipped (no Potion of Healing or Wand of Web in the catalog)')
        return
    inv = f'/campaigns/{cid}/inventory'
    feed = Stream(dm, cid, path=f'/campaigns/{cid}/events')

    def inventory(user=p1):
        return user.call('GET', inv)[1] or {}

    def items_of(character, user=p2):
        return {i.get('item_name') or i.get('custom_name'): i
                for i in (user.call('GET', f'/characters/{character}')[1] or {}).get('items', [])}

    def stash(user=p1):
        return {i.get('item_name') or i.get('custom_name'): i for i in inventory(user).get('items', [])}

    print('inventory: two characters, a potion stack and a wand')
    bryn = status(p2, 'POST', '/characters', 200, 'creates Bryn', {'name': 'Inventory check: Bryn', 'campaign_id': cid})['id']
    cass = status(p1, 'POST', '/characters', 200, 'creates Cass', {'name': 'Inventory check: Cass', 'campaign_id': cid})['id']
    status(p2, 'POST', f'/characters/{bryn}/items', 200, 'gives Bryn 3 potions', {'item_id': potion['id'], 'quantity': 3})
    status(p2, 'POST', f'/characters/{bryn}/items', 200, 'and a wand', {'item_id': wand['id']})
    seen = {c['id']: c['can_edit'] for c in inventory().get('characters', [])}
    expect('p1 may give away Cass\'s things, not Bryn\'s', (seen.get(cass), seen.get(bryn)), (True, False))

    print('inventory: moves')
    potions = items_of(bryn)['Potion of Healing']
    status(p2, 'POST', f'{inv}/moves', 200, 'puts 2 potions in the stash',
           {'item_id': potions['id'], 'from': bryn, 'to': 'stash', 'quantity': 2})
    expect('2 in the stash, 1 left on Bryn', (stash().get('Potion of Healing', {}).get('quantity'),
                                             items_of(bryn).get('Potion of Healing', {}).get('quantity')), (2, 1))
    got(feed, 'the move, from the other pod', changed(kind='item.moved',
        message='Inventory check: Bryn put 2 × Potion of Healing in the stash'))
    not_got(s_dm, 'it on the table\'s stream', lambda e: e.get('event') == INVENTORY)
    status(p2, 'POST', f'{inv}/moves', 200, 'puts the last one in', {'item_id': potions['id'], 'from': bryn, 'to': 'stash'})
    expect('one stack of 3, none on Bryn', (stash().get('Potion of Healing', {}).get('quantity'),
                                           'Potion of Healing' in items_of(bryn)), (3, False))
    the_wand = items_of(bryn)['Wand of Web']
    status(p1, 'POST', f'{inv}/moves', 403, 'gives away Bryn\'s wand', {'item_id': the_wand['id'], 'from': bryn, 'to': cass})
    status(p1, 'POST', f'{inv}/moves', 200, 'takes a potion for Cass',
           {'item_id': stash()['Potion of Healing']['id'], 'from': 'stash', 'to': cass, 'quantity': 1})
    expect('Cass has 1, the stash 2', (items_of(cass, p1).get('Potion of Healing', {}).get('quantity'),
                                      stash().get('Potion of Healing', {}).get('quantity')), (1, 2))
    status(p1, 'POST', f'{inv}/moves', 422, 'moves 5 of 2', {'item_id': stash()['Potion of Healing']['id'],
                                                            'from': 'stash', 'to': cass, 'quantity': 5})
    status(p2, 'PATCH', f'/characters/{bryn}/items/{the_wand["id"]}', 200, 'attunes and spends 2 charges',
           {'attuned': True, 'charges_used': 2})
    status(p2, 'POST', f'{inv}/moves', 200, 'gives Cass the wand', {'item_id': the_wand['id'], 'from': bryn, 'to': cass})
    cass_wand = items_of(cass, p1).get('Wand of Web', {})
    expect('the same wand, its charges with it, not attuned', (cass_wand.get('id'), cass_wand.get('charges_used'),
                                                             cass_wand.get('attuned')), (the_wand['id'], 2, False))

    for n in (1, 2):
        added = status(p2, 'POST', f'/characters/{bryn}/items', 200, f'gives Bryn unspent wand {n}', {'item_id': wand['id']})
        fresh = [i for i in (added or {}).get('items', []) if i.get('item_name') == 'Wand of Web']
        status(p2, 'POST', f'{inv}/moves', 200, f'puts wand {n} in the stash', {'item_id': fresh[0]['id'], 'from': bryn, 'to': 'stash'})
    wands = [i for i in inventory().get('items', []) if i.get('item_name') == 'Wand of Web']
    expect('two wands, each its own (charges never stack)', [w['quantity'] for w in wands], [1, 1])

    print('inventory: pins and quest items')
    status(p1, 'PATCH', f'/characters/{cass}/items/{the_wand["id"]}', 403, 'pins the wand', {'pinned': True})
    status(dm, 'PATCH', f'/characters/{cass}/items/{the_wand["id"]}', 200, 'pins the wand to Cass', {'pinned': True})
    refused = p1.call('POST', f'{inv}/moves', {'item_id': the_wand['id'], 'from': cass, 'to': 'stash'})
    expect('moving it says why not', (refused[0], 'Pinned by the DM' in str((refused[1] or {}).get('detail'))), (409, True))
    status(p1, 'DELETE', f'/characters/{cass}/items/{the_wand["id"]}', 409, 'drops the pinned wand')
    status(p2, 'POST', f'{inv}/items', 403, 'puts in a quest item', {'custom_name': 'Orb of Ages', 'quest': True})
    status(dm, 'POST', f'{inv}/items', 200, 'puts the Orb of Ages in the stash as a quest item',
           {'custom_name': 'Orb of Ages', 'quest': True})
    orb = stash()['Orb of Ages']
    status(dm, 'POST', f'{inv}/moves', 200, 'gives Bryn the orb', {'item_id': orb['id'], 'from': 'stash', 'to': bryn})
    bryn_orb = items_of(bryn).get('Orb of Ages', {})
    status(dm, 'PATCH', f'/characters/{bryn}/items/{bryn_orb.get("id")}', 200, 'hides who holds it', {'holder_hidden': True})

    def quest(user):
        return next((q for q in inventory(user).get('quest_items', []) if q['name'] == 'Orb of Ages'), {})
    expect('p1 sees the orb, not who has it', (quest(p1).get('held_by'), 'character_id' in quest(p1)), ('hidden', False))
    expect('Bryn\'s player and the DM see Bryn', (quest(p2).get('character_id'), quest(dm).get('character_id'),
                                                 quest(dm).get('holder_hidden')), (bryn, bryn, True))
    status(dm, 'POST', f'{inv}/moves', 200, 'moves the orb to Cass', {'item_id': bryn_orb.get('id'), 'from': bryn, 'to': cass})
    expect('its move doesn\'t say who', bool(got(feed, 'the orb\'s move', changed(kind='item.moved', message=None)) or {}),
           True)

    print('inventory: coins')
    status(p2, 'PATCH', f'/characters/{bryn}', 200, 'gives Bryn 100 gp', {'currency': {'gp': 100}})
    status(p2, 'POST', f'{inv}/coins', 409, 'puts 200 gp in', {'from': bryn, 'to': 'stash', 'currency': {'gp': 200}})
    status(p1, 'POST', f'{inv}/coins', 403, 'takes Bryn\'s gold', {'from': bryn, 'to': cass, 'currency': {'gp': 10}})
    status(p2, 'POST', f'{inv}/coins', 200, 'puts 90 gp in the stash', {'from': bryn, 'to': 'stash', 'currency': {'gp': 90}})
    expect('90 gp in the stash', inventory().get('currency', {}).get('gp'), 90)
    status(p1, 'POST', f'{inv}/split', 409, 'shares 100 gp', {'shares': [{'character_id': bryn, 'currency': {'gp': 50}},
                                                                       {'character_id': cass, 'currency': {'gp': 50}}]})
    status(p1, 'POST', f'{inv}/split', 200, 'shares 85 gp, 45 and 40',
           {'shares': [{'character_id': bryn, 'currency': {'gp': 45}}, {'character_id': cass, 'currency': {'gp': 40}}]})
    coins = {c: (user.call('GET', f'/characters/{c}')[1] or {}).get('currency', {}).get('gp')
             for user, c in ((p2, bryn), (p1, cass))}
    expect('Bryn 55, Cass 40, 5 left in the stash', (coins[bryn], coins[cass], inventory().get('currency', {}).get('gp')),
           (55, 40, 5))
    got(feed, 'the split', changed(kind='coins.split', message='85 gp shared among 2 characters'))
    feed.close()
    status(dm, 'PATCH', f'/characters/{cass}/items/{the_wand["id"]}', 200, 'unpins the wand', {'pinned': False})
    for user, character, name in ((p2, bryn, 'Bryn'), (p1, cass, 'Cass')):
        status(user, 'DELETE', f'/campaigns/{cid}/characters/{character}', 200, f'takes {name} out of the campaign')
        status(user, 'DELETE', f'/characters/{character}', 200, f'deletes {name}')
