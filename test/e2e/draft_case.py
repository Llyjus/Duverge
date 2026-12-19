"""Gateway-only draft cases for an isolated GAME_DRAFT_ENABLED=true stack."""
import json
import urllib.request
import secrets
import socket
import time


def run(api, stack):
    cases = []
    for kind, mode, groups in (
        ('custom', 'solo', [[0, 1]]),
        ('custom', 'duo', [[0, 1, 2, 3]]),
        ('match', 'duo', [[0, 1, 2], [3]]),
        ('ranked', 'duo', [[0, 1], [2, 3]]),
    ):
        cases.append(_play(api, stack, kind, mode, groups))
    return cases


def _play(api, stack, kind, mode, groups):
    check = api.check
    count = sum(map(len, groups))
    names = ['draft' + secrets.token_hex(5) for _ in range(count)]
    tokens, clients = [], []

    def connect(token):
        conn = stack.enter_context(socket.create_connection(('127.0.0.1', api.tcp), timeout=8))
        api.send(conn, 'auth', token=token)
        return conn, api.receive(conn, 'response')

    for name in names:
        creds = dict(accountId=name, password=secrets.token_hex(12))
        check(api.post('/login', dict(type='register', **creds))['success'], 'draft registration')
        tokens.append(api.post('/login', dict(type='login', **creds))['accessToken'])
    for token in tokens:
        clients.append(connect(token)[0])

    def room_call(index, operation, room_id, **fields):
        return api.post('/room/room', dict(type=operation, roomId=room_id, **fields), tokens[index])

    parties = {}
    for group in groups:
        host = group[0]
        create = dict(type='createRoom', room_type=kind, game_mode=mode)
        if mode == 'duo':
            create['team_id'] = 1
        party = api.post('/room/user', create, tokens[host])['roomId']
        for index in group[1:]:
            team = dict(team_id=1 if kind == 'ranked' else index // 2 + 1) if mode == 'duo' else {}
            check(room_call(index, 'joinRoom', party, **team)['result'], 'draft join room')
        for index in group:
            parties[index] = party
            ready = dict(type='setPreparation', roomId=party, targetStatus=True)
            check(api.post('/room/userPreparation', ready, tokens[index])['status'], 'draft ready')
        result = room_call(host, 'startGame', party)
        if group != groups[-1]:
            check(result.get('searching') and not result.get('gameInstanceId'), result)

    check('gameInstanceId' in result, (kind, result))
    match = result['gameInstanceId']
    check(match and not result.get('searching'), result)
    room = party
    if kind != 'custom':
        for index, original in parties.items():
            info = room_call(index, 'getRoomInfo', original)
            check(info['game_instance_id'] == match and len(info['user_ids']) == count, info)
            if index == 0:
                room = info['active_room_id']
            check(room and info['active_room_id'] == room, info)

    seats = {}
    theme = None
    heroes = [''] * count
    sequences = [0] * count
    ready = [False] * count
    turn, revision = 0, 1

    def check_draft(state):
        check(state['type'] == 'draftState' and state['revision'] == revision
              and state['phase'] == ('heroes' if turn < count else 'loadouts')
              and state['mode'] == mode and state['seats'] == count and state['turn'] == turn
              and state['heroes'] == heroes and state['sequences'] == sequences
              and state['ready'] == ready and (state['map_theme'], state['map_theme_zh']) == theme,
              state)
        check(not any(name in str(state) for name in names), 'draft disclosed account ID')

    for index in reversed(range(count)):
        conn = clients[index]
        api.send(conn, 'game', type='playerJoin', room_id=room, private_updates=True)
        reply = api.receive(conn, 'joinResponse')
        check(reply['accepted'] and reply['instance_id'] == match, reply)
        state = reply['state']
        if theme is None:
            theme = state['map_theme'], state['map_theme_zh']
            check(all(theme), 'missing map theme')
        check_draft(state)
        seat = state['seat']
        check(seat in range(count) and seat not in seats, state)
        seats[seat] = index

    def reconnect(seat):
        index = seats[seat]
        old = clients[index]
        conn, auth = connect(tokens[index])
        clients[index] = conn
        old.close()
        check(auth['instance_id'] == match and auth['room_id'] == room, auth)
        api.send(conn, 'game', type='playerReconnect', room_id=room, instance_id=match,
                 private_updates=True)
        reply = api.receive(conn, 'reconnectResponse')
        check(reply['accepted'] and reply['instance_id'] == match, reply)
        return reply['state']

    def action(seat, sequence, operation, payload, accepted=True, broadcast=False):
        index = seats[seat]
        api.send(clients[index], 'game', type='playerAction', instance_id=match, room_id=room,
                 sequence=sequence, action_type=operation, payload=payload)
        snapshots = []
        for j in (range(count) if broadcast else [index]):
            pending = {'gameStateUpdate'} if broadcast else set()
            if index == j:
                pending.add('actionResponse')
            deadline = time.monotonic() + 10
            while pending:
                check(time.monotonic() < deadline, (operation, j, pending))
                frame = api.read_frame(clients[j])
                check(frame['type'] == 'game', frame)
                data = frame['data']
                check(data['instance_id'] == match, data)
                if data['type'] not in pending:
                    continue
                if data['type'] == 'gameStateUpdate' and operation == 'move':
                    # Reconnect can enqueue a snapshot before the new move.
                    if data['state']['players'][names[index]]['sequence'] < sequence:
                        continue
                pending.remove(data['type'])
                if data['type'] == 'actionResponse':
                    check(data['sequence'] == sequence and data['accepted'] == accepted, data)
                else:
                    snapshots.append(data['state'])
        if broadcast:
            check(all(s == snapshots[0] for s in snapshots), 'draft broadcasts diverged')
            return snapshots[0]

    action(1, 1, 'pickHero', dict(hero='hero-1'), accepted=False)
    for seat in range(count):
        if seat:
            action(seat, 1, 'pickHero', dict(hero=heroes[0]), accepted=False)
        heroes[seat] = f'hero-{seat + 1}'
        sequences[seat] = 1
        revision += 1
        check_draft(action(seat, 1, 'pickHero', dict(hero=heroes[seat]), broadcast=True))
        sequences[seat] = 2
        revision += 1
        turn += 1
        check_draft(action(seat, 2, 'confirmHero', {}, broadcast=True))

    for seat in range(count):
        units = [0, 1, 2, 3, (4, 5, 18, 21)[seat], 6, 7, 8, 9, 10, 12, 13, 14, 15, 16]
        ids = [heroes[seat]] + [f'unit-{unit}' for unit in units]
        if seat == 0:
            action(seat, 3, 'submitLoadout', dict(templateIds=[heroes[1]] + ids[1:]), accepted=False)
        payload = dict(templateIds=ids)
        if seat == 0:
            slot = dict(name='fixture', ids=[seat+1] + units)
            body = json.dumps(dict(revision=0, book=dict(active=0, slots=[slot]*10))).encode()
            request = urllib.request.Request(api.base+'/profile/squads', body,
                {'Content-Type': 'application/json', 'Authorization': 'Bearer '+tokens[seats[seat]]},
                method='PUT')
            with urllib.request.urlopen(request, timeout=8) as response:
                payload = dict(slot=0, revision=json.load(response)['revision'])
        state = action(seat, 3, 'submitLoadout', payload, broadcast=True)
        ready[seat] = True
        sequences[seat] = 3
        if seat + 1 < count:
            revision += 1
            check_draft(state)
            if seat == 0:
                resumed = reconnect(seat)
                check(resumed['seat'] == seat, resumed)
                check_draft(resumed)

    check(set(state['players']) == set(names)
          and all(p['sequence'] == 3 for p in state['players'].values()), state)
    resumed = reconnect(0)
    check(resumed['players'] == state['players'], 'loadout sequence lost on reconnect')
    action(0, 3, 'move', dict(dx=1), accepted=False)
    moved = action(0, 4, 'move', dict(dx=1), broadcast=True)
    actor = moved['players'][names[seats[0]]]
    check(actor['x'] == 1 and actor['sequence'] == 4, actor)
    action(0, 5, 'recruit', dict(template_id='unit-0', quantity=1))
    print('PASS draft', kind, mode, count, 'seats, loadouts, reconnect, move and recruit', flush=True)

    order = [seats[seat] for seat in range(count)]
    return dict(match=match, room=room, names=[names[i] for i in order],
                tokens=[tokens[i] for i in order])
