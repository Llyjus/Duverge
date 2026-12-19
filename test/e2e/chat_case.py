"""Private history is durable, room traffic stays transient."""
import secrets
import time

from match_e2e import check, post, receive, send


def run(tokens, ids, clients, room):
    a, b = tokens
    receive(clients[0], 'response')  # Private invitation ACK.
    before = post('/chat/history', {}, b)['items']
    check(len(before) == 1 and before[0]['type'] == 'room_invite', 'missing private invitation')
    send(clients[0], 'chat', type='room', data=dict(type='text', content='temporary', room_id=room))
    for conn in clients:
        check(receive(conn, 'chat')['content'] == 'temporary', 'room delivery')
    receive(clients[0], 'response')
    check(post('/chat/history', {}, b)['items'] == before, 'room message persisted')
    send(clients[0], 'chat', type='private', data=dict(id_kind='player', to=ids[1],
         type='text', content='你好', message_id='forged', sent_at_unix_ms=1))
    live = receive(clients[1], 'chat')
    receive(clients[0], 'response')
    check(live['message_id'] != 'forged' and abs(live['sent_at_unix_ms']-time.time()*1000) < 30000,
          'untrusted message identity or clock')
    page = post('/chat/history', dict(peerId=ids[0], limit=1), b)
    check(page['hasMore'] and page['items'] == before, 'history pagination')
    record = post('/chat/history', dict(after=page['nextCursor']), b)['items'][0]
    check(record['messageId'] == live['message_id'] and record['sentAtUnixMillis'] == live['sent_at_unix_ms']
          and record['content'] == '你好' and not record['read'], 'history mismatch')
    read = dict(peerId=ids[0], through=record['cursor'])
    check(post('/chat/read', read, b)['changed'] == 2 and post('/chat/read', read, b)['changed'] == 0,
          'read receipt retry')
    check(all(row['read'] for row in post('/chat/history', {}, a)['items']), 'sender receipt')
    creds = dict(accountId='offline'+secrets.token_hex(4), password=secrets.token_hex(12))
    check(post('/login', dict(type='register', **creds))['success'], 'register offline')
    login = dict(type='login', **creds)
    other = post('/login', login)['accessToken']
    peer = post('/lobby/me', {}, other)['playerId']
    check(not post('/chat/history', {}, other)['items'], 'other account leak')
    send(clients[0], 'chat', type='private', data=dict(id_kind='player', to=peer,
         type='emoji', content='👍'))
    receive(clients[0], 'response')
    other = post('/login', login)['accessToken']
    rows = post('/chat/history', {}, other)['items']
    check(len(rows) == 1 and rows[0]['content'] == '👍' and rows[0]['senderId'] == ids[0],
          'offline history')
    print('PASS private timestamps, room exclusion, cursor, read, offline and isolation', flush=True)
