# Duverge

[English](README.md) | [中文](README_ch.md)

Duverge is an experimental multiplayer game backend. It contains a Go Gateway, a Go Room service, a Java/Spring UserData service, Redis and MySQL. Prometheus and Grafana are included in Docker Compose for service and load-test monitoring.

> This project is under active development. The API, storage format and operational behavior documented here describe the current code, not a stable production contract.

## Contents

- [Architecture](#architecture)
- [Project layout](#project-layout)
- [End-to-end request workflows](#end-to-end-request-workflows)
- [Request dispatch and error propagation](#request-dispatch-and-error-propagation)
- [Quick start](#quick-start)
- [Monitoring](#monitoring)
- [HTTP API](#http-api)
- [TCP API](#tcp-api)
- [TCP disconnect handling](#tcp-disconnect-handling)
- [Timeouts](#timeouts)
- [gRPC services](#grpc-services)
- [State machine and business constraints](#state-machine-and-business-constraints)
- [Storage](#storage)
- [MySQL pool and query timeouts](#mysql-pool-and-query-timeouts)
- [Database admission control](#database-admission-control)
- [Password hashing limits](#password-hashing-limits)
- [Development and tests](#development-and-tests)
- [Security and current limitations](#security-and-current-limitations)
- [License](#license)

## Architecture

```text
Client
  ├── HTTP :26526 ─┐
  └── TCP  :26527 ─┴──> Gateway (Go)
                           ├──gRPC :26529──> UserData (Java) ──> MySQL :3306
                           │                       └────────────┐
                           ├──gRPC :26528──> Room (Go) ─────────┤
                           └────────────────────────────────────┴──> Redis :6379
                                  sessions / message IDs /
                                    user and room state

Prometheus ──scrapes──> Gateway :9091, Room :9091, UserData :9091
Grafana ──────────────> Prometheus
```

| Compose service | Technology | Ports | Responsibility |
|---|---|---|---|
| `gateway` | Go | HTTP `26526`, TCP `26527`, metrics `9091` (internal) | Client entry point; registration/login, sessions, TCP auth/chat/heartbeat, room HTTP routes and downstream gRPC calls |
| `room` | Go | gRPC `26528`, metrics `9091` (internal) | Room membership, ready state and game state; stores room state in Redis |
| `userdata` | Java 25 / Spring Boot `4.2.0-M1` | gRPC `26529`, metrics `9091` (host-bound to `127.0.0.1`) | Registration, BCrypt password verification, request idempotency state and MySQL access |
| `redis` | Redis | `6379` | Shared session indexes, message ID states, online user status and room state |
| `mysql` | MySQL 8.4 | `3306` | User records |
| `prometheus` | Prometheus | host `127.0.0.1:9090` | Scrapes and stores service metrics |
| `grafana` | Grafana | host `127.0.0.1:3000` | Dashboards backed by Prometheus |
| `adminer` | Adminer | `8080` | Development database UI |
| `redisinsight` | RedisInsight | `5540` | Development Redis UI |
| `game` | Not enabled | — | Only a Dockerfile is present; TCP `game` messages are not implemented |

Inside Compose, services use DNS names and container ports: Gateway calls `userdata:26529`, `room:26528` and `redis:6379`; UserData calls `mysql:3306` and `redis:6379`; Room calls `redis:6379`. Clients use Gateway for the normal application flows, and Gateway does not access MySQL directly. Redis is shared: Gateway reserves message IDs and creates session keys, then UserData or Room updates a message ID status after its work succeeds. The optional `game` service is not enabled; TCP `game` messages remain a placeholder.

Compose publishes Gateway HTTP/TCP, Room gRPC, UserData gRPC, MySQL, Redis, Adminer and RedisInsight ports without a loopback host binding, so they may be reachable from other machines on the host network. Prometheus, Grafana and UserData metrics are explicitly bound to `127.0.0.1`; Gateway and Room metrics are Compose-network-only. Treat all other published ports as development-only and firewall them as appropriate.

## Project layout

```text
Duverge/
├── docker-compose.yml
├── gateway/
│   ├── cmd/server/                 # HTTP, TCP and metrics server entry point
│   ├── internal/client/{redis_client,retry,room,userdata}/
│   ├── internal/{errors,function,metrics,router,server}/
│   ├── internal/service/html/{health,login,room,serverResponse,sessionLogin}/
│   ├── internal/service/tcp/{auth,chat,connection,game,handler,heartbeat,protocol}/
│   ├── proto/{room,userdata}/gen/  # Gateway-generated Go gRPC clients
│   └── test/{unit_test,integration_test,k6}/
├── room/
│   ├── cmd/server/                 # Room gRPC server entry point
│   ├── internal/{client,entity,function,metrics,operation,router,server,service}/
│   ├── proto/gen/                  # Room-generated Go gRPC code
│   └── test/{unit_test,integration_test}/
├── userData/userdata/
│   ├── src/main/java/              # Spring Boot gRPC service
│   ├── src/main/protobuf/          # UserData protobuf source
│   ├── src/main/resources/         # Spring configuration
│   └── src/test/                   # Unit and integration tests
├── proto/                          # Shared source .proto files
├── monitoring/                     # Prometheus, Grafana provisioning and dashboards
├── scripts/                        # API, heartbeat and resilience checks
├── test/                           # Legacy Python test Dockerfile only; not a Compose service
├── game/                           # Dockerfile only; source entry point/module are absent
└── runtime-validation-report.md    # Historical runtime validation snapshot
```

`gateway/internal/service/tcp/router/` does not exist; TCP dispatch is implemented in `gateway/internal/service/tcp/handler/handler.go`. The similarly named Room `internal/router` package is currently an empty stub. `proto/room/room_4_gateway.proto` and `room/room_4_room.proto` define the Gateway and Room Go service contracts; UserData keeps its proto under `userData/userdata/src/main/protobuf/`. `test/` contains only a Dockerfile that references absent `requirements.txt` and test sources, and is not wired into Compose. `game/` likewise contains only a Dockerfile whose referenced Go module/entry point are absent. `runtime-validation-report.md` is a historical snapshot, not a current source of truth; verify its findings against the current code before relying on them.

`mysql/data/` is the local MySQL data directory mounted by Compose and may be created at runtime; it is persisted development data, not application source. The root `.env` is local configuration and must not contain committed production credentials.

## End-to-end request workflows

The sequence diagrams below describe the current implementation. gRPC and Redis calls are internal to the Compose network; clients use the Gateway HTTP or TCP endpoints.

### Register and log in: Gateway → UserData → MySQL/Redis

```text
Client             Gateway                 Redis               UserData              MySQL
  │ POST /login       │                       │                     │                    │
  │ type=register     │                       │                     │                    │
  ├──────────────────>│                       │                     │                    │
  │                   │ SETNX message_id:<id> │                     │                    │
  │                   ├──────────────────────>│ uncompleted, 1 h    │                    │
  │                   │ UserRegistration(id, account, password)    │                    │
  │                   ├───────────────────────────────────────────>│                    │
  │                   │                       │  check ID status    │                    │
  │                   │                       │<────────────────────┤                    │
  │                   │                       │                     │ BCrypt + transaction
  │                   │                       │                     ├───────────────────>│
  │                   │                       │                     │ users + messages   │
  │                   │                       │                     │<───────────────────┤
  │                   │                       │ SET status=completed│                    │
  │                   │                       │<────────────────────┤                    │
  │                   │<───────────────────────────────────────────┤                    │
  │<──────────────────┤ result                 │                     │                    │
```

1. The client sends `POST /login` with `type: "register"` or `type: "login"`.
2. Gateway generates a UUID and reserves `message_id:<uuid>` using Redis `SET NX`, with value `uncompleted` and a one-hour TTL. The same ID is sent in the UserData gRPC request.
3. UserData requires the Redis status to be `uncompleted`. A missing or invalid ID state fails before business work; a `completed` ID is rejected as a duplicate.
4. For registration, UserData BCrypt-hashes the password before opening a database transaction, then writes the user and request message in one MySQL transaction. Existing accounts are recorded as processed requests and return `result=false`.
5. For login, UserData reads the user and checks the BCrypt hash. If the flow completes normally, successful, wrong-password and missing-account checks are all recorded in MySQL.
6. Only after the MySQL transaction commits does UserData set the Redis message status to `completed` and reset its TTL to one hour. The response carries the same message ID.
7. For successful login only, UserData returns a session ID. Gateway stores `session:<id>` and `session_account:<account>` (both with a seven-day TTL) and returns the session ID. HTTP login does **not** create `user_status`; that key is created when the client later authenticates its TCP connection.

MySQL commit and the Redis status update are not one distributed transaction. If MySQL commits but the Redis update fails, a retry may be rejected or blocked by the persisted message ID. The service does not store and replay the original response: this is duplicate-execution protection, not response-replay idempotency.

### Create or mutate a room: Gateway → Room → Redis

```text
Client             Gateway                 Redis                 Room
  │ POST /room/...    │                       │                     │
  │ sessionId         │                       │                     │
  ├──────────────────>│ GET session:<id>      │                     │
  │                   ├──────────────────────>│ account ID           │
  │                   │ SETNX message_id:<id> │                     │
  │                   ├──────────────────────>│ uncompleted, 1 h    │
  │                   │ mutation RPC + same message ID              │
  │                   ├────────────────────────────────────────────>│
  │                   │                       │ check uncompleted    │
  │                   │                       │<─────────────────────┤
  │                   │                       │ WATCH / update room │
  │                   │                       │ and user status      │
  │                   │                       │<─────────────────────┤
  │                   │                       │ set completed, 1 h   │
  │                   │                       │<─────────────────────┤
  │                   │<────────────────────────────────────────────┤
  │<──────────────────┤ HTTP result            │                     │
```

- Gateway resolves the supplied session ID through Redis; it does not trust a caller-supplied user ID.
- For `CreateRoom`, `JoinRoom`, `LeaveRoom`, `SetPreparation`, `StartGame` and `EndGame`, Gateway reserves a new Message ID and forwards it to Room over gRPC.
- Room checks the shared Redis status, performs the room/user-state operation, and sets the ID to `completed` with a one-hour TTL only after the operation succeeds.
- Redis transactions / `WATCH` protect room and user-status updates from concurrent membership, readiness, game and disconnect changes. A room has four seats; only the host can start from `waiting`, with at least two members and every member prepared.
- `GetRoomInfo` is read-only and has no Message ID. A new HTTP mutation request gets a new ID, so client retries are not deduplicated as the same HTTP operation.
- Room and user state live in Redis, not MySQL. An empty room is deleted; otherwise room keys have no TTL.

### TCP session, heartbeat and chat

```text
Client                 Gateway                Redis
  │ TCP connect           │                      │
  │ auth(session token)   │                      │
  ├──────────────────────>│ GET session:<token>  │
  │                       ├─────────────────────>│ account ID
  │                       │ SET user_status      │
  │                       │ register local socket
  │<──────────────────────┤ auth success
  │ heartbeat             │ EXPIRE status: 30 s
  │ room/private chat     │ deliver to online TCP sockets
```

The first business message on a TCP connection must be `auth` with the login session token. After Redis validates it, Gateway creates or overwrites `user_status:<userId>` as `in_lobby` with a 30-second TTL and registers the socket in that Gateway process's in-memory connection manager. Heartbeat refreshes the TTL but does not change room/game status; send it before expiration (every 10 seconds is the current recommendation). Room chat is delivered to connected room members; private chat targets one connected user. Chat is not persisted.

### TCP disconnect and game end

After a TCP connection closes or times out, Gateway removes the socket locally. The Room protobuf and server implement a `UserDisconnected` RPC, but Gateway startup currently passes a `nil` disconnect notifier to the TCP server, so Gateway does **not** call that RPC at runtime. Consequently, TCP disconnect currently only removes the local connection; Room/Redis membership cleanup is not wired to this event. If the RPC is invoked directly, Room checks the supplied session against the current `session_account:<userId>` mapping before changing state.

- If called directly while a user is in a waiting room, Room removes the member and user-status key; an empty room is deleted.
- If called directly during a game, Room keeps membership/game state and records `connection_status: "disconnected"`. At game end, disconnected members and their status keys are removed, remaining members return to `in_room`, readiness is cleared and the room returns to `waiting` (or is deleted if empty).
- The Room RPC uses the `uncompleted` → `completed` Message ID state contract. The Gateway's current TCP disconnect handler does not generate an ID or invoke the RPC.

`/room/endGame` currently exposes the game-end operation through Gateway without internal service authentication. Do not expose it to untrusted networks.

## Request dispatch and error propagation

This section follows the current implementation from the network boundary back to the client. It records actual mappings, including cases where an internal/dependency error becomes a generic response rather than being passed through.

### HTTP: request → Gateway handler → dependency → HTTP response

1. The HTTP server accepts requests on `:26526` and passes them through `http.TimeoutHandler` before route dispatch. The timeout wrapper returns HTTP `503` with `Request timed out\n` if the request exceeds the configured request timeout. Routes are registered by path; handlers do not explicitly restrict HTTP methods.
2. The selected handler decodes the JSON body and validates its operation `type`. Malformed JSON and unsupported operation types return HTTP `400`. Successful responses are JSON; handler errors are returned with `http.Error` as plain text.
3. The handler makes the required Redis and/or gRPC call. Gateway does not generally forward downstream status codes or error details: mappings below describe what the client receives.

| Route / layer | Successful dispatch and response | Error returned to the HTTP client |
| --- | --- | --- |
| `/login` → UserData → MySQL, then Gateway → Redis | Gateway reserves `message_id:<id>` as `uncompleted`; UserData validates it, performs the account operation in MySQL, and marks it `completed` after commit. Gateway creates a login session in Redis and returns the login result. | Invalid JSON or unknown `type`: `400`; duplicate registration or invalid credentials: `401`; Redis reservation failure, UserData `UNAVAILABLE`, or request deadline: `503`; other UserData or session-creation errors: `500`. In particular, session-creation Redis errors are not classified as `503` by the login handler. |
| `/login_session` → Redis | Gateway checks `session:<token>` and returns the associated user ID when valid. | Invalid/expired session: `401`; Redis unavailable: `503`; malformed JSON: `400`; other errors: `500`. |
| `/room/user`, `/room/room`, `/room/userPreparation` → Redis session lookup → Room gRPC | Gateway resolves the user from the session, calls the relevant Room RPC, and returns the operation result or room data. Mutations use a message ID; Room marks it completed after its operation succeeds. | Malformed JSON/unsupported type: `400`; session lookup error: `500` (including a missing/expired key, because these handlers do not translate it to `401`); Room RPC error: `500`; an operation result of `false` or missing room result: `401`. |
| `/room/endGame` → Room gRPC | Gateway calls the Room end-game operation and returns `{"status": <bool>}`. | Malformed JSON/unsupported type: `400`; Room or message-ID/Redis error: `500`. This route does not validate a user session. |

For room operations, Room and Redis errors are not translated into client-specific statuses by these handlers; they are returned as generic HTTP `500` text. The timeout wrapper can independently return `503`. These handlers resolve a session before switching on the operation type, so an invalid/missing session can return `500` before an unsupported type is classified as `400`. UserData capacity errors use gRPC `RESOURCE_EXHAUSTED`; the login handler currently maps those (and other non-timeout, non-`UNAVAILABLE` UserData errors) to generic HTTP `500`. The HTTP request context is used by the Gateway call, but Room Redis work that has already started with `context.Background()` is not guaranteed to stop when the HTTP request times out. `/login_session` currently continues writing JSON after `http.Error` for an invalid session, so its `401` body contains the error text followed by `{"success":false}`.

### TCP: frame → decode/authenticate → dispatch → response frame

1. Gateway reads a 4-byte big-endian body length and then the JSON body (maximum 64 KiB). A zero/oversized length, incomplete frame, or socket read error takes the connection-error path. EOF and read timeout produce a `SERVER_CLOSED_ERROR` frame; other read/framing errors produce `INTERNAL_ERROR`; the connection then closes.
2. Gateway decodes the JSON message and checks protocol version `1.0`. Invalid JSON returns `INVALID_MESSAGE` and continues reading. An unsupported version returns `VERSION_MISMATCH` and closes the connection.
3. Before authentication, only `auth` is accepted. A different message type returns `UNAUTHENTICATED` and the connection remains open. For `auth`, Gateway validates the session in Redis, writes `user_status:<userId>`, registers the socket in its in-memory connection manager, and then sends a success response. Malformed auth data returns `INVALID_MESSAGE`; a rejected session returns `AUTHENTICATION_FAILED` (session-validation errors, including Redis lookup errors, are currently wrapped this way); a user-status write failure returns `INTERNAL_ERROR`. All auth failures close the connection.
4. On an authenticated connection, `chat` dispatches to room or private chat, and `heartbeat` refreshes the user's status TTL in Redis. `game` currently only logs the message; it does not dispatch work or send a response. Repeating `auth` returns `FORBIDDEN` but keeps the connection open. An unsupported top-level type returns `INVALID_MESSAGE` and keeps it open.
5. TCP responses are JSON packets with protocol version, `type: "response"`, and `success`; errors put `error_code` and `detail` in `data`. Chat/heartbeat success is acknowledged only after the operation returns successfully. Chat errors map invalid input → `INVALID_MESSAGE`, missing/offline recipient or room → `NOT_FOUND`, forbidden action → `FORBIDDEN`, server-closed → `SERVER_CLOSED_ERROR`, and other errors → `INTERNAL_ERROR`. Heartbeat failures always map to `INTERNAL_ERROR`. These operation errors keep the connection open unless writing the response fails.

| TCP failure point | Error frame / behavior |
| --- | --- |
| Invalid JSON body | `INVALID_MESSAGE`; continue reading |
| Unsupported protocol version | `VERSION_MISMATCH`; close connection |
| Non-auth message before auth | `UNAUTHENTICATED`; continue reading |
| Auth data malformed / rejected / status write fails | `INVALID_MESSAGE` / `AUTHENTICATION_FAILED` / `INTERNAL_ERROR`; close connection |
| Malformed chat / unsupported chat subtype | `INVALID_MESSAGE`; continue reading |
| Room or private-chat target unavailable | `NOT_FOUND`; continue reading |
| Heartbeat Redis/operation error | `INTERNAL_ERROR`; continue reading |
| Unsupported message type after auth | `INVALID_MESSAGE`; continue reading |

The current TCP `Packet` response does not contain a `request_id` field, so the success helper does not echo the incoming request ID. The `game` message path also has no response yet; clients must not treat it as acknowledged. Any response write failure ends handling and triggers local disconnect cleanup.

## Quick start

Requirements: Docker and Docker Compose. Go 1.26, JDK 25 and Maven are only needed for local development.

Create `.env` beside `docker-compose.yml`:

```env
MYSQL_ROOT_PASSWORD=root
MYSQL_DATABASE=user_data
MYSQL_USER=rin
MYSQL_PASSWORD=change-me
```

Use local development credentials only. Do not commit real secrets.

Start all application and monitoring services:

```bash
docker compose up -d --build
docker compose ps
```

Check Gateway liveness and inspect service logs:

```bash
curl -i http://127.0.0.1:26526/health
docker compose logs -f gateway
```

`GET /health` is a Gateway liveness response only; it does not check Redis, UserData, Room or MySQL. Compose waits for MySQL health before starting UserData, but Gateway and Room only depend on container start order and both require Redis during startup. If Redis is not ready yet, either Go service can exit; check logs and restart the failed service after Redis is healthy.

Useful local URLs:

- Gateway health: <http://127.0.0.1:26526/health>
- Prometheus: <http://127.0.0.1:9090>
- Grafana: <http://127.0.0.1:3000>
- Adminer: <http://127.0.0.1:8080>
- RedisInsight: <http://127.0.0.1:5540>
- UserData health: <http://127.0.0.1:9091/actuator/health>
- UserData Prometheus endpoint: <http://127.0.0.1:9091/actuator/prometheus>

The first Grafana login uses the Grafana image's default `admin` / `admin` credentials unless you have changed them. Change the default password before sharing the instance. Gateway and Room metrics ports are available to Prometheus on the Compose network, but are not published on the host.

Stop containers while preserving named volumes:

```bash
docker compose down
```

This project uses persistent Redis, Prometheus and Grafana volumes, and a MySQL data directory. Avoid `FLUSHALL` or volume deletion unless you intend to erase development data.

## Monitoring

### Collection and dashboard

Prometheus configuration is in [`monitoring/prometheus.yml`](monitoring/prometheus.yml). It scrapes Gateway and Room at `/metrics` every 5 seconds and UserData at `/actuator/prometheus` every 250 ms (200 ms scrape timeout). Prometheus's UI is at <http://127.0.0.1:9090>; check **Status → Targets** and confirm the `gateway`, `room` and `userdata` targets are `UP`.

Grafana is provisioned with a Prometheus datasource and loads dashboards from `monitoring/dashboards/`. Open **Dashboards → Load Tests → UserData Load Correlation**. Its source file is [`monitoring/dashboards/userdata-load-correlated.json`](monitoring/dashboards/userdata-load-correlated.json). Compose mounts the dashboard read-only, so edit the JSON and restart Grafana to apply file changes:

```bash
docker compose restart grafana
```

The correlated dashboard includes process CPU, BCrypt P50/P95/P99 and mean, UserData gRPC latency, Gateway HTTP latency, database operation latency and admission, exported JVM/Hikari/executor data, request rates, BCrypt concurrency and waiters, peak concurrency, permit wait P95, and rejection rates.

Two dashboard panels depend on metrics that are not uniformly available: the **Process CPU** panel queries Spring's `process_cpu_usage` for Gateway and Room as well as UserData, but the Go Prometheus collector exposes `process_cpu_seconds_total` instead. Therefore the UserData CPU series is the expected one in that panel; use `rate(process_cpu_seconds_total{job="gateway"}[1m])` or the equivalent `room` query for Go process CPU (CPU-seconds per second, where `1` is one fully used core). The **Container CPU throttling** panel expects cAdvisor/cgroup metrics, but the current Prometheus configuration does not scrape cAdvisor, so that panel can be empty while application targets are healthy.

### Metrics and example PromQL

Micrometer timer names are exported to Prometheus with `_seconds` suffixes. UserData's `job="userdata"` label comes from the Prometheus scrape configuration; BCrypt timers also have `operation="encode"` or `operation="verify"`.

Current BCrypt activity by operation:

```promql
password_hash_in_flight{job="userdata",operation="encode"}
password_hash_in_flight{job="userdata",operation="verify"}
```

Total active hashes and requests waiting for a permit:

```promql
password_hash_active{job="userdata"}
password_hash_waiting{job="userdata"}
```

BCrypt execution P95, split by operation:

```promql
histogram_quantile(0.95,
  sum by (le, operation) (
    rate(userdata_password_operation_seconds_bucket{job="userdata"}[1m])
  )
)
```

BCrypt completions per second:

```promql
sum by (operation) (
  rate(userdata_password_operation_seconds_count{job="userdata"}[1m])
)
```

Permit wait P95:

```promql
histogram_quantile(0.95,
  sum by (le) (
    rate(userdata_password_permit_wait_seconds_bucket{job="userdata"}[1m])
  )
)
```

Gateway HTTP request P95 (currently instrumented for login and registration):

```promql
histogram_quantile(0.95,
  sum by (le, operation) (
    rate(service_operation_duration_seconds_bucket{
      service="gateway",stage="http_total"
    }[1m])
  )
)
```

Other useful UserData metrics include:

| Metric | Meaning |
|---|---|
| `password_hash_active` | Number of encode/verify calls currently inside BCrypt |
| `password_hash_waiting` | Number of calls currently waiting for a permit |
| `password_hash_active_max` | Peak total BCrypt execution concurrency since process start |
| `password_hash_in_flight{operation}` | Current BCrypt calls, split into `encode` and `verify` |
| `password_hash_in_flight_max{operation}` | Peak BCrypt concurrency by operation since process start |
| `userdata_password_operation_seconds_*` | Encode/verify execution timer: count, sum and histogram buckets |
| `userdata_password_permit_wait_seconds_*` | Time spent acquiring a BCrypt permit |
| `password_hash_permit_timeout_total` | Calls rejected after waiting for a permit timed out |
| `password_hash_permit_queue_full_total` | Calls rejected because the configured waiting limit was full |
| `userdata_grpc_server_requests_seconds_*` | UserData gRPC request duration |
| `userdata_database_operation_seconds_*` | Timed UserData database operations |
| `hikaricp_connections_active` | Connections currently borrowed from the UserData pool |
| `hikaricp_connections_idle` | Open connections currently idle in the pool and available for borrowing |
| `hikaricp_connections_max` | Configured maximum number of pool connections |
| `hikaricp_connections_pending` | Callers currently waiting to borrow a pool connection |
| `userdata_database_active` | Database operations currently admitted and executing |
| `userdata_database_waiting` | Database operations waiting for an admission permit |
| `userdata_database_active_max` | Peak admitted database operation concurrency since process start |
| `userdata_database_permit_wait_seconds_*` | Time spent waiting for database admission |
| `userdata_database_permit_timeout_total` | Requests rejected after the database admission wait timeout |
| `userdata_database_permit_queue_full_total` | Requests rejected because the bounded database waiting list was full |

Peak gauges reset when UserData restarts. A short load phase may finish between Prometheus scrapes; use a longer test phase or a sufficiently short scrape interval when measuring peaks. A Prometheus `rate()` over a window is an averaged completion rate, not a single request's latency or instantaneous concurrency.

## HTTP API

Base URL: `http://127.0.0.1:26526`. Send JSON requests with `Content-Type: application/json`.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/health` | Liveness response (`200 ok`) |
| `POST` | `/login` | Register or login, selected by `type` |
| `POST` | `/login_session` | Validate a session |
| `POST` | `/room/user` | Create a room |
| `POST` | `/room/room` | Get room info, join, leave or start a game |
| `POST` | `/room/userPreparation` | Set or cancel ready state |
| `POST` | `/room/endGame` | Internal game-end callback |

### Register and login

Register:

```json
{"type":"register","accountId":"alice","password":"secret"}
```

Login:

```json
{"type":"login","accountId":"alice","password":"secret"}
```

Successful login returns an opaque session ID:

```json
{"success":true,"sessionId":"<opaque-session-id>"}
```

For `POST /login`, malformed input returns `400`, duplicate registration or invalid login credentials return `401`, and a request timeout returns `503 Request timed out`. If UserData or Redis is unavailable during message-ID reservation, both registration and login return `503`; Redis failures during session creation and other unexpected UserData failures return `500`.

### Validate session

```json
{"sessionId":"<opaque-session-id>"}
```

A valid session returns `{"success":true}`. A missing or expired session returns `401`; Redis/session storage errors return `503 Session service unavailable`.

### Room routes

Create a room:

```json
{"type":"createRoom","sessionId":"<session-id>"}
```

```json
{"roomId":"12345"}
```

Get members:

```json
{"type":"getRoomInfo","sessionId":"<session-id>","roomId":"12345"}
```

The response currently uses the legacy field `roomId` for the user ID array:

```json
{"success":true,"roomId":["alice","bob"]}
```

Join, leave and start operations use `type` values `joinRoom`, `leaveRoom` and `startGame`, with `sessionId` and `roomId`; successful operations return `{"result":true}`. Join requires a `user_status` entry in `in_lobby`, a `waiting` room and a free seat. Leave requires the user to be in the room; an empty room is deleted. A room has a maximum size of four. Starting requires the host, at least two players, a `waiting` room and all members prepared. These room routes resolve the account from the supplied session ID in Redis.

Set ready state:

```json
{"type":"setPreparation","sessionId":"<session-id>","roomId":"12345","targetStatus":true}
```

The response is `{"status":true}` or `{"status":false}`. The user must be in the room and the room must be `waiting`; setting an already-set value is a no-op, and setting `false` removes the user from the prepared list.

End-game callback:

```json
{"type":"endGame","roomId":"12345"}
```

This callback has no service authentication and should not be exposed to untrusted clients.

The current successful response is `{"status":true}` (not `result`). The handler returns the `SetPreparationResponse` shape. The request requires `type` and `roomId`; it does not require a user session.

Room treats an absent room or a room whose status is neither `in_game` nor `finished` as a successful no-op; `finished` is accepted for cleanup. Gateway still returns HTTP `200` with `{"status":true}`.

## TCP API

Gateway listens on `:26527` inside the container (all interfaces); Compose publishes that port on the host. Each message is framed as `[4-byte big-endian body length][JSON body]`; body size must be from 1 byte through 64 KiB. Protocol version is `"1.0"`. `request_id` is optional input metadata; the server does not echo it in response packets.

Authenticate first with the session ID:

```json
{"version":"1.0","request_id":"auth-001","type":"auth","data":{"token":"<session-id>"}}
```

Heartbeat:

```json
{"version":"1.0","request_id":"hb-001","type":"heartbeat","data":null}
```

Heartbeat renews `user_status:<userId>` to a 30-second TTL. Send it before expiry; every 10 seconds is the current recommendation.

Heartbeat uses Redis `EXPIRE`, not `SET`: if the status key has already expired or was deleted, Redis reports no key to expire but no command error is returned, and Gateway still sends a successful heartbeat response. It does not recreate the status key.

Room chat uses `type: "room"` and a `room_id`; private chat uses `type: "private"` and a recipient user ID. Chat is delivered only to online TCP connections and is not persisted.

The current room-chat handler broadcasts to the user IDs stored in the room without checking that the sending user is a member of that room. `request_id` is accepted but not used for acknowledgements or deduplication; each delivered chat packet gets a Gateway-generated UUID.

TCP error codes include `INVALID_MESSAGE`, `UNAUTHENTICATED`, `AUTHENTICATION_FAILED`, `FORBIDDEN`, `NOT_FOUND`, `VERSION_MISMATCH`, `INTERNAL_ERROR` and `SERVER_CLOSED_ERROR`.

## TCP disconnect handling

When Gateway detects EOF, connection reset, read deadline expiration or another unrecoverable read error, its disconnect handler runs once for that connection. It removes the connection from the local manager and closes the socket. The Room protobuf and server implement a `UserDisconnected` gRPC method, but Gateway startup currently passes `nil` for the disconnect notifier. The running Gateway therefore does not send the RPC, and Room/Redis membership cleanup is not currently triggered by TCP disconnect.

If `UserDisconnected` is invoked directly, Room compares the supplied session with the current `session_account:<user_id>` mapping in Redis; an old session is ignored. Room state changes watch that mapping together with room and user-status keys. A waiting-room disconnect removes the member and status (and deletes an empty room); an in-game disconnect records `connection_status: "disconnected"` and retains membership until game end, when disconnected members are removed and connected members return to `in_room`.

Room's `UserDisconnected` RPC implementation uses its Message ID idempotency service. However, the Gateway does not currently wire the TCP disconnect notifier, so the Room behavior is not reached through the running Gateway. Room-side tests cover the RPC behavior; the running disconnect path only removes the local socket.

## Timeouts

HTTP routes share `GATEWAY_REQUEST_TIMEOUT` (default `10s`) through `http.TimeoutHandler`. Gateway's own Redis calls and downstream UserData/Room gRPC calls receive the request context, and expired HTTP requests return `503 Request timed out`. Some Room Redis operations currently use `context.Background()`, so an HTTP deadline does not necessarily cancel Redis work that has already entered Room.

TCP has separate authentication, idle-read, operation and write deadlines. Override values in the root `.env`; values must be positive Go durations such as `5s` or `1m`.

| Environment variable | Default | Meaning |
|---|---:|---|
| `GATEWAY_REQUEST_TIMEOUT` | `10s` | Total budget for one HTTP request |
| `GATEWAY_GRPC_RETRY_MAX_ATTEMPTS` | `3` | Total attempts for safe downstream gRPC calls, including the first |
| `GATEWAY_GRPC_RETRY_INTERVAL` | `200ms` | Delay between retries of safe downstream calls |
| `GATEWAY_TCP_UNAUTHENTICATED_TIMEOUT` | `10s` | Time to authenticate after TCP connect |
| `GATEWAY_TCP_IDLE_TIMEOUT` | `45s` | Maximum idle time between TCP messages |
| `GATEWAY_TCP_OPERATION_TIMEOUT` | `5s` | Deadline for auth, chat, heartbeat and other TCP operations |
| `GATEWAY_TCP_WRITE_TIMEOUT` | `10s` | Deadline for each TCP write |

Example override:

```env
GATEWAY_REQUEST_TIMEOUT=8s
GATEWAY_GRPC_RETRY_MAX_ATTEMPTS=3
GATEWAY_GRPC_RETRY_INTERVAL=200ms
GATEWAY_TCP_UNAUTHENTICATED_TIMEOUT=12s
GATEWAY_TCP_IDLE_TIMEOUT=60s
GATEWAY_TCP_OPERATION_TIMEOUT=4s
GATEWAY_TCP_WRITE_TIMEOUT=5s
```

Recreate Gateway to apply changes:

```bash
docker compose up -d --build gateway
```

Gateway retries `UNAVAILABLE` for UserData login and Room info lookup, which are safe to repeat. The delay defaults to 200 ms and the maximum is 3 total attempts, within the original request context deadline. Registration and room mutations are not automatically retried. Room mutations carry a Message ID for duplicate-state checking, but a new HTTP request currently gets a new ID, so this does not deduplicate client retries. `DEADLINE_EXCEEDED` and other status codes are not retried.

## gRPC services

Gateway connects to UserData at `userdata:26529` and Room at `room:26528` inside Compose.

UserData RPCs are `UserRegistration` and `UserLogin`, defined in [`proto/user_info/login.proto`](proto/user_info/login.proto). Room RPCs are `GetRoomInfo`, `CreateRoom`, `JoinRoom`, `LeaveRoom`, `SetPreparation`, `StartGame`, `EndGame` and `UserDisconnected`, defined in [`proto/room/room_4_gateway.proto`](proto/room/room_4_gateway.proto). `UserDisconnected` exists in Room but is not wired to Gateway's TCP disconnect handler.

Room mutation RPCs (`CreateRoom`, `JoinRoom`, `LeaveRoom`, `SetPreparation`, `StartGame` and `EndGame`) carry a `message_id`. `GetRoomInfo` is read-only and does not use one. See [Room Message ID workflow](#room-message-id-workflow) for the Redis state flow and its current limits.

UserData maps password-hash/database admission exhaustion to `RESOURCE_EXHAUSTED`, repeated message IDs to `ALREADY_EXISTS`, and missing/invalid message ID state to `FAILED_PRECONDITION`. Gateway login currently exposes these as generic HTTP `500` responses. Gateway and Room gRPC clients use insecure transport credentials; these RPC endpoints have no service authentication.

## State machine and business constraints

```text
TCP auth -> in_lobby
  createRoom -> in_room (creator becomes host)
  joinRoom: in_lobby -> in_room
  leaveRoom: in_room -> in_lobby
  startGame: waiting -> in_game; members -> in_game
  endGame: in_game/finished -> waiting; connected members -> in_room
```

Rooms have four seats. Only the host can start a `waiting` room, and it must have at least two members with every member prepared. `SetPreparation` is valid only for a member in a `waiting` room; repeating the same ready value is a no-op. Room state transitions currently use `waiting` and `in_game`; `finished` is defined and accepted as an input to end-game cleanup, but the normal end-game path transitions directly back to `waiting`.

## Storage

### Redis

| Key | Value | TTL |
|---|---|---:|
| `session:<sessionId>` | `session_account:<accountId>` | 7 days |
| `session_account:<accountId>` | `session:<sessionId>` | 7 days |
| `user_status:<userId>` | User ID and status JSON | Initially 30 seconds; heartbeat renews it |
| `room:<roomId>` | Room JSON | No expiration; deleted when the room becomes empty |
| `message_id:<uuid>` | `uncompleted` or `completed` | 1 hour; reset to 1 hour when marked completed |

User statuses include `in_lobby`, `in_room` and `in_game`; `in_lobby` is created after successful TCP authentication, not by HTTP login. Room status normally transitions between `waiting` and `in_game`; end-game cleanup also accepts `finished`, but normal game-end handling resets directly to `waiting`.

A successful new login removes the previous session keys for the same account before writing the new pair. It does not actively close a TCP socket that authenticated with the old session; a later connection replaces the account's entry in that Gateway process's in-memory connection map. Room status updates make `user_status` persistent (TTL `0`); heartbeat only applies `EXPIRE` and cannot restore a key that has already expired.

TCP `auth` always writes `user_status` as `in_lobby`; it does not reconstruct existing room/game membership. Re-authenticating after reconnect can therefore leave `room:<roomId>` membership inconsistent with the overwritten user status. Similarly, `createRoom` does not check whether the user already belongs to a room before creating another room and replacing their status key.

### UserData Message ID workflow

Gateway creates a UUID for each registration or login request and reserves it with Redis `SET NX`:

```text
key:   message_id:<uuid>
value: uncompleted
TTL:   1 hour
```

Gateway sends that same ID in the UserData gRPC request. Before looking up the user or running BCrypt, `UserService` asks `IdempotencyService` to read the Redis key:

| Redis state | UserData behavior | gRPC result |
|---|---|---|
| `uncompleted` | Continue the operation | Normal response if processing succeeds; business outcomes such as bad credentials may still be `result=false` |
| `completed` | Reject it as already processed | `ALREADY_EXISTS` |
| Key missing, blank ID, or any other value | Reject the invalid state | `FAILED_PRECONDITION` |

For a new registration, UserData hashes the password before opening the database transaction. It then inserts the user and the `messages` row in one MySQL transaction. If the account already exists, it records the request Message ID in a transaction and returns `result=false`. A concurrent account insert is resolved by the unique `uk_users_account_id` constraint; only that constraint is treated as an account conflict.

For login, UserData looks up the account and verifies the password, then records the Message ID in a short MySQL transaction. A valid password, invalid password, or missing account are completed login checks and are recorded; a successful login response then receives a session ID, which Gateway stores separately in Redis.

After the MySQL transaction commits, UserData changes the Redis value to `completed` and resets its TTL to 1 hour. It does not mark the ID complete when validation, BCrypt, or the database transaction fails. If the transaction rolls back, its `messages` row is rolled back too and the Redis value remains `uncompleted` with its original remaining TTL.

The `messages.message_id` column has the unique constraint `uk_messages_id`. Redis provides the request-state check; MySQL remains the final guard if concurrent requests both observe `uncompleted`. A duplicate database Message ID is reported by UserData as `ALREADY_EXISTS`, and a registration transaction that cannot insert its Message row also rolls back the new user.

The MySQL commit and Redis status update are separate operations, not one distributed transaction. If MySQL commits and the subsequent Redis update fails, the database operation is already recorded while Redis may still say `uncompleted`. Also, `completed` requests are rejected rather than receiving the original response: the current Message table stores only the ID and creation time, not a response or login session. Therefore this is duplicate execution protection, not response replay. Gateway retries UserData login on `UNAVAILABLE` using the same request ID; if the first attempt committed but its response was lost, the retry can receive `ALREADY_EXISTS` instead of the original login response. The current HTTP handler maps this and `FAILED_PRECONDITION` to its generic error response.

Gateway initially reserves each Message ID for 1 hour. UserData and Room reset the key's TTL to 1 hour when they mark it `completed`. Uncompleted IDs expire one hour after Gateway creates them; completed IDs expire one hour after completion. The one-day MySQL Message cleanup method is not scheduled and does not control Redis key expiry.

### Room Message ID workflow

Before sending a Room mutation RPC, Gateway generates a UUID and reserves `message_id:<uuid>` in the shared Redis with `SET NX`, value `uncompleted` and a 1-hour TTL. It sends the same ID in the Room gRPC request. Direct Room gRPC callers must reserve the key this way before calling a mutation; a missing key is rejected.

The Room service's `IdempotencyService` checks Redis before running the operation:

| Redis state | Room behavior | gRPC result |
|---|---|---|
| `uncompleted` | Run the mutation; set the value to `completed` with a fresh 1-hour TTL after it succeeds | Normal RPC response |
| `completed` | Reject the repeated ID | `ALREADY_EXISTS` |
| Key missing, blank ID, or any other value | Do not run the mutation | `FAILED_PRECONDITION` |
| Redis unavailable | Do not run the mutation, or report completion-write failure | `UNAVAILABLE` |

This applies to create, join, leave, preparation, start-game and end-game operations. Room info lookup is read-only and does not use Message IDs. If the Room operation returns an error, the ID remains `uncompleted`.

The state read, Room operation and `completed` write are separate steps, not an atomic claim. Two concurrent requests carrying the same `uncompleted` ID can both pass the check and execute. If the Room mutation succeeds but writing `completed` fails, Redis can remain `uncompleted`, so a retry may execute again. Completed requests are rejected; Room does not store or replay the first response. Gateway generates a fresh ID for each new HTTP request, so retrying the HTTP request is not deduplicated by this mechanism. Gateway does not automatically retry Room mutations.

### MySQL

The `users` table stores an auto-increment ID, unique account ID and BCrypt password hash. The `messages` table stores a unique Message ID and its creation time for registration/login transaction tracking. `MessageService` has a method to delete records older than one day, but the current code does not schedule or call it automatically. JPA currently uses `ddl-auto: update` for development; production should use managed schema migrations. UserData uses `MYSQL_DATABASE`, `MYSQL_USER` and `MYSQL_PASSWORD` from Compose.

The JPA entities map `users(id, account_id, password)` with non-null account/password and unique constraint `uk_users_account_id`; `messages(id, message_id, created_at)` has unique constraint `uk_messages_id`. The schema is generated/updated by JPA rather than checked-in SQL migrations.

## MySQL pool and query timeouts

UserData uses HikariCP. Its physical connection pool is capped at 10 connections by default, and callers wait at most 3 seconds to borrow a connection. The JDBC connect timeout is 3 seconds; the JDBC socket I/O timeout is 5 seconds. Hibernate/JPA is configured with a default query timeout of 3 seconds (milliseconds in configuration).

Override these values in the root `.env`:

| Environment variable | Default | Meaning |
|---|---:|---|
| `MYSQL_POOL_MAX_SIZE` | `10` | Maximum Hikari connections |
| `MYSQL_POOL_CONNECTION_TIMEOUT_MS` | `3000` | Maximum wait for a pooled connection, milliseconds |
| `MYSQL_POOL_VALIDATION_TIMEOUT_MS` | `2000` | Maximum connection validation duration; must remain below the acquisition timeout |
| `MYSQL_QUERY_TIMEOUT_MS` | `3000` | JPA query timeout hint, milliseconds |
| `MYSQL_CONNECT_TIMEOUT_MS` | `3000` | MySQL TCP connect timeout, milliseconds |
| `MYSQL_SOCKET_TIMEOUT_MS` | `5000` | MySQL socket I/O timeout, milliseconds |

Recreate UserData to apply changes:

```bash
docker compose up -d --build userdata
```

The pool bounds active database connections and the acquisition timeout bounds how long a caller waits. UserData also applies a bounded admission gate before repository operations; its default is 10 active operations, 10 waiting callers and a 1-second admission wait. Keep its active limit at or below the Hikari maximum so admitted work does not simply accumulate inside Hikari. The JPA query timeout is a JDBC/provider hint, and socket timeout bounds network I/O rather than guaranteeing that MySQL cancels server-side work immediately. Monitor Hikari active, idle and pending connections alongside the database admission metrics, and validate slow-query behavior against an isolated database.

## Database admission control

All repository operations made through `UserService` pass through one fair semaphore. Defaults are aligned with the Hikari pool: at most 10 operations execute at once, at most 10 additional callers wait, and each waiter waits no longer than 1 second. Calls beyond the waiting limit, or calls that time out, fail with gRPC `RESOURCE_EXHAUSTED`; they are not reported as a missing user or successful registration.

Override the admission settings in the root `.env` and recreate UserData:

| Environment variable | Default | Meaning |
|---|---:|---|
| `USERDATA_DATABASE_MAX_CONCURRENCY` | `10` | Maximum simultaneous repository operations; keep aligned with `MYSQL_POOL_MAX_SIZE` |
| `USERDATA_DATABASE_MAX_WAITERS` | `10` | Maximum callers waiting for an admission permit; `0` rejects immediately when all permits are occupied |
| `USERDATA_DATABASE_ACQUIRE_TIMEOUT` | `1s` | Maximum time each caller waits for an admission permit |

The queue is bounded, but these waiting callers still occupy their existing gRPC request threads. The gate does not create a new thread pool. Grafana's **Database admission and bounded waiters** panel shows executing operations, waiters, peak execution concurrency and rejection rates. The Hikari pending metric remains useful for identifying pool contention outside or beyond this gate.

## Password hashing limits

UserData routes both BCrypt `encode()` (registration) and `matches()` (login) through one fair semaphore. Compose defaults are:

| Environment variable | Default | Meaning |
|---|---:|---|
| `USERDATA_PASSWORD_HASH_MAX_CONCURRENCY` | `10` | Simultaneous BCrypt executions; `0` disables the execution limit |
| `USERDATA_PASSWORD_HASH_ACQUIRE_TIMEOUT` | `5s` | Maximum time waiting for an execution permit |
| `USERDATA_PASSWORD_HASH_MAX_WAITERS` | `100` | Maximum queued waiters; `0` rejects immediately when no permit is available |

When all permits are occupied and the waiter limit is reached or its timeout expires, the request fails explicitly; it is not silently treated as a bad password or successful registration. These settings are useful for controlled performance experiments and should be evaluated alongside BCrypt latency, permit wait, throughput, CPU and rejection metrics.

## Development and tests

Go services are separate modules:

```bash
(cd gateway && go test ./...)
(cd room && go test ./...)
```

Gateway tests are split by type: unit tests for retry policies, error classification, TCP framing, and connection lifecycle live under `gateway/test/unit_test`; integration tests for HTTP handlers, UserData/Room gRPC behavior, and Redis-backed session flows live under `gateway/test/integration_test`. The Gateway integration tests use local test servers and a lightweight Redis-protocol stub; they do not require a separately running Redis service. Both suites are included in `go test ./...`.

Run only one Gateway test tier from the repository root with:

```bash
(cd gateway && go test ./test/unit_test)
(cd gateway && go test ./test/integration_test)
```

To measure integration coverage for the main HTTP, authentication, and UserData client paths:

```bash
cd gateway
go test -count=1 \
  -coverpkg=./internal/client/userdata,./internal/service/html/login,./internal/service/html/sessionLogin,./internal/service/auth,./internal/function,./internal/errors \
  -coverprofile=/tmp/gateway-integration.cover ./test/integration_test
go tool cover -func=/tmp/gateway-integration.cover
```

This is scoped coverage for the listed packages, not total Gateway coverage. Room unit tests live under `room/test/unit_test`; integration tests live under `room/test/integration_test` and exercise multi-step room flows through the Redis client. They use an in-process Redis protocol emulator by default so they run without skipping; set `RESILIENCE_REDIS_ADDR` to run them against an isolated Redis server.

```bash
cd room
go test ./test/unit_test
go test ./test/unit_test \
  -coverpkg=./internal/service,./internal/operation,./internal/function \
  -coverprofile=/tmp/room-unit.cover
go tool cover -func=/tmp/room-unit.cover
go test ./test/integration_test -count=1 -v
go test ./test/integration_test -count=1 \
  -coverpkg=./internal/service,./internal/operation,./internal/function \
  -coverprofile=/tmp/room-integration.cover
go tool cover -func=/tmp/room-integration.cover
```

Room unit and integration tests use an in-process Redis emulator by default and need no Redis daemon. Room integration tests also exercise the gRPC handlers through an in-memory transport, including lifecycle calls, leave-room cleanup, message replay rejection, failed-operation retry state, and disconnect room lookup. The emulator does not replace validation against a real Redis server. To do that, set `RESILIENCE_REDIS_ADDR` to an isolated test Redis; tests use unique keys and clean them up. The coverage commands are scoped to the Room service, operation, and function packages, not the whole Room module. Do not point tests at production or a shared development Redis. The `gateway/test/k6/benchmark.js` script requires a k6 build that includes the `k6/x/tcp` extension. It creates persistent test accounts; use a fresh `RUN_ID` for each run and clean only the generated test data afterward.

The heartbeat black-box script is:

```bash
go run scripts/heartbeat_blackbox.go
```

The heartbeat script creates persistent test accounts and a room and does not clean them up. It accepts `BASE_URL` and `TCP_ADDRESS`; `SEED_STATUS=1` additionally writes test status fixtures directly to Redis. Other repository smoke scripts are `bash scripts/curl_api_test.sh` (exercises HTTP routes and writes test accounts/room state) and `bash scripts/resilience-smoke.sh` (stops and restarts UserData and Redis to check bounded outage behavior). Run all black-box and load tests only against an isolated development stack; do not use production or shared Redis/MySQL data.

The K6 script's full default scenario ramps through 10, 25 and 50 VUs; it can be shortened with its environment variables such as `ITERATIONS` and scenario start times. It requires a k6 build with the `k6/x/tcp` extension and creates persistent test accounts. See [`gateway/test/k6/baseline.md`](gateway/test/k6/baseline.md) for recorded run conditions and interpretation notes.

UserData tests use the Maven Wrapper and require JDK 25:

```bash
cd userData/userdata
./mvnw clean verify
```

`verify` runs the Java tests and JaCoCo checks that require 100% line and branch coverage for `UserService`, `MessageService` and `DatabaseConstraintClassifier`. The UserData Dockerfile builds with `mvn package -DskipTests`, so a successful image build does not mean these tests ran.

## Security and current limitations

- The default Compose Redis has no password or TLS; HTTP and gRPC have no TLS/service authentication.
- Compose publishes Gateway, Room gRPC, UserData gRPC, MySQL, Redis, Adminer and RedisInsight on host interfaces; only Prometheus, Grafana and UserData metrics are loopback-bound.
- `/room/endGame` has no internal authentication.
- TCP connection state is held in one Gateway process's memory and is not shared across replicas.
- A new TCP connection for an already-connected user replaces that user's entry in the local connection map; there is no cross-replica connection registry.
- Existing TCP sockets are not revalidated or closed when a later login removes their session key; revoking the Redis token does not revoke an already-authenticated connection.
- TCP re-authentication resets user status to `in_lobby`, and repeated room creation can overwrite the user's current room status without removing the old room membership.
- Chat is not persisted.
- Room chat currently does not verify that the sender belongs to the target room.
- The `game` service is disabled and its TCP message is a placeholder.
- Add request size and field validation, rate limiting, session revocation and fine-grained authorization before production use.
- Metrics and dashboards are configured for local development/load testing. cAdvisor/container throttling metrics are not currently scraped.

## License

MIT License: see [LICENSE](LICENSE).
