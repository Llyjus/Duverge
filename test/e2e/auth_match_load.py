"""Test HTTP backpressure and simultaneous real TCP gameplay in disposable Docker."""
import argparse
import http.client
import json
import math
import secrets
import tempfile
import threading
import time
import urllib.request
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from pathlib import Path

import match_e2e as e
from match_load import Pair

ROOMS, RATE, SECONDS = 32, 80, 10
clock = time.perf_counter
password = secrets.token_hex(12)


def account():
    return 'auth' + secrets.token_hex(8)


def request(conn, op, name):
    body = json.dumps(dict(type=op, accountId=name, password=password))
    start = clock()
    conn.request('POST', '/login', body, {'Content-Type': 'application/json'})
    response = conn.getresponse()
    data = response.read()
    ms = (clock()-start)*1000
    if response.status == 200:
        result = json.loads(data)
        e.check(result['success'] and (op != 'login' or result['accessToken']), op)
    elif response.status in (429, 503):
        e.check(int(response.getheader('Retry-After', '0')) > 0, 'missing Retry-After')
    else:
        e.check(response.status == 401, (op, response.status))
    return response.status, ms


def client():
    return http.client.HTTPConnection('127.0.0.1', http_port, timeout=15)


def limits():
    conn = client()
    try:
        name = account()
        for op, limit in [('register', 5), ('login', 10)]:
            for i in range(limit):
                expected = 401 if op == 'register' and i else 200
                e.check(request(conn, op, name)[0] == expected, (op, i))
            e.check(request(conn, op, name)[0] == 429, op)
        for _ in range(25):
            e.check(request(conn, 'register', account())[0] == 200, 'IP allowance')
        e.check(request(conn, 'register', account())[0] == 429, 'IP limit')
        print('PASS default IP and account limits, independent operations and Retry-After', flush=True)
    finally:
        conn.close()


def percentiles(values):
    values = sorted(values)
    return [round(values[math.ceil(len(values)*p/100)-1], 3) for p in (50, 95, 99)]


def phase(pairs, concurrency):
    # Alternate new registrations and their logins. Only count HTTP completions
    # inside the gameplay window, then drain in-flight requests before next phase.
    gate = threading.Event()
    def worker():
        conn = client()
        rows = []
        gate.wait()
        try:
            while clock() < end:
                name = account()
                for op in ('register', 'login'):
                    if clock() >= end:
                        break
                    status, ms = request(conn, op, name)
                    rows.append((op, status, ms, clock() <= end))
                    e.check(status == 200, (op, status))
            return rows
        finally:
            conn.close()

    with ThreadPoolExecutor(max(1, concurrency)) as auth, ThreadPoolExecutor(ROOMS) as games:
        jobs = [auth.submit(worker) for _ in range(concurrency)]
        start = clock()+.15
        end = start+SECONDS
        moves = [games.submit(p.run, RATE*SECONDS, RATE, start+i/(RATE*ROOMS))
                 for i, p in enumerate(pairs)]
        time.sleep(max(0, start-clock()))
        gate.set()
        samples = [v for job in moves for v in job.result()]
        elapsed = clock()-start
        rows = [v for job in jobs for v in job.result()]
    completed = [v for v in rows if v[3]]
    result = dict(auth_clients=concurrency, moves=len(samples), moves_s=round(len(samples)/elapsed, 1),
                  scheduled_ms=percentiles(x[0] for x in samples),
                  wire_ms=percentiles(x[1] for x in samples),
                  client_lag_ms=percentiles(x[2] for x in samples),
                  auth_tps=len(completed)/SECONDS, completed=Counter(x[0] for x in completed),
                  auth_total=len(rows), drained=len(rows)-len(completed))
    for op in ('register', 'login'):
        if rows:
            result[op+'_ms'] = percentiles(x[2] for x in rows if x[0] == op)
    print(json.dumps(result), flush=True)


def overload(op):
    # Above 10 active + 200 queued. No artificial dependency failure.
    n = 300
    names = [account() for _ in range(n if op == 'register' else 50)]
    if op == 'login':
        conn = client()
        try:
            for name in names:
                e.check(request(conn, 'register', name)[0] == 200, 'seed login')
        finally:
            conn.close()
    barrier = threading.Barrier(n, timeout=20)

    def burst(i):
        conn = client()
        try:
            barrier.wait()
            return request(conn, op, names[i % len(names)])[0]
        finally:
            conn.close()
    with ThreadPoolExecutor(n) as pool:
        codes = Counter(pool.map(burst, range(n)))
    print('overload', op, dict(codes), flush=True)
    e.check(set(codes) == {200, 503}, 'expected success and explicit backpressure')
    conn = client()
    try:
        e.check(request(conn, 'register', account())[0] == 200, 'recovery')
    finally:
        conn.close()


def ready():
    global http_port
    http_port = e.port(26526)
    e.base = 'http://127.0.0.1:' + str(http_port)
    e.tcp = e.port(26527)
    for _ in range(90):
        logs = e.compose('logs', 'userdata', capture=True)
        if 'Started UserdataApplication' in logs:
            try:
                with urllib.request.urlopen(e.base+'/health', timeout=2):
                    return
            except OSError:
                pass
        time.sleep(1)
    raise RuntimeError('startup timeout')


if __name__ == '__main__':
    argparse.ArgumentParser(description='Run the authentication and match load test in disposable Docker containers.').parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)/'tls'
        e.generate(root)
        e.ENV.update(TEST_CERTS=str(root), TEST_DURATION='10m', TEST_IDLE='5m',
                     TEST_REGISTER_RPM='30', TEST_LOGIN_RPM='120')
        try:
            e.compose('up', '-d', '--build', '--quiet-build')
            ready()
            limits()
            # One loopback IP simulates many users. Keep per-account limits enabled.
            e.ENV.update(TEST_REGISTER_RPM='10000', TEST_LOGIN_RPM='10000')
            e.compose('up', '-d', '--no-deps', 'gateway')
            ready()
            with ExitStack() as stack:
                stacks = [stack.enter_context(ExitStack()) for _ in range(ROOMS)]
                with ThreadPoolExecutor(6) as pool:
                    pairs = list(pool.map(Pair, stacks))
                    list(pool.map(lambda p: p.run(8), pairs))
                for concurrency in (0, 25, 100, 200, 0):
                    phase(pairs, concurrency)
                for p in pairs:
                    cp = json.loads(e.redis_get('game_match:'+p.mid))
                    e.check(cp['Revision'] == p.moves+2, 'checkpoint mismatch')
                print('PASS all moves, paired broadcasts and final revisions', flush=True)
                for _ in range(3):
                    overload('register')
                    overload('login')
                logs = e.compose('logs', 'userdata', capture=True)
                e.check('Connection is not available, request timed out' not in logs,
                        'Hikari connection acquisition timeout')
                print('PASS overload, recovery and no logged pool timeouts', flush=True)
        finally:
            e.compose('down', '--volumes', '--rmi', 'local', '--timeout', '4')
