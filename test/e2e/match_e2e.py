"""Disposable six-service Docker test. Run with python3 test/e2e/match_e2e.py."""
import argparse
import tempfile
import sys
import json
import os
from pathlib import Path
import secrets
import select
import socket
import struct
import subprocess
import time
import urllib.error
import urllib.request
from contextlib import ExitStack

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'scripts'))
from service_certs import generate

PROJECT = 'duverge-match-' + secrets.token_hex(5)
FILE = Path(__file__).resolve().with_name('compose.match.yml')
ENV = dict(os.environ, TEST_PASSWORD=secrets.token_hex(16),
           TEST_ROOT_PASSWORD=secrets.token_hex(16), TEST_JWT=secrets.token_hex(32))


def compose(*args, capture=False):
    cmd = ['docker', 'compose', '--env-file', '/dev/null', '-p', PROJECT, '-f', str(FILE)]
    return subprocess.run(cmd + list(args), env=ENV, check=True, text=True,
                          stdout=subprocess.PIPE if capture else None).stdout


def check(ok, detail):
    if not ok:
        raise RuntimeError(detail)


def port(number):
    return int(compose('port', 'gateway', str(number), capture=True).strip().split(':')[-1])


def redis_get(key):
    return compose('exec', '-T', 'redis', 'redis-cli', '--raw', 'GET', key, capture=True).strip()


def post(path, data, token=None, expected=200):
    req = urllib.request.Request(base + path, json.dumps(data).encode(),
                                 {'Content-Type': 'application/json'})
    if token:
        req.add_header('Authorization', 'Bearer ' + token)
    try:
        with urllib.request.urlopen(req, timeout=12) as res:
            check(res.status == expected, f'{path} expected {expected}, got {res.status}')
            return json.load(res)
    except urllib.error.HTTPError as err:
        if err.code != expected:
            raise RuntimeError(f'{path} {data.get("type","")} HTTP {err.code}: {err.read(160)!r}') from err


def send(conn, kind, **fields):
    body = json.dumps(dict(version="1.0", type=kind, data=fields)).encode()
    conn.sendall(struct.pack('!I', len(body)) + body)


def read_frame(conn):
    def read(n):
        buf = bytearray()
        while len(buf) < n:
            part = conn.recv(n - len(buf))
            check(part, 'unexpected TCP EOF')
            buf.extend(part)
        return buf
    n, = struct.unpack('!I', read(4))
    check(0 < n <= 65536, 'invalid frame size')
    return json.loads(read(n))


def receive(conn, kind):
    msg = read_frame(conn)
    if kind == 'error':
        check(not msg['success'], msg)
        return msg['data']['error_code']
    if kind == 'chat':
        check(msg['type'] == 'chat', msg)
        return msg['data']
    if kind == 'response':
        check(msg['type'] == kind and msg['success'], msg)
        return msg.get('data')
    data = msg['data']
    check(msg['type'] == 'game' and data['type'] == kind, (kind, msg))
    return data


def queue_case(names, tokens, clients):
    groups = {'match': [[0, 1, 2], [3]], 'league': [[0, 1], [2, 3]], 'ranked': [[0, 1], [2, 3]]}
    rooms = []
    for group in groups[args.queue]:
        host = group[0]
        room = post('/room/user', dict(type='createRoom', room_type=args.queue,
                    game_mode='duo', team_id=1), tokens[host])['roomId']
        rooms.append(room)
        for index in group[1:]:
            if args.queue == 'league':
                check(post('/room/room', dict(type='inviteTeammate', roomId=room,
                           target_id=names[index]), tokens[host])['result'], 'invite')
            check(post('/room/room', dict(type='joinRoom', roomId=room,
                       team_id=2 if args.queue == 'match' and index == 2 else 1),
                       tokens[index])['result'], 'join party')
        for index in group:
            check(post('/room/userPreparation', dict(type='setPreparation', roomId=room,
                       targetStatus=True), tokens[index])['status'], 'ready')
        result = post('/room/room', dict(type='startGame', roomId=room), tokens[host])
        if host == 0:
            check(result.get('searching') and not result.get('gameInstanceId'), result)
    match = result['gameInstanceId']
    for index, conn in enumerate(clients):
        original = rooms[0] if index in groups[args.queue][0] else rooms[1]
        info = post('/room/room', dict(type='getRoomInfo', roomId=original), tokens[index])
        check(info['game_instance_id'] == match and len(info['user_ids']) == 4, info)
        send(conn, 'game', type='playerJoin', room_id=info['active_room_id'], private_updates=True)
        check(receive(conn, 'joinResponse')['accepted'], 'join denied')
        while True:
            data = read_frame(conn)['data']
            if data['type'] == 'privateStateUpdate':
                check(data['state']['view']['teammate_id'] == names[index ^ 1], data)
                break
    print('PASS', args.queue, 'queue, active room lookup, four authenticated seats and teams', flush=True)


def play(stack, recovery=False, memory_crash=False, recruitment=False):
    names = ['player' + secrets.token_hex(5) for _ in range(4 if args.duo or args.queue else 2)]
    tokens, clients = [], []
    for name in names:
        creds = dict(accountId=name, password=secrets.token_hex(12))
        check(post('/login', dict(type='register', **creds))['success'], 'register')
        token = post('/login', dict(type='login', **creds))['accessToken']
        tokens.append(token)
        conn = stack.enter_context(socket.create_connection(('127.0.0.1', tcp), timeout=8))
        send(conn, 'auth', token=token)
        receive(conn, 'response')
        clients.append(conn)
    if args.queue:
        return queue_case(names, tokens, clients)
    room = post('/room/user', dict(type='createRoom'), tokens[0])['roomId']
    if args.duo:
        def change(index, action, **opts):
            check(post('/room/room', dict(type=action, roomId=room, **opts), tokens[index])['result'], action)
        change(0, 'setMode', game_mode='duo')
        for index in (1, 2, 3):
            change(index, 'joinRoom', team_id=index % 2 + 1)
        change(1, 'requestSwap', target_id=names[2])
        change(2, 'acceptSwap', target_id=names[1])
        info = post('/room/room', dict(type='getRoomInfo', roomId=room), tokens[0])
        check(info['teams'] == {name: j // 2 + 1 for j, name in enumerate(names)}, info)
        for token in tokens:
            check(post('/room/userPreparation', dict(type='setPreparation', roomId=room,
                       targetStatus=True), token)['status'], 'ready')
        match = post('/room/room', dict(type='startGame', roomId=room), tokens[0])['gameInstanceId']
        check(json.loads(redis_get('game_match:' + match))['DeadlineMS'] == 0, 'timed duo')
        for j in (3, 1, 2, 0):
            conn = clients[j]
            send(conn, 'game', type='playerJoin', room_id=room, private_updates=True)
            check(receive(conn, 'joinResponse')['accepted'], 'join denied')
            while True:
                data = read_frame(conn)['data']
                if data['type'] == 'privateStateUpdate':
                    view = data['state']['view']
                    check(not view['characters'] and view['recruitment']['balance'] == 2, view)
                    check(view['technology']['level'] == 0, 'incorrect starting technology')
                    check(view['teammate_id'] == names[j ^ 1] and view['game_mode'] == 'duo'
                          and not view['map_shared'] and view['team_id'] == 1 + j // 2, view)
                    break
        send(clients[0], 'game', type='playerAction', instance_id=match, room_id=room,
             action_type='spectate', sequence=1, payload=dict(target_id=names[1]))
        while True:
            data = read_frame(clients[0])['data']
            if data['type'] == 'actionResponse':
                check(not data['accepted'], 'active spectator')
                break
        for action, payload, expected in [('upgradeTechnology', {'level': 1}, False),
                                          ('useManaStone', {}, False),
                                          ('move', {'dx': 1}, True)]:
            send(clients[0], 'game', type='playerAction', instance_id=match, room_id=room,
                 action_type=action, sequence=1, payload=payload)
            while True:
                data = read_frame(clients[0])['data']
                if data['type'] == 'actionResponse':
                    check(data['accepted'] == expected, data)
                    break
        print('PASS private Lv.0 and rejected upgrades preserve action sequence', flush=True)
        for channel, target in [('private', {'to': names[1]}), ('private', {'to': names[2]}),
                                ('room', {'room_id': room})]:
            send(clients[0], 'chat', type=channel, data=dict(type='text', content='uncontacted', **target))
            while True:
                notice = read_frame(clients[0])
                if notice['type'] == 'game':
                    continue
                check(not notice['success'] and notice['data']['error_code'] == 'FORBIDDEN', notice)
                break
        print('PASS no pre-contact private chat or in-game room broadcast', flush=True)
        send(clients[0], 'game', type='playerAction', instance_id=match, room_id=room,
             action_type='recruit', sequence=2, payload=dict(template_id='military-1', quantity=1))
        pending = {'actionResponse', 'privateStateUpdate'}
        while pending:
            data = read_frame(clients[0])['data']
            if data['type'] == 'actionResponse':
                check(data['accepted'], data)
                pending.discard('actionResponse')
            elif data['type'] == 'privateStateUpdate':
                view = data['state']['view']
                if view['population']['military'] == 1:
                    check(view['recruitment']['dedicated']['military'] == 0, view)
                    pending.discard('privateStateUpdate')
        for action, payload in [('tradeCreate', dict(target=names[1], give=dict(military=['1']))),
                                ('auctionCreate', dict(give=dict(military=['1']))),
                                ('systemSell', dict(give=dict(military=['1'])))]:
            send(clients[0], 'game', type='playerAction', instance_id=match, room_id=room,
                 action_type=action, sequence=3, payload=payload)
            pending = {'actionResponse'}
            if action == 'systemSell':
                pending.update(['tradeResult', 'privateStateUpdate'])
            while pending:
                data = read_frame(clients[0])['data']
                kind = data['type']
                if kind not in pending:
                    continue
                if kind == 'actionResponse':
                    check(data['accepted'] == (action == 'systemSell'), data)
                elif kind == 'tradeResult':
                    result = data['state']['results'][-1]
                    check(result['price'] == 10 and result['status'] == 'sold', result)
                else:
                    view = data['state']['view']
                    if view['population']['military'] != 0:
                        continue
                    check(view['resources']['food'] == 310, view)
                pending.remove(kind)
        print('PASS blocked pre-contact offers and non-famine auctions, military sale credited 10 food', flush=True)
        print('PASS four authenticated users, frozen teams, no early vision or spectating', flush=True)
        return
    chat = dict(room_id=room, type='text', content='hello')
    send(clients[1], 'chat', type='room', data=chat)
    check(receive(clients[1], 'error') == 'FORBIDDEN', 'outsider accepted')
    check(post('/room/room', dict(type='joinRoom', roomId=room), tokens[1])['result'], 'join')
    send(clients[1], 'chat', type='room', data=chat)
    for c in clients:
        message = receive(c, 'chat')
        check(message['sender_id'] == names[1] and message['content'] == 'hello', message)
    receive(clients[1], 'response')
    print('PASS room authorization and broadcast', flush=True)
    print('PASS two real logins, TCP auth and room', room, flush=True)
    if recruitment:
        return recruitment_cases(room, names, tokens, clients)
    # These fault-injection cases test the legacy timer and incremental
    # admission. Only the disposable Redis fixture uses the old room schema.
    compose('exec', '-T', 'redis', 'redis-cli', 'EVAL',
            "local r=cjson.decode(redis.call('get',KEYS[1])); r.room_type=nil; r.game_mode=nil; "
            "redis.call('set',KEYS[1],cjson.encode(r))", '1', 'room:' + room)
    if recovery or memory_crash:
        return recovery_cases(room, names, tokens, clients, memory_crash)
    ids = set()
    for turn in (1, 2):
        for token in tokens:
            check(post('/room/userPreparation', dict(type='setPreparation', roomId=room,
                                                      targetStatus=True), token)['status'], 'ready')
        earliest_end = int(time.time()*1000) + 4900
        start = time.monotonic()
        match = post('/room/room', dict(type='startGame', roomId=room), tokens[0])['gameInstanceId']
        check(match and match not in ids, 'reused instance ID')
        ids.add(match)
        for token in (None, tokens[0]):
            post('/room/endGame', dict(type='endGame', roomId=room), token, expected=404)
        active = json.loads(redis_get('room:' + room))
        check(active['status']=='in_game' and active['gameInstanceId']==match, active)
        for index, conn in enumerate(clients):
            send(conn, 'game', type='playerJoin', room_id=room)
            reply = receive(conn, 'joinResponse')
            check(reply['accepted'] and reply['instance_id']==match, reply)
            state = receive(conn, 'gameStateUpdate')['state']
            check(state['ends_at_unix_ms'] >= earliest_end, 'unexpected match deadline')
            check(state['revision']==index+1 and state['players'][names[index]]['sequence']==0, state)
        check(receive(clients[0], 'gameStateUpdate')['state']==state, 'join sync')
        for index, conn in enumerate(clients):
            send(conn, 'game', type='playerAction', room_id=room, instance_id=match,
                 action_type='move', sequence=1, payload=dict(dx=1-index, dy=index))
            check(receive(conn, 'actionResponse')['accepted'], 'move')
            a,b = [receive(c, 'gameStateUpdate')['state'] for c in clients]
            check(a==b and a['revision']==3+index, (a,b))
            check(a['players'][names[index]]==dict(x=1-index,y=index,sequence=1), a)
        print('PASS round', turn, match, 'legacy 404, both moves and broadcasts', flush=True)
        time.sleep(max(0, start+4-time.monotonic()))
        check(json.loads(redis_get('room:'+room))['status']=='in_game', 'premature end')
        while time.monotonic()-start < 15:
            snapshot = json.loads(redis_get('room:'+room))
            if snapshot['status']=='waiting':
                break
            time.sleep(.25)
        check(snapshot['status']=='waiting' and not snapshot.get('gameInstanceId')
              and not snapshot.get('prepared') and set(snapshot['userIds'])==set(names), snapshot)
        check(redis_get('game_completion:game-completion:'+match)=='completed', 'completion marker')
        for user, conn in zip(names, clients):
            status = json.loads(redis_get('user_status:'+user))
            check(status['status']=='in_room' and status['room_id']==room, status)
            send(conn,'heartbeat')
            receive(conn,'response')
        for _ in range(12):
            logs = compose('logs','--no-color','game',capture=True)
            if any('game instance cleanup completed' in line and match in line for line in logs.splitlines()):
                break
            time.sleep(.2)
        else:
            raise RuntimeError('no Game cleanup ACK: '+logs[-1400:])
        print('PASS automatic completion, ACK, cleanup, room and players reset', flush=True)


    reconnect_cases(stack, room, names, tokens, clients)

def wait_room(room, condition, timeout=8):
    until = time.monotonic()+timeout
    while time.monotonic()<until:
        snapshot = json.loads(redis_get('room:'+room) or '{}')
        if condition(snapshot):
            return snapshot
        time.sleep(.1)
    raise RuntimeError(f'room transition timed out: {snapshot}')


def reconnect_cases(stack, room, names, tokens, clients):
    host, guest = names

    def login(index):
        c = stack.enter_context(socket.create_connection(('127.0.0.1', tcp), timeout=8))
        send(c, 'auth', token=tokens[index])
        return c, receive(c, 'response')

    # Replacing a live socket with the very same JWT must fence its late EOF.
    old = clients[1]
    clients[1], data = login(1)
    check(data['room_id']==room and not data['instance_id'], data)
    check(old.recv(1)==b'', 'previous session still alive')
    for token in tokens:
        check(post('/room/userPreparation', dict(type='setPreparation',roomId=room,
                                                 targetStatus=True),token)['status'],'ready')
    match = post('/room/room',dict(type='startGame',roomId=room),tokens[0])['gameInstanceId']
    for c in clients:
        send(c,'game',type='playerJoin',room_id=room)
        check(receive(c,'joinResponse')['accepted'],'join')
        receive(c,'gameStateUpdate')
    receive(clients[0],'gameStateUpdate')

    def move(c,n):
        send(c,'game',type='playerAction',room_id=room,instance_id=match,
             sequence=n,action_type='move',payload=dict(dx=1))
        return receive(c,'actionResponse')['accepted']

    check(move(clients[1],1),'first move')
    before = receive(clients[0],'gameStateUpdate')['state']
    receive(clients[1],'gameStateUpdate')
    clients[1].close()
    wait_room(room,lambda r: guest in r.get('disconnectedUserIds',[]))
    check(move(clients[0],1),'host move while peer is offline')
    latest = receive(clients[0],'gameStateUpdate')['state']
    clients[1], data = login(1)
    check(data==dict(room_id=room,instance_id=match),data)
    send(clients[1],'game',type='playerReconnect',room_id=room,instance_id=match)
    reply = receive(clients[1],'reconnectResponse')
    check(reply['accepted'] and reply['state']==latest,reply)
    check(latest['ends_at_unix_ms']==before['ends_at_unix_ms'],'timer reset')
    check(receive(clients[1],'gameStateUpdate')['state']==latest,'snapshot')
    check(not move(clients[1],1) and move(clients[1],2),'sequence not restored')
    states = [receive(c,'gameStateUpdate')['state'] for c in clients]
    check(states[0]==states[1] and states[0]['players'][guest]['x']==2,states)
    check(not json.loads(redis_get('room:'+room)).get('disconnectedUserIds'),'offline flag')
    print('PASS takeover, EOF, missed move recovery, original deadline, sequence and broadcast',flush=True)

    clients[0].close()
    wait_room(room,lambda r: host in r.get('disconnectedUserIds',[]))
    final=wait_room(room,lambda r:r.get('status')=='waiting')
    check(final['userIds']==[guest] and final['hosterId']==guest,final)
    check(not redis_get('user_status:'+host),'offline host not cleaned')
    print('PASS offline host cleanup and transfer at game end',flush=True)
    clients[0], data=login(0)
    check(not data,'stale membership restored')
    check(post('/room/room',dict(type='joinRoom',roomId=room),tokens[0])['result'],'rejoin')
    post('/room/userPreparation',dict(type='setPreparation',roomId=room,targetStatus=True),tokens[1])
    clients[1].close()
    final=wait_room(room,lambda r:r.get('userIds')==[host])
    check(final['hosterId']==host and not final.get('prepared'),final)
    print('PASS waiting-room host transfer and ready-list cleanup',flush=True)
    # No close or heartbeat: let the Gateway read deadline expire.
    wait_room(room, lambda r: not r, timeout=16)
    check(not redis_get('user_status:'+host), 'idle user still in room')
    print('PASS idle timeout, last player removed and room deleted', flush=True)



def recruitment_cases(room, names, tokens, clients):
    """Check opted-in views across two authenticated sockets and a real Game."""
    for token in tokens:
        check(post('/room/userPreparation', dict(type='setPreparation', roomId=room,
                                                  targetStatus=True), token)['status'], 'ready')
    match = post('/room/room', dict(type='startGame', roomId=room), tokens[0])['gameInstanceId']
    metadata = redis_get('game_match:' + match)
    check(json.loads(metadata)['DeadlineMS'] == 0, 'unlimited match acquired a deadline')
    preview = None
    for conn in clients:
        send(conn, 'game', type='mapPreview', room_id=room)
        reply = receive(conn, 'mapPreviewResponse')
        check(reply['accepted'] and reply['instance_id'] == match, reply)
        state = reply['state']
        check(set(state) == {'map_theme', 'map_theme_zh'} and all(state.values()), state)
        check(preview is None or preview == state, 'different themes in same room')
        preview = state
    check(redis_get('game_match:' + match) == metadata, 'preview modified metadata')
    print('PASS pre-join theme and unlimited match', flush=True)
    latest = [{}, {}]
    maps = [[], []]
    exploration = [None, None]
    survival = [[], []]
    production = [None, None]

    def until(index, predicate):
        deadline = time.monotonic() + 12
        while time.monotonic() < deadline:
            msg = read_frame(clients[index])
            check(msg['type'] == 'game', msg)
            data = msg['data']
            check(data['instance_id'] == match, data)
            kind = data['type']
            state = data.get('state', {})
            if kind == 'productionUpdate':
                check(state['viewer_id'] == names[index], 'wrong production viewer')
                check(state['revision'] > 0 and state['food_debt'] == 0, state)
                for clock in ('production', 'consumption'):
                    check(state[clock]['interval_ms'] > 0, state)
                if index == 1:
                    check(not state['workers'],
                          'foreign production worker')
                production[index] = state
            elif kind == 'survivalUpdate':
                check(state['viewer_id'] == names[index], 'wrong survival viewer')
                if not survival[index]:
                    water = state['water']
                    check(water['status'] == 'searching' and water['deadline_unix_ms'] > 0,
                          'initial water state')
                    check(state['famine']['active'] is False, 'unexpected initial famine')
                survival[index].append(state)
            elif kind == 'explorationUpdate':
                check(state['viewer_id'] == names[index], 'wrong exploration viewer')
                check(set(state) <= {'viewer_id', 'mode', 'target', 'destination', 'revision', 'population',
                                     'paused', 'interval_ms', 'remaining_ms', 'due_unix_ms'}, 'server-only fields')
                if state['population']:
                    check(set(state['target']) == {'x', 'y'}, 'non-relative target')
                exploration[index] = state
            elif kind == 'mapSnapshot':
                check(state['viewer_id'] == names[index], 'wrong map viewer')
                check(set(state) == {'viewer_id', 'revision', 'tiles'}, 'map metadata leak')
                tiles = state['tiles']
                if not maps[index]:
                    check(len(tiles) == 2 and all(t['knowledge'] == 'scouted' for t in tiles), 'initial fog')
                check(any(t['x'] == t['y'] == 0 and t['building'] == 'base' and t.get('base_status') == 'normal' for t in tiles), 'base')
                check(any(abs(t['x']) + abs(t['y']) == 1 and t['infinite_crop'] and t.get('crop_kind') == 'berry' for t in tiles), 'crop')
                check(all(set(t) <= {'x','y','building','terrain','knowledge','infinite_crop','crop_kind',
                                     'origin_ore','crystal_ore','water_kind','occupied',
                                     'base_status','control','tile_revision','protected_until_unix_ms','controlled_by_me'} for t in tiles), 'hidden map fields')
                maps[index].append(state)
            elif kind in ('privateStateUpdate', 'playerViewUpdate'):
                check(state['viewer_id'] == names[index], 'wrong recipient')
                if kind == 'privateStateUpdate':
                    check(state['target_id'] == names[index], 'wrong owner')
                    check(state['view']['base_hp'] == state['view']['base_max_hp'] == 10, 'owner HP')
                    latest[index] = state['view']
                else:
                    check(state['target_id'] == names[1-index] and state['view'] == {},
                          'ungranted foreign fields')
            elif 'players' in state:
                for p in state['players'].values():
                    check(set(p) == {'x', 'y', 'sequence'}, 'private fields in public state')
            if predicate(kind, data):
                return data
        raise RuntimeError('missing recruitment response')

    for index, conn in enumerate(clients):
        send(conn, 'game', type='playerJoin', room_id=room, private_updates=True)
        check(until(index, lambda k, d: k == 'joinResponse')['accepted'], 'join')
        until(index, lambda k, d: latest[index] and survival[index])
        view = latest[index]
        check(view['resources']['food'] == 300 and len(view['resources']) == 7, view)
        check(not view['characters'] and not any(view['population'].values()), view)
        check(view['food_consumption']['amount'] == 0, view)
        account = view['recruitment']
        check(account['balance'] >= 2 and account['total_spent'] == 0 and
              account['dedicated'] == dict(military=1, production=1, exploration=1), account)
    print('PASS initial private water deadlines, empty roster and dedicated points', flush=True)

    def recruit(seq, template, quantity=1, index=0):
        send(clients[index], 'game', type='playerAction', instance_id=match, room_id=room,
             action_type='recruit', sequence=seq,
             payload=dict(template_id=template, quantity=quantity))
        return until(index, lambda k, d: k == 'actionResponse')['accepted']

    check(not recruit(1, 'production-1', 100), 'overspent')
    check(recruit(1, 'production-1'), 'dedicated recruitment failed')
    if not latest[0]['characters']:
        until(0, lambda k, d: k == 'privateStateUpdate' and latest[0]['characters'])
    account = latest[0]['recruitment']
    check(account['total_spent'] == 0 and account['dedicated']['production'] == 0, account)
    check(not recruit(1, 'production-1'), 'replay accepted')
    check(recruit(2, 'production-2'), 'free recruitment failed')
    if latest[0]['recruitment']['total_spent'] == 0:
        until(0, lambda k, d: k == 'privateStateUpdate' and latest[0]['recruitment']['total_spent'] == 2)
    if latest[0]['recruitment']['balance'] == 0:
        until(0, lambda k, d: k == 'privateStateUpdate' and latest[0]['recruitment']['balance'] > 0)
    send(clients[0], 'game', type='playerReconnect', instance_id=match, room_id=room,
         private_updates=True)
    check(until(0, lambda k, d: k == 'reconnectResponse')['accepted'], 'resume')
    until(0, lambda k, d: k == 'privateStateUpdate')
    owner = latest[0]
    check(owner['recruitment']['total_spent'] == 2 and len(owner['characters']) == 2, owner)
    check(owner['population']['production'] == 2 and owner['power']['production'] == 2800, owner)
    send(clients[1], 'game', type='playerReconnect', instance_id=match, room_id=room,
         private_updates=True)
    check(until(1, lambda k, d: k == 'reconnectResponse')['accepted'], 'second resume')
    until(1, lambda k, d: k == 'privateStateUpdate')
    check(latest[1]['recruitment']['total_spent'] == 0 and not latest[1]['characters'],
          'cross-player mutation')
    for index in range(2):
        if len(survival[index]) < 2:
            until(index, lambda k, d: k == 'survivalUpdate')
        check(survival[index][0]['water']['deadline_unix_ms'] ==
              survival[index][-1]['water']['deadline_unix_ms'], 'reconnect reset water timer')
    check(redis_get('game_match:' + match) == metadata, 'memory match rewrote its record')
    check(all(len(history) == 2 and history[0] == history[1] for history in maps),
          'private map changed on reconnect')
    print('PASS two isolated maps with relative spawn, crop and reconnect', flush=True)
    print('PASS timed recruitment, whole inventory, privacy, replay rejection and reconnect', flush=True)
    if args.production:
        crop = next(t for t in maps[0][0]['tiles'] if t['infinite_crop'])
        site = dict(x=crop['x'], y=crop['y'])

        def action(kind, sequence, accepted=True, **payload):
            send(clients[0], 'game', type='playerAction', instance_id=match, room_id=room,
                 action_type=kind, sequence=sequence, payload=dict(site, **payload))
            reply = until(0, lambda k, d: k == 'actionResponse')
            check(reply['accepted'] == accepted and reply['sequence'] == sequence, reply)

        def workers_match(active):
            if not production[0]:
                return False
            workers = {w['character_id']: w for w in production[0]['workers']}
            if set(workers) != {'1', '2'}:
                return False
            for key, worker in workers.items():
                if key == active:
                    if worker['status'] != 'working':
                        return False
                    check(worker['resource'] == 'food' and
                          all(worker[k] == site[k] for k in site), worker)
                elif worker['status'] != 'idle':
                    return False
            return True

        def expect_workers(active):
            if not workers_match(active):
                until(0, lambda k, d: k == 'productionUpdate' and workers_match(active))

        expect_workers(None)
        check(crop['control'] == 'unclaimed', crop)
        action('attackBase', 3, accepted=False, x=0, y=0)
        action('assignProduction', 3, character_id='1', tile_revision=crop['tile_revision'])
        expect_workers('1')
        action('assignProduction', 4, accepted=False, character_id='2')
        action('replaceProduction', 4, character_id='2')
        expect_workers('2')
        for index in range(2):
            send(clients[index], 'game', type='playerReconnect', instance_id=match,
                 room_id=room, private_updates=True)
            check(until(index, lambda k, d: k == 'reconnectResponse')['accepted'], 'resume')
            production[index] = None
            previous = len(maps[index])
            until(index, lambda k, d: production[index] and len(maps[index]) > previous)
        check(workers_match('2'), 'lost replacement on reconnect')
        check(any(t.get('occupied') and t.get('controlled_by_me') and t.get('control') == 'controlled'
                  and t['tile_revision'] > crop['tile_revision'] and all(t[k] == site[k] for k in site)
                  for t in maps[0][-1]['tiles']), 'missing occupied crop')
        action('recallProduction', 5)
        expect_workers(None)
        print('PASS private production assignment, sequence reuse, replacement, reconnect and recall',
              flush=True)
        return

    check(recruit(3, 'exploration-1'), 'scout recruitment failed')
    if not exploration[0] or not exploration[0]['population']:
        until(0, lambda k, d: k == 'explorationUpdate' and exploration[0]['population'] == 1)
    if args.food_debt:
        check(recruit(4, 'military-1'), 'owner upkeep setup')
        check(recruit(1, 'military-1', 3, index=1), 'opponent upkeep setup')
        for index, count in enumerate((4, 3)):
            if len(latest[index]['characters']) != count:
                until(index, lambda k, d: k == 'privateStateUpdate' and len(latest[index]['characters']) == count)
    initial = exploration[0]
    check(initial['mode'] == 'random' and initial['interval_ms'] == 10000 and
          initial['population'] == 1, 'initial scout clock')
    target = initial['target']
    send(clients[0], 'game', type='playerAction', instance_id=match, room_id=room,
         action_type='explore', sequence=5 if args.food_debt else 4, payload=dict(mode='manual', **target))
    check(until(0, lambda k, d: k == 'actionResponse')['accepted'], 'manual denied')
    if exploration[0]['mode'] != 'manual':
        until(0, lambda k, d: k == 'explorationUpdate' and d['state']['mode'] == 'manual')
    check(exploration[0]['due_unix_ms'] == initial['due_unix_ms'], 'target switch reset clock')
    patch = until(0, lambda k, d: k == 'mapUpdate')['state']
    check(patch['viewer_id'] == names[0] and len(patch['tiles']) == 1, 'wrong map change')
    cell = patch['tiles'][0]
    if cell['terrain'] == 'water':
        check(cell.get('water_kind') in ('fresh', 'sea'), 'missing water kind')
    else:
        check('water_kind' not in cell, 'water kind leaked onto land')
    check(all(cell[key] == target[key] for key in ('x', 'y')) and
          cell['knowledge'] == 'scouted', 'manual target mismatch')
    until(0, lambda k, d: k == 'explorationUpdate' and d['state']['mode'] == 'random')
    check(redis_get('game_match:' + match) == metadata, 'exploration rewrote memory metadata')
    print('PASS shared sequence, private exploration, unchanged timer and automatic fallback', flush=True)
    if args.food_debt:
        debts = [0, 0]
        hungry = set()
        end = time.monotonic() + 120
        while time.monotonic() < end and (debts[1] < 30 or len(hungry) < 2):
            for conn in select.select(clients, [], [], 3)[0]:
                idx = clients.index(conn)
                msg = read_frame(conn)['data']
                state = msg.get('state', {})
                if msg['type'] == 'privateStateUpdate':
                    check(state['viewer_id'] == state['target_id'] == names[idx], 'debt misrouted')
                    view = state['view']
                    check(view['food_production']['amount'] == 0, 'idle production')
                    check(view['food_consumption']['amount'] == (40 if idx == 0 else 30), 'wrong upkeep')
                    debt = view['food_debt']
                    check(debt >= debts[idx], 'unexpected debt decrease')
                    if debt:
                        check(view['resources']['food'] == 0 and view['recruitment']['paused'], 'arrears state')
                    debts[idx] = debt
                elif msg['type'] == 'playerViewUpdate':
                    check(state['view'] == {}, 'unauthorized economic fields')
                elif msg['type'] == 'survivalUpdate' and state['famine']['active']:
                    check(state['viewer_id'] == names[idx] and state['famine']['reasons'] == ['food'],
                          'wrong shortage')
                    hungry.add(idx)
        check(debts[0] > 30 and debts[1] == 30 and len(hungry) == 2, debts)
        check(redis_get('game_match:' + match) == metadata, 'food changed memory metadata')
        print('PASS private food debts, continued deductions and recruitment suspension', flush=True)
    if args.resource_events:
        thirsty = set()
        end = time.monotonic() + 190
        while len(thirsty) < 2 and time.monotonic() < end:
            for conn in select.select(clients, [], [], 3)[0]:
                msg = read_frame(conn)['data']
                state = msg.get('state', {})
                check(msg['type'] not in ('resourceSpawned', 'resourceClaimed'), 'premature reward or public spawn')
                check(not {'region', 'region_size', 'pending', 'seed', 'spawn_position'} & set(state),
                      'private event metadata leaked')
                if msg['type'] == 'survivalUpdate' and state['water']['status'] == 'dehydrated':
                    check(state['viewer_id'] == names[clients.index(conn)], 'wrong owner')
                    thirsty.add(state['viewer_id'])
        check(thirsty == set(names), 'missing first three-minute boundary')
        check(redis_get('game_match:' + match) == metadata, 'event rewrote memory metadata')
        print('PASS private three-minute boundary without spawn coordinates or Redis updates', flush=True)


def recovery_cases(room, names, tokens, clients, memory_crash):
    """Fault injection is restricted to the disposable Compose project."""
    def start_match():
        for token in tokens:
            check(post('/room/userPreparation', dict(type='setPreparation', roomId=room,
                                                      targetStatus=True), token)['status'], 'ready')
        return post('/room/room', dict(type='startGame', roomId=room), tokens[0])['gameInstanceId']

    def move(seq):
        send(clients[0], 'game', type='playerAction', room_id=room, instance_id=match,
             action_type='move', sequence=seq, payload=dict(dx=1))
        return receive(clients[0], 'actionResponse')['accepted']

    def both():
        a, b = [receive(c, 'gameStateUpdate')['state'] for c in clients]
        check(a == b, (a, b))
        return a

    def restart_game():
        compose('start', 'game')

    def kill_game():
        compose('kill', '-s', 'SIGKILL', 'game')

    match = start_match()
    key = 'game_match:' + match
    initial = redis_get(key)
    for c in clients:
        send(c, 'game', type='playerJoin', room_id=room)
        check(receive(c, 'joinResponse')['accepted'], 'join')
        receive(c, 'gameStateUpdate')
    receive(clients[0], 'gameStateUpdate')
    check(move(1), 'first action')
    state = both()
    if memory_crash:
        record = json.loads(initial)
        check(record['Version'] == 2 and record['ID'] == match, 'wrong mode or instance')
        check(not {'Players', 'Gameplay', 'Tasks', 'Routes', 'Results'}.intersection(record),
              'private fields in lifecycle metadata')
        check(redis_get(key) == initial, 'join or move rewrote memory metadata')
        lease = 'game_server:' + record['ServerID']
        check(redis_get(lease), 'missing owner lease')
        kill_game()
        restart_game()
        # The replacement process must not renew its predecessor's lease.
        reset = wait_room(room, lambda r: r.get('status') == 'waiting', timeout=40)
        check(not redis_get(lease), 'live owner was reclaimed')
        check(not reset.get('gameInstanceId') and set(reset['userIds']) == set(names), reset)
        check(not redis_get(key), 'orphan metadata not removed')
        fresh = start_match()
        check(fresh and fresh != match, 'room cannot start a fresh match')
        print('PASS memory metadata, expired lease, orphan cleanup and restart', flush=True)
        return
    kill_game()
    saved = json.loads(redis_get(key))
    check(saved['Revision'] == state['revision'] and saved['DeadlineMS'] == state['ends_at_unix_ms'], saved)
    restart_game()
    send(clients[0], 'game', type='playerReconnect', room_id=room, instance_id=match)
    response = receive(clients[0], 'reconnectResponse')
    check(response['accepted'] and response['state'] == state, (state,response))
    check(receive(clients[0], 'gameStateUpdate')['state'] == state, 'restored snapshot')
    check(not move(1) and move(2), 'sequence lost after restart')
    after = both()
    check(after['players'][names[0]]['x'] == 2 and after['revision'] == state['revision']+1, after)
    check(after['ends_at_unix_ms'] == state['ends_at_unix_ms'], 'deadline reset')
    print('PASS SIGKILL recovery, deadline, sequence, coordinates, both routes', match, flush=True)

    # Force Room unavailability before expiry. Kill Game with its ACK outstanding.
    compose('stop', '-t', '1', 'room')
    until = time.monotonic()+20
    while time.monotonic() < until:
        pending = json.loads(redis_get(key) or '{}').get('Pending')
        if pending:
            break
        time.sleep(.35)
    else:
        raise RuntimeError('no persistent completion')
    event = 'game-completion:'+match
    check(pending['CompletionID'] == event and not redis_get('game_completion:'+event), pending)
    kill_game()
    restart_game()
    time.sleep(1)
    check(json.loads(redis_get(key))['Pending'] == pending, 'completion identity changed')
    compose('start', 'room')
    wait_room(room, lambda r: r.get('status')=='waiting', timeout=20)
    until = time.monotonic()+20
    while redis_get(key) and time.monotonic()<until:
        time.sleep(.3)
    check(not redis_get(key) and redis_get('game_completion:'+event)=='completed', 'missing ACK cleanup')
    logs = compose('logs','--no-color','game',capture=True)
    check(any(event in line and 'Gateway acknowledged' in line for line in logs.splitlines()), 'no ACK')
    check(any('restored match' in line and match in line and 'pending=true' in line for line in logs.splitlines()), 'no outbox replay')
    print('PASS durable completion replay after second SIGKILL and Room outage', event, flush=True)

    orphan = start_match()
    check(orphan!=match and redis_get('game_match:'+orphan), 'new match missing')
    kill_game()
    # Deliberately destroy only this test instance's checkpoint.
    deleted = compose('exec','-T','redis','redis-cli','DEL','game_match:'+orphan,capture=True)
    check(deleted.strip()=='1','expected exactly one deleted test checkpoint')
    time.sleep(1)
    check(json.loads(redis_get('room:'+room))['status']=='in_game','premature cleanup')
    reset = wait_room(room,lambda r:r.get('status')=='waiting',timeout=12)
    check(not reset.get('prepared') and not reset.get('gameInstanceId') and set(reset['userIds'])==set(names),reset)
    for user in names:
        check(json.loads(redis_get('user_status:'+user))['status']=='in_room','orphan player')
    restart_game()
    # Gateway backs off for up to 30s after repeated crashes. Wait for its
    # Game connection before sending a non-idempotent start request.
    deadline = time.monotonic() + 40
    while time.monotonic() < deadline:
        sockets = compose('exec', '-T', 'gateway', 'cat', '/proc/net/tcp', '/proc/net/tcp6',
                          capture=True)
        if any(fields[2].endswith(f':{26531:04X}') and fields[3] == '01'
               for fields in map(str.split, sockets.splitlines()) if len(fields) >= 4):
            break
        time.sleep(.5)
    else:
        raise AssertionError('Gateway did not reconnect to Game')
    fresh = start_match()
    check(fresh not in (orphan, match), 'stale room reused')
    print('PASS orphan grace, cleanup, same-room restart', fresh, flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument('--queue', choices=['match','league','ranked'], help='exercise party matchmaking')
    modes.add_argument('--duo', action='store_true', help='verify four-player team admission')
    modes.add_argument('--food-debt', action='store_true', help='observe private upkeep and arrears through eleven cycles')
    modes.add_argument('--resource-events', action='store_true', help='watch both clients through the first real fog reset')
    modes.add_argument('--production', action='store_true', help='exercise private worker assignments')
    modes.add_argument('--recruitment', action='store_true', help='exercise private views and timed recruitment')
    modes.add_argument('--memory-crash', action='store_true', help='kill Game and verify Room releases the lost match')
    modes.add_argument('--recovery',action='store_true',help='inject Game crashes and a Room outage')
    args = parser.parse_args()
    ENV.update(TEST_STATE_MODE='checkpoint' if args.recovery else 'memory',
               TEST_DURATION='90s' if args.memory_crash else ('12s' if args.recovery else '5s'),
               TEST_IDLE='90s' if args.recovery or args.memory_crash else '10s')
    if args.resource_events or args.food_debt or args.production:
        args.recruitment = True
    if args.recruitment:
        ENV.update(TEST_DURATION='0s', TEST_IDLE='5m' if args.resource_events or args.food_debt else '30s', TEST_RECRUITMENT_INTERVAL='1s')
    certs = tempfile.TemporaryDirectory()
    ENV['TEST_CERTS'] = str(Path(certs.name) / 'tls')
    generate(Path(ENV['TEST_CERTS']))
    print('Starting', PROJECT,flush=True)
    try:
        compose('up','-d','--build','--quiet-build')
        base = f'http://127.0.0.1:{port(26526)}'
        tcp = port(26527)
        for _ in range(90):
            logs = compose('logs','--no-color','userdata',capture=True)
            if 'Started ' in logs and 'Application in ' in logs:
                break
            if 'APPLICATION FAILED TO START' in logs:
                raise RuntimeError('UserData startup failed')
            time.sleep(1)
        else:
            raise RuntimeError('UserData did not start')
        for service in ('room', 'game', 'userdata', 'mysql', 'redis'):
            cid = compose('ps', '-q', service, capture=True).strip()
            bindings = subprocess.check_output(['docker', 'inspect', '-f',
                '{{json .HostConfig.PortBindings}}', cid], text=True)
            check(not json.loads(bindings), service + ' published a port')
        compose('exec', '-T', 'gateway', 'go', 'run', '/tmp/probe.go')
        with socket.create_connection(('127.0.0.1', tcp), timeout=5) as flood:
            for _ in range(8):
                send(flood, 'chat')
                if receive(flood, 'error') == 'RATE_LIMITED':
                    break
            else:
                raise AssertionError('chat flood accepted')
            check(not flood.recv(1), 'throttled connection still open')
        with socket.create_connection(('127.0.0.1', tcp), timeout=5) as flood:
            body = b'{"version":"1.0","type":"heartbeat","data":{}}'
            flood.sendall((struct.pack('!I', len(body)) + body) * 100)
            for i in range(220):
                if i >= 100:
                    send(flood, 'heartbeat')
                if receive(flood, 'error') == 'RATE_LIMITED':
                    break
            else:
                raise AssertionError('frame flood accepted')
        print('PASS port isolation and TCP throttling', flush=True)
        with ExitStack() as stack:
            play(stack, args.recovery, args.memory_crash, args.recruitment)
    except Exception:
        print(compose('logs', '--tail', '35', 'userdata', 'gateway', capture=True))
        raise
    finally:
        compose('down','--volumes','--rmi','local','--timeout','4')
