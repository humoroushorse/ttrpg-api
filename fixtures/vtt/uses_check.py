"""Limited uses and items (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"), for table_check.py: the
sheet's and the table's lists with a class resource, a feature pointing at it, and items by what using them takes;
use.set within the resource's count, only for the DMs and its player; rests giving uses back (a short one one Rage, a
long one all); an item's charges, read from its text and set on the inventory; a character in no campaign seeing its
totals only. Run with dm, p2 and p1 on scene_id; it makes its own barbarian and takes her away again.
"""
from checklib import expect, status


def check_uses(ctx, dm, p2, p1, command):
    """dm and p1 on pod A, p2 on pod B"""
    vtt, sid, cid = ctx['vtt'], ctx['scene_id'], ctx['campaign_id']

    def catalog(entity, name, year=2024):
        found = dm.call('GET', f'/{entity}/query?name={name.replace(" ", "%20")}&fields=id,name,dnd_version_year&limit=20')[1]
        rows = [e for e in (found or {}).get('entities', []) if e['name'] == name]
        return next((e for e in rows if e.get('dnd_version_year') == year), rows[0] if rows else None)
    barbarian, human = catalog('classes', 'Barbarian'), catalog('species', 'Human')
    potion, wand = catalog('items', 'Potion of Healing'), catalog('items', 'Wand of Web')
    if not (barbarian and human and potion and wand):
        print('uses: skipped (no Barbarian, Human, Potion of Healing or Wand of Web in the catalog)')
        return

    def play(user, want, label, **body):
        return command(user, want, label, scene_id=sid, **body) or {}
    print('uses: a 3rd-level human barbarian with a potion and a wand')
    bryn = status(p2, 'POST', '/characters', 200, 'creates Bryn',
                  {'name': 'Uses check: Bryn', 'campaign_id': cid, 'current_level': 3})['id']
    for level in (1, 2, 3):
        status(p2, 'PUT', f'/characters/{bryn}/levels/{level}', 200, f'plans barbarian level {level}',
               {'class_id': barbarian['id'], 'hp_method': 'average'})
    status(p2, 'POST', f'/characters/{bryn}/choices', 200, 'makes her human',
           {'level': 1, 'kind': 'species', 'slot': 'origin:species', 'species_id': human['id']})
    status(p2, 'POST', f'/characters/{bryn}/items', 200, 'gives her a potion', {'item_id': potion['id']})
    detail = status(p2, 'POST', f'/characters/{bryn}/items', 200, 'and a wand', {'item_id': wand['id']})
    items = {i.get('item_name'): i for i in (detail or {}).get('items', [])}
    the_wand = items.get('Wand of Web') or {}
    expect('the wand\'s tags and charges', (the_wand.get('rarity'), the_wand.get('requires_attunement'),
                                             the_wand.get('charges_max'), the_wand.get('charges_used')),
           ('uncommon', True, 7, 0))
    expect('the potion has no charges', 'charges_max' in (items.get('Potion of Healing') or {}), False)

    def sheet(user=p2):
        return user.call('GET', f'/characters/{bryn}/actions')[1] or {}

    def uses(lists):
        return {u['key']: u for u in lists.get('limited_uses', [])}

    def entries(lists):
        return {a['key']: a for a in lists.get('actions', [])}
    lists = sheet()
    rages = uses(lists).get('resource:rages') or {}
    expect('Rage: 3, one back on a short rest, from her campaign', (rages.get('max'), rages.get('used'),
                                                                   rages.get('short_rest_regains'), lists.get('campaign_id')),
           (3, 0, 'one', cid))
    dash = entries(lists).get('action:dash') or {}
    expect('Dash says what it does, with its rules text',
           ((dash.get('detail') or '').startswith('When you take the Dash action'), bool(dash.get('rules_html'))),
           (True, True))
    rage = next((a for a in lists.get('actions', []) if a['name'] == 'Rage'), {})
    expect('the Rage feature a bonus action, spending Rages', (rage.get('uses'), rage.get('limited_key')),
           ('bonus_action', 'resource:rages'))
    potion_entry = next((a for a in lists.get('actions', []) if a['name'] == 'Potion of Healing'), {})
    expect('the potion a bonus action', (potion_entry.get('kind'), potion_entry.get('uses')), ('item', 'bonus_action'))
    expect('the wand left out until attuned', any(a['name'] == 'Wand of Web' for a in lists.get('actions', [])), False)
    status(p2, 'PATCH', f'/characters/{bryn}/items/{the_wand.get("id")}', 200, 'attunes to the wand', {'attuned': True})
    wand_entry = next((a for a in sheet().get('actions', []) if a['name'] == 'Wand of Web'), {})
    expect('the wand an action, 7 charges', (wand_entry.get('uses'), (wand_entry.get('item') or {}).get('charges_max')),
           ('action', 7))
    table = p2.call('GET', f'{vtt}/characters/{bryn}/actions')[1] or {}
    expect('the table\'s lists have them too', ('resource:rages' in uses(table), entries(table).get(wand_entry.get('key'), {}).get('kind')),
           (True, 'item'))
    print('uses: spending and resting')
    play(p2, 200, 'rages twice', type='use.set', character_id=bryn, use_key='resource:rages', used=2)
    expect('2 of 3 used, on the sheet and the card', (uses(sheet()).get('resource:rages', {}).get('used'),
           ((p2.call('GET', f'{vtt}/characters/{bryn}')[1] or {}).get('health') or {}).get('uses_used')),
           (2, {'resource:rages': 2}))
    play(p2, 422, 'rages a fourth time', type='use.set', character_id=bryn, use_key='resource:rages', used=4)
    play(p2, 422, 'spends a use she doesn\'t have', type='use.set', character_id=bryn, use_key='resource:ki', used=1)
    play(p2, 422, 'names a made-up key', type='use.set', character_id=bryn, use_key='Rage!', used=1)
    play(p1, 403, 'spends her Rages', type='use.set', character_id=bryn, use_key='resource:rages', used=3)
    expect('the DM sees them used', (uses(sheet(dm)).get('resource:rages', {}).get('used'), sheet(dm).get('campaign_id')),
           (2, cid))
    expect('another player can\'t read her sheet (the party\'s sheets aren\'t shared)',
           p1.call('GET', f'/characters/{bryn}/actions')[0] in (403, 404), True)
    play(p2, 200, 'takes a short rest', type='rest', rest='short', character_ids=[bryn])
    expect('one Rage back', uses(sheet()).get('resource:rages', {}).get('used'), 1)
    play(dm, 200, 'gives her a long rest', type='rest', rest='long', character_ids=[bryn])
    expect('every Rage back', uses(sheet()).get('resource:rages', {}).get('used'), 0)
    print('uses: charges')
    after = status(p2, 'PATCH', f'/characters/{bryn}/items/{the_wand.get("id")}', 200, 'spends 3 charges',
                   {'charges_used': 3})
    expect('3 of 7 used', next((i.get('charges_used') for i in (after or {}).get('items', [])
                                if i['id'] == the_wand.get('id')), None), 3)
    expect('the wand\'s entry says so', next(((a.get('item') or {}).get('charges_used') for a in sheet().get('actions', [])
                                              if a['name'] == 'Wand of Web'), None), 3)
    status(p2, 'PATCH', f'/characters/{bryn}/items/{the_wand.get("id")}', 422, 'spends 8', {'charges_used': 8})
    potion_id = (items.get('Potion of Healing') or {}).get('id')
    status(p2, 'PATCH', f'/characters/{bryn}/items/{potion_id}', 422, 'spends a potion\'s charge', {'charges_used': 1})
    status(p1, 'PATCH', f'/characters/{bryn}/items/{the_wand.get("id")}', 403, 'spends her charges', {'charges_used': 0})
    print('uses: no campaign')
    solo = status(p2, 'POST', '/characters', 200, 'creates Solo, in no campaign',
                  {'name': 'Uses check: Solo', 'current_level': 3})['id']
    for level in (1, 2, 3):
        status(p2, 'PUT', f'/characters/{solo}/levels/{level}', 200, f'plans barbarian level {level}',
               {'class_id': barbarian['id'], 'hp_method': 'average'})
    alone = p2.call('GET', f'/characters/{solo}/actions')[1] or {}
    expect('her totals only', (alone.get('campaign_id'), uses(alone).get('resource:rages', {}).get('max')), (None, 3))
    status(p2, 'DELETE', f'/characters/{solo}', 200, 'deletes Solo')
    status(p2, 'DELETE', f'/campaigns/{cid}/characters/{bryn}', 200, 'takes Bryn out of the campaign')
    status(p2, 'DELETE', f'/characters/{bryn}', 200, 'deletes Bryn')
