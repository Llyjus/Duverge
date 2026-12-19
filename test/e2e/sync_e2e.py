"""Run only against the disposable Compose project created here."""
import json
import secrets
import socket
import tempfile
import time
import urllib.request
from contextlib import ExitStack
from datetime import datetime, timezone
from pathlib import Path

import chat_case
import cosmetic_case
import match_e2e as api
from match_e2e import check, compose, post, send, receive


def lobby(stack):
    tokens, ids, clients, accounts = [], [], [], []
    for _ in range(2):
        credentials = dict(accountId='player'+secrets.token_hex(5), password=secrets.token_hex(12))
        check(post('/login', dict(type='register', **credentials))['success'], 'register')
        accounts.append(credentials['accountId'])
        pair = post('/login', dict(type='login', **credentials))
        me = post('/lobby/me', {}, pair['accessToken'])
        token = post('/auth/refresh', dict(refreshToken=pair['refreshToken']))['accessToken']
        check(post('/lobby/me', {}, token) == me and len(me['playerId']) == 12, 'identity refresh')
        tokens.append(token)
        ids.append(me['playerId'])
        conn = stack.enter_context(socket.create_connection(('127.0.0.1', api.tcp), timeout=8))
        send(conn, 'auth', token=token)
        receive(conn, 'response')
        clients.append(conn)
    a, b = tokens
    cosmetic_case.run(tokens, ids)
    check(ids[0] != ids[1], 'public ID collision')
    check(post('/friends/apply', dict(targetId=ids[1]), a)['success'], 'apply')
    check(post('/friends/respond', dict(targetId=ids[0], accept=True), b)['success'], 'accept')
    check(post('/friends/list', {}, a)['items'][0]['playerId'] == ids[1], 'friend visibility')
    check(len(post('/characters/catalog', {}, a)['items']) == 34, 'roster')
    check(post('/inventory/list', {}, a)['items'] == [], 'empty inventory')
    check(post('/matches/recent', {}, a)['recentMatches'] == [], 'empty history')
    # No public grant endpoint. Seed only this isolated MySQL container.
    check(ids[0].isdigit(), 'invalid fixture ID')
    sql = f"""INSERT INTO player_mail
        (mail_id,user_id,batch_id,title,sender,sent_at_unix,body,is_read,claimed,deleted,gold,ore)
        SELECT UUID(),id,'sync','reward','test',UNIX_TIMESTAMP(),'test',0,0,0,25,3
        FROM users WHERE player_id='{ids[0]}'"""
    compose('exec','-T','mysql','sh','-c',
            'MYSQL_PWD="$MYSQL_PASSWORD" mysql -uplayer duverge -e "$1"', 'fixture', sql)
    mail = post('/mail/list', {}, a)['items'][0]
    check(not post('/mail/list', {}, b)['items'], 'other inbox')
    selected = dict(mailIds=[mail['mailId']])
    check(post('/mail/read', selected, a)['changed'] == 1, 'read')
    check(post('/mail/delete-read', dict(all=True), a)['changed'] == 0, 'pending reward lost')
    check(post('/mail/claim', selected, a)['gold'] == 25, 'reward')
    check(post('/mail/claim', dict(all=True), a)['gold'] == 0, 'double claim')
    check(post('/mail/delete-read', dict(all=True), a)['changed'] == 1, 'cleanup')
    check(post('/wallet/balance', {}, a)['ore'] == 3 and post('/lobby/me', {}, a)['gold'] == 25, 'balance')
    print('PASS refresh, public IDs, friends, inventory and mail wallet transaction', flush=True)
    room = post('/room/user', dict(type='createRoom', room_type='custom'), a)['roomId']
    send(clients[0], 'chat', type='private', data=dict(id_kind='player', to=ids[1],
         type='room_invite', content='Duverge:room:1:custom:'+room))
    check(receive(clients[1], 'chat')['sender_id'] == ids[0], 'invite identity')
    req = urllib.request.Request(api.base+'/room/room', json.dumps(dict(
        type='joinRoom', roomId=room, inviter_id=ids[0])).encode(),
        {'Content-Type':'application/json','Authorization':'Bearer '+b,'X-Duverge-IDs':'player'})
    with urllib.request.urlopen(req, timeout=8) as response:
        check(json.load(response)['result'], 'invite admission')
    print('PASS public ID invitation and membership', flush=True)


    chat_case.run(tokens, ids, clients, room)

    def change(index, action, **opts):
        reply = post('/room/room', dict(type=action, roomId=room, **opts), tokens[index])
        check(reply['result'], action)

    change(0, 'setMode', game_mode='duo')
    change(0, 'chooseTeam', team_id=1)
    change(1, 'chooseTeam', team_id=2)
    for response in ('declineSwap', 'acceptSwap'):
        change(0, 'requestSwap', target_id=accounts[1])
        change(1, response, target_id=accounts[0])
    change(1, 'leaveRoom')
    change(0, 'leaveRoom')
    fixture_points(ids, 3000)
    room = post('/room/user', dict(type='createRoom', room_type='league', game_mode='duo'), a)['roomId']
    change(0, 'inviteTeammate', target_id=accounts[1])
    change(0, 'revokeInvite', target_id=accounts[1])
    change(0, 'inviteTeammate', target_id=accounts[1])
    change(1, 'joinRoom')
    for token in tokens:
        check(post('/room/userPreparation', dict(type='setPreparation', roomId=room,
                   targetStatus=True), token)['status'], 'league ready')
    check(post('/room/room', dict(type='startGame', roomId=room), a)['searching'], 'league queue')
    change(0, 'cancelSearch')
    print('PASS team choice, swap responses, leave, league invite, revoke and cancel', flush=True)


def fixture_points(ids, points):
    check(all(pid.isdigit() and len(pid) == 12 for pid in ids), 'fixture identity')
    values = ','.join(f"'{pid}'" for pid in ids)
    sql = f"""UPDATE player_progress p JOIN users u ON p.user_id=u.id
              SET p.ranked_points={int(points)} WHERE u.player_id IN ({values})"""
    compose('exec','-T','mysql','sh','-c',
            'MYSQL_PWD="$MYSQL_PASSWORD" mysql -uplayer duverge -e "$1"', 'fixture', sql)


def replay(matches):
    """Simulate a crash after the game wrote a pending result, before its ACK."""
    check(len(matches) == 4, 'expected four complete admissions')
    fixture_points([post('/lobby/me', {}, t)['playerId'] for t in matches[-1]['tokens']], 100)
    compose('kill', 'game')
    expected = []
    for case in matches:
        key = 'game_match:' + case['match']
        cp = json.loads(api.redis_get(key))
        private = cp['Private']
        lineup = private['Lineup']
        users = [u for u in lineup['Users'] if u]
        check(users == case['names'] and cp['RoomID'] == case['room'], 'frozen roster')
        mode = lineup['Mode']
        completion = 'game-completion:' + cp['ID']
        players = []
        for j, user in enumerate(users):
            team = j//2+1 if mode == 'duo' else j+1
            players.append(dict(user_id=user, team_id=team, rank=team))
        result = dict(room_type=private['RoomType'], game_mode=mode, completion_id=completion,
                      winner_team_id=1, duration_ms=125000, players=players)
        cp['Pending'] = dict(CompletionID=completion, InstanceID=cp['ID'], RoomID=cp['RoomID'],
                             CompletedAt=datetime.now(timezone.utc).isoformat(), Settlement=json.dumps(result))
        compose('exec','-T','redis','redis-cli','SET',key,json.dumps(cp, separators=(',',':')),capture=True)
        for token, player in zip(case['tokens'], players):
            expected.append((token, player['rank'], result))
    compose('start','game')
    for _ in range(45):
        if all(not api.redis_get('game_match:'+case['match']) for case in matches):
            break
        time.sleep(1)
    else:
        raise RuntimeError('completion ACK timeout')
    for case in matches:
        room = json.loads(api.redis_get('room:'+case['room']) or '{}')
        check(room.get('status') != 'in_game', 'room still in game')
    for _ in range(25):
        if all(post('/lobby/me', {}, token)['experience'] > 0 for token, _, _ in expected):
            break
        time.sleep(1)
    for token, rank, result in expected:
        me = post('/lobby/me', {}, token)
        multiplier = 3 if rank == 1 else (2 if result['game_mode'] == 'solo' else 1)
        points = (120 if rank == 1 else 80) if result['room_type'] == 'ranked' else 0
        check(me['experience'] == multiplier*2 and me['rankedPoints'] == points, 'score or XP')
        history = post('/matches/recent', {}, token)['recentMatches']
        check(len(history) == 1 and history[0]['rank'] == rank and
              history[0]['roomType'] == result['room_type'] and
              len(history[0]['players']) == len(result['players']), 'match history')
    print('PASS pending completion replay, room cleanup, XP and history for 14 players', flush=True)


def main():
    import draft_case
    with tempfile.TemporaryDirectory() as tmp:
        certs = Path(tmp)/'tls'
        api.generate(certs)
        api.ENV.update(TEST_CERTS=str(certs), TEST_STATE_MODE='checkpoint', TEST_DRAFT='true',
                       TEST_DURATION='0s', TEST_IDLE='2m', TEST_REGISTER_RPM='100')
        try:
            compose('up','-d','--build','--quiet-build')
            api.base = f'http://127.0.0.1:{api.port(26526)}'
            api.tcp = api.port(26527)
            for _ in range(90):
                logs = compose('logs','--no-color','userdata',capture=True)
                if 'Started ' in logs and 'Application in ' in logs:
                    break
                check('APPLICATION FAILED TO START' not in logs, 'userdata startup failed')
                time.sleep(1)
            else:
                raise RuntimeError('userdata startup timeout')
            with ExitStack() as stack:
                lobby(stack)
                matches = draft_case.run(api, stack)
                replay(matches)
        finally:
            compose('down','--volumes','--rmi','local','--timeout','4')


if __name__ == '__main__':
    main()
