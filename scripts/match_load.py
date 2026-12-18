"""End-to-end load test against a disposable Compose project. Python 3.9+."""
import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
import json
import math
from pathlib import Path
import secrets
import socket
import tempfile
import time

import match_e2e as e


class Pair:
    def __init__(self, stack):
        self.names, self.clients, tokens = [], [], []
        for _ in range(2):
            name = 'load' + secrets.token_hex(6)
            creds = dict(accountId=name, password=secrets.token_hex(12))
            e.check(e.post('/login', dict(type='register', **creds))['success'], 'register')
            token = e.post('/login', dict(type='login', **creds))['accessToken']
            conn = stack.enter_context(socket.create_connection(('127.0.0.1', e.tcp), timeout=10))
            conn.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
            e.send(conn, 'auth', token=token)
            e.receive(conn, 'response')
            self.names.append(name)
            self.clients.append(conn)
            tokens.append(token)
        self.room = e.post('/room/user', dict(type='createRoom'), tokens[0])['roomId']
        req = dict(roomId=self.room)
        e.check(e.post('/room/room', dict(type='joinRoom', **req), tokens[1])['result'], 'join')
        for token in tokens:
            e.check(e.post('/room/userPreparation', dict(type='setPreparation', targetStatus=True,
                                                          **req), token)['status'], 'prepare')
        self.mid = e.post('/room/room', dict(type='startGame', **req), tokens[0])['gameInstanceId']
        for i, c in enumerate(self.clients):
            e.send(c, 'game', type='playerJoin', room_id=self.room)
            e.check(e.receive(c, 'joinResponse')['accepted'], 'playerJoin')
            for peer in self.clients[:i+1]:
                e.receive(peer, 'gameStateUpdate')
        self.moves = 0

    def run(self, count, rate=0, epoch=0):
        samples = []
        for index in range(count):
            if rate:
                due = epoch + index/rate
                delay = due - time.perf_counter()
                if delay > 0:
                    time.sleep(delay)
            i, seq = self.moves % 2, self.moves // 2 + 1
            c = self.clients[i]
            start = time.perf_counter()
            e.send(c, 'game', type='playerAction', room_id=self.room, instance_id=self.mid,
                   action_type='move', sequence=seq, payload=dict(dx=1, dy=0))
            ack = e.receive(c, 'actionResponse')
            a, b = [e.receive(peer, 'gameStateUpdate') for peer in self.clients]
            # Include backlog when the server cannot keep up with a fixed schedule.
            end = time.perf_counter()
            planned = due if rate else start
            samples.append(((end-planned)*1000, (end-start)*1000, (start-planned)*1000))
            self.moves += 1
            e.check(ack['accepted'] and ack['sequence'] == seq and a == b and
                    a['instance_id'] == self.mid and a['state']['revision'] == self.moves+2 and
                    a['state']['players'][self.names[i]] == dict(x=seq, y=0, sequence=seq),
                    'ack, broadcast or sequence mismatch')
        return samples


def counters():
    stats = e.compose('exec', '-T', 'redis', 'redis-cli', 'info', 'commandstats', capture=True)
    return {line.split(':')[0][8:]: int(line.split('calls=')[1].split(',')[0])
            for line in stats.splitlines() if line.startswith('cmdstat_')}


def bench(args):
    with ExitStack() as resources, ThreadPoolExecutor(args.rooms) as pool:
        stacks = [resources.enter_context(ExitStack()) for _ in range(args.rooms)]
        with ThreadPoolExecutor(6) as setup:
            pairs = list(setup.map(Pair, stacks))
        for n in ([args.rooms] if args.rate else sorted({min(4, args.rooms), args.rooms})):
            list(pool.map(lambda p: p.run(12), pairs[:n]))
            for trial in range(args.repeat):
                # Refill the unchanged per-connection rate limiter before each burst.
                time.sleep(2)
                before = counters()
                start = time.perf_counter()
                if args.rate:
                    start += 0.1
                    batches = list(pool.map(
                        lambda i: pairs[i].run(args.moves, args.rate, start+i/(n*args.rate)),
                        range(n)))
                else:
                    batches = list(pool.map(lambda p: p.run(args.moves), pairs[:n]))
                elapsed = time.perf_counter()-start
                after = counters()
                samples = [v for batch in batches for v in batch]
                count = len(samples)
                result = dict(rooms=n, rate=args.rate, trial=trial+1, moves=count, moves_s=round(count/elapsed, 1),
                              **{k: after.get(k, 0)-before.get(k, 0)
                                 for k in ('get', 'mget', 'evalsha')})
                for prefix, values in zip(('', 'wire_', 'lag_'), zip(*samples)):
                    ordered = sorted(values)
                    for p in (50, 95, 99):
                        result[f'{prefix}p{p}_ms'] = round(ordered[math.ceil(count*p/100)-1], 3)
                print(json.dumps(result), flush=True)
        for pair in pairs:
            checkpoint = json.loads(e.redis_get('game_match:' + pair.mid))
            e.check(checkpoint['Revision'] == pair.moves+2, 'checkpoint mismatch')
        print('PASS all acknowledged moves, paired broadcasts and final checkpoints', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--rooms', type=int, default=32)
    parser.add_argument('--moves', type=int, default=160)
    parser.add_argument('--repeat', type=int, default=3)
    parser.add_argument('--rate', type=int, default=0,
                        help='scheduled moves per room per second, 0 for closed-loop bursts')
    args = parser.parse_args()
    if args.rate and not (1 <= args.rate <= 100 and
                          args.moves * args.repeat / args.rate <= 180):
        parser.error('rate 1..100 and total scheduled duration <= 180s')
    if not (1 <= args.rooms <= 96 and 1 <= args.moves <= (18000 if args.rate else 180)
            and 1 <= args.repeat <= 10):
        parser.error('rooms 1..96, burst moves 1..180, repeat 1..10')
    with tempfile.TemporaryDirectory() as tmp:
        certs = Path(tmp)/'tls'
        e.generate(certs)
        e.ENV.update(TEST_REGISTER_RPM='300', TEST_LOGIN_RPM='300', TEST_DURATION='10m', TEST_IDLE='5m', TEST_CERTS=str(certs))
        try:
            e.compose('up', '-d', '--build', '--quiet-build')
            e.base = f'http://127.0.0.1:{e.port(26526)}'
            e.tcp = e.port(26527)
            for _ in range(90):
                if 'Application in ' in e.compose('logs', 'userdata', capture=True):
                    break
                time.sleep(1)
            else:
                raise RuntimeError('UserData startup timeout')
            bench(args)
        finally:
            e.compose('down', '--volumes', '--rmi', 'local', '--timeout', '4')
