# Duverge

[English](README.md) | [中文](README_ch.md)

Duverge is an experimental multiplayer game backend. It contains a Go Gateway, a Go Room service, a Go Game gRPC server, a Java/Spring UserData service, Redis and MySQL. Prometheus and Grafana are included in Docker Compose for service and load-test monitoring.

> This project is under active development. The API, storage format and operational behavior documented here describe the current code, not a stable production contract.

## Contents

- [Gameplay and implementation status](#gameplay-and-implementation-status)
- [Architecture](#architecture)
- [Project layout](#project-layout)
- [End-to-end request workflows](#end-to-end-request-workflows)
- [Request dispatch and error propagation](#request-dispatch-and-error-propagation)
- [Quick start](#quick-start)
- [Monitoring](#monitoring)
- [HTTP API](#http-api)
- [TCP API](#tcp-api)
- [TCP connection processing](#tcp-connection-processing)
- [TCP disconnect handling](#tcp-disconnect-handling)
- [Timeouts](#timeouts)
- [HTTP routing and dependency injection](#http-routing-and-dependency-injection)
- [gRPC services](#grpc-services)
- [State machine and business constraints](#state-machine-and-business-constraints)
- [Storage](#storage)
- [MySQL pool and query timeouts](#mysql-pool-and-query-timeouts)
- [Database admission control](#database-admission-control)
- [Password hashing limits](#password-hashing-limits)
- [Development and tests](#development-and-tests)
- [Security and current limitations](#security-and-current-limitations)
- [License](#license)

## Gameplay and implementation status

Clients manage rooms over Gateway HTTP and send `game` messages over authenticated TCP. After start, preview the map with `mapPreview` before locking the loadout with `playerJoin`. All `playerAction` commands share a per-player sequence. Enable `private_updates` for private state and rebuild the view from fresh snapshots on reconnect.

### Rooms, teams and matchmaking

| `room_type` | Solo (`solo`) | Doubles (`duo`) |
|---|---|---|
| `custom` | Start with 2–4 players | Requires 2v2 |
| `match` | Queue with 1–3 | Queue with 1–3, splitting three into 2+1 by team choice |
| `ranked` | Queue with 1–2 | Queue with 1–2 |
| `league` | Enter alone | Invite one partner |

Set `room_type` and `game_mode` at creation. Use `team_id` (1 or 2) for doubles. While waiting, hosts can use `setMode` and members can `chooseTeam`. Seat swaps require consent via `requestSwap`, `acceptSwap` or `declineSwap`. League partners use `inviteTeammate` and `revokeInvite`. Outside custom rooms, limits apply to the entering party. Matchmaking fills four seats. A `startGame` result with `searching: true` means the search is pending. Use `cancelSearch` to withdraw or `getRoomInfo` to refresh the active room and instance.

### Loadouts, population and clocks

Alongside the hero, choose five distinct templates each for military, production and exploration. Any cost mix works, including five one-cost templates. Recruit repeatedly by template ID. Population and power are separate for each profession. All six values start at zero with no ordinary characters deployed. Spend the profession’s one credit before the two shared points. Unused credits take no population or food and cannot be traded. Gain one free point every 30 seconds by default. Recruitment stays available during battle.

Each match has its own scheduler. Recruitment, production and upkeep intervals vary independently per player. By default Game holds live state in memory and Redis tracks coordination data such as process leases. Players can reconnect while the process survives. Lost matches undergo orphan cleanup. See the lifecycle notes below for optional snapshot recovery and graceful drain.

### Scouting, fog and hidden rewards

Seeded generation picks one of twelve equally likely themes. Special drops are planned and currently disabled.

| Theme | Chinese name | Planned drops |
|---|---|---|
| Glacial Reverie | 冰河旅梦 | Ice crystals, ancient fossils |
| Hans Desert | 汉斯沙漠 | Gold, ancient tablets |
| Raucous Jungle | 喧闹丛林 | Rare seeds, elven relics |
| Paddy Waterlands | 稻中水乡 | Spirit rice, jade lotus |
| Frontier Isle | 极境孤岛 | Coral, exotic beast eggs |
| Emberfall Range | 烬火山脉 | Dragon scales, flame crystals |
| Starfall Abyss | 沉星海渊 | Pearls, shipwreck treasure |
| Twilight Court | 暮光王庭 | Equipment blueprints, historical records |
| Hollow Labyrinth | 幽邃迷窟 | Gems, mysterious minerals |
| Celestial Reach | 云上天境 | Flying creatures, sky crystals |
| Everstill Necropolis | 永寂陵园 | Soul fragments, cursed relics |
| Prismatic Grove | 幻彩菌林 | Mutant spores, rare herbs |

New 21×21 boards use plains and water with 60 resource sites (13.61%). Legacy saves retain their generation rules. Each base has an adjacent berry bush, nearby fresh water and one Origin Ore deposit at each of two distances (1–3 and 5 cardinal steps). The four three-cell-wide border strips extending out from the central 7×7 each hold one mine of each type. The center holds four Origin Ore and two Crystal Ore mines. Total supply is 16 Origin Ore mines (480 units) and six Crystal Ore mines (180 units). Remaining crops are randomized on reachable land.

Each player tracks unknown, discovered (historical) and scouted (live, usable) cells. Expand from scouted cells in four cardinal directions. A broken route preserves knowledge. River crossing requires permission.

With explorers, a cell takes `20 / (exploration population + 1)` seconds before modifiers. Target a cell or direction, or default to a random unknown neighbor. Retargeting retains progress. With no explorers or targets the clock pauses without banking moves.

| Reward | Match minutes | Reset area per spawn |
|---|---|---|
| Tier 1 core | 3, 6, 9, 12 | 4×4 |
| Tier 2 core | 15, 18 | 5×5 |
| Tier 3 core | 20 | 6×6 |
| Mana stone | Every 5 minutes from minute 25 | 7×7 |

Each secret region hides one random reward for the first player to scout its cell. Regions avoid bases. Empty plains become unknown. Scouted hills, water and occupied cells revert to discovered. Revisit cells individually. Only the owner can free trapped workers by scouting again. They cannot work or leave and still consume food.

### Production and famine

Start with 300 food and zero other resources. Each site supports one worker. Per 10 seconds, the 20 berry bushes, 16 wheat fields and two exotic fruit sites yield 15, 30 and 60 food each respectively. Map updates identify these via `crop_kind` (`berry`, `wheat`, `exotic_fruit`). Mines yield 3 Origin Ore or 2 Crystal Ore per 10 seconds. Crops are unlimited. At default rates, depletion takes 100 seconds for Origin Ore and 150 seconds for Crystal Ore. Both mines start with 30 units and return to empty ground on depletion, clearing stale fog markers. Efficiency starts at 1 independently of cost. Round output to whole units. A full uninterrupted cycle is required. Atomic swaps qualify. Recall followed by reassignment or a contest forfeits the cycle.

The first personally scouted fresh water fixes the collection point. Sea water cannot supply it. Start collection within three minutes of opening or losing the source to fog. Manually bind one producer permanently. Every 10 seconds charge 10 food per actual population. Shortfalls accumulate as debt and food income repays debt first. Famine ends once debt and any active water shortage are both cleared.

Famine halves scouting speed, pauses new credits and blocks attacks, defensive deployment and contests. Production, recruitment with existing points, trading and system sales remain available. Clients handle advance warnings.

### Contact, combat and settlement

Scouting another base or working site, observing production start on scouted land or entering a contest establishes permanent bilateral contact. Both sides record the first location, time and cause. Contact enables private chat and directed trades. Partners share vision after contact, keep separate economies and can never attack or contest each other.

Battles run concurrently with independent 15-second deployment windows for two players each. Select troops with `deployBattle`. A soldier can serve in only one battle. Both `confirmBattle` decisions resolve immediately. Timeout uses the current selections and `abandonBattle` commits zero. All deployed troops on both sides are lost, even on a draw.

- Challenge a known occupied site explicitly. Assignments within 500 ms against the same vacant revision can trigger a contest automatically. No third party may join. The winner resumes work. A draw vacates the site. Protection starts at victory and expires 60 seconds after the winner’s next production boundary, or 60 seconds from victory if a new clock starts then.
- Use `attackBase` against a scouted enemy base. Health starts at 10 and stays private. Scouts can see attacks. Each base defends once at a time and gains 60 seconds of protection if it survives. Each point of damage loots 10% of food and both ores, capped at 50%. Destruction transfers all seven stocks. Affected orders are canceled before looting.
- Only eliminated players may `spectate` a full private perspective. Use `stopSpectating` to leave. Solo allows any survivor, doubles only a surviving partner. The last player or team wins. Retryable scorecards include rank, recruitment, losses, scouting, output, pickups, famine duration, attacks, defenses, contests and loot.

### Trade, auctions and system sales

Combat resolves first at equal timestamps. Each player processes one economic event at a time. Auctions precede waiting trades without interrupting active trades. The timer starts when the event heads every participant’s queue.

- Use `tradeCreate` to specify a contact and both sides’ assets and quantities, including gifts and idle soldiers. Allow one offer per target for 10 seconds with no fee. Only the sender’s assets enter escrow. Check payment at `tradeAccept` and refund on `tradeReject`, `tradeCancel` or expiry.
- A starving player may open one `auctionCreate` at a time. Other survivors can submit anonymous bids via `auctionBid` without contact. Start at one food, raise by at least one and restart the five-second window on a valid raise. Only the leading bid is held. Highest wins at expiry. Equal bids use server arrival order with a reproducible draw for identical timestamps.
- `systemSell` pays food immediately. Origin Ore pays 5, Crystal Ore 10, military population 10 per person, tier 1–3 cores 100, 200 and 400 respectively, and mana stones 500 each.

### Technology and remaining work

`upgradeTechnology` advances one level immediately along a single path without spending population or credits. Include at most one optional catalyst (佐合物) per upgrade. It cannot be added retroactively. Upgrade history is private.

| Target level | Origin Ore | Crystal Ore | One additional item |
|---|---:|---:|---|
| 1 | 30 | 0 | None |
| 2 | 30 | 15 | Tier 1 core or mana stone |
| 3 | 60 | 30 | Tier 2 core or mana stone |
| 4 | 60 | 30 | Tier 3 core or mana stone |

The following extension points reserve content that is not enabled in default matches.

- Character catalogs, skills, map restrictions (`AllowsHero`), crossing abilities (`SetRiverCrossing`), intelligence permissions (`Grant`, `Revoke`), base upgrades and repair (`SetBaseStats`, `RepairBase`), special detection (`EstablishContact`) and bounties (`TradeException`) still need content rules.
- `LevelProvider` and `CatalystProvider` reserve ordinary and special technology effects. `DiscoveryProvider` supports hidden catalysts on personal scouting. Spawn rules remain open. At level four, `MutationProvider` reserves mana-consuming mutations without further levels.
- [Random events](game/internal/event) support registration and reproducible selection (`NewRegistry`, `Select`), choice validation (`Choice`), effect plans (`EffectProvider`), checkpoints (`LifecycleCheckpoint`) and private notifications (`NoticeDelivery`). Live event pools, effect execution, match recovery integration and Gateway delivery remain pending.
- Further work includes client match screens and warnings, seasonal ratings, league formats and rewards, match history, replays, housing and production load testing. Matchmaking alone does not award seasonal points.

See the [Game test guide](game/test/README.md) for unit and integration suites and [test/e2e](test/e2e) for cross-service checks. Run these commands from the repository root.

```sh
(cd game && go test ./test/unit/... ./test/integration/...)
(cd gateway && go test -count=1 -run '^TestThemeSync$' ./test/integration_test/router)
```

## Architecture

```text
Client
  ├── HTTP :26526 ─┐
  └── TCP  :26527 ─┴──> Gateway (Go)
                           ├──gRPC stream──> Game (Go) :26531
                           ├──gRPC :26530──> UserData (Java) ──> MySQL :3306
                           │                       └────────────┐
                           ├──gRPC :26529──> Room (Go) ─────────┤
                           └────────────────────────────────────┴──> Redis :6379
                                  sessions / message IDs /
                                    user and room state

Prometheus ──scrapes──> Gateway :9091, Room :9091, UserData :9091
Grafana ──────────────> Prometheus
```

Game runs as a gRPC server on `:26531` in Compose. Gateway maintains one bidirectional `Connect` stream to the Game service. UserData listens on `userdata:26530`.

| Compose service | Technology | Ports | Responsibility |
|---|---|---|---|
| `gateway` | Go | HTTP `26526`, TCP `26527`, metrics `9091` (internal) | External API, JWT auth, TCP auth/chat/heartbeat, room HTTP routes |
| `room` | Go | gRPC `26529`, metrics `9091` (internal) | Room membership, ready state and game state |
| `game` | Go | gRPC `26531` (internal Compose network) | Game instance lifecycle and completion events over the Gateway stream |
| `userdata` | Java 25 / Spring Boot | gRPC `26530`, metrics `9091` (host-bound to `127.0.0.1`) | Registration, BCrypt password verification and database access |
| `redis` | Redis | `6379` | Online user status, room state and business idempotency; Gateway JWT validation is stateless |
| `mysql` | MySQL 8.4 | `3306` | User records |
| `prometheus` | Prometheus | host `127.0.0.1:9090` | Scrapes and stores service metrics |
| `grafana` | Grafana | host `127.0.0.1:3000` | Dashboards backed by Prometheus |
| `adminer` | Adminer | `8080` | Development database UI |
| `redisinsight` | RedisInsight | `5540` | Development Redis UI |

Services use Compose DNS names internally: `gateway`, `game`, `room`, `userdata`, `redis`, and `mysql`. Gateway connects to Game at `game:26531`; Game completion events are forwarded by Gateway to Room. The same stream carries player joins, actions and snapshots.

## Project layout

```text
Duverge/
├── docker-compose.yml
├── gateway/
│   ├── cmd/server/                 # HTTP, TCP and metrics server entry point
│   ├── internal/client/{redis_client,retry,game,room,userdata}/
│   ├── internal/{errors,function,metrics,router,server}/
│   ├── internal/service/html/{health,login,room,serverResponse,sessionLogin}/
│   ├── internal/service/tcp/{auth,chat,connection,game,handler,heartbeat,protocol}/
│   ├── proto/{game,room,userdata}/gen/  # Gateway-generated Go gRPC clients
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
├── scripts/                        # API, heartbeat, resilience and two-round Docker tests
├── test/                           # Legacy Python test Dockerfile only; not a Compose service
├── game/                           # Go match lifecycle, player state, gRPC transport and tests
└── runtime-validation-report.md    # Historical runtime validation snapshot
```

## End-to-end request workflows

1. **Registration and login.** Gateway reserves a message ID in Redis. UserData checks the credentials or creates the account in MySQL. On successful login Gateway issues a short-lived JWT and a refresh token.
2. **TCP authentication and chat.** Send the access token in the first auth frame. Gateway binds the verified identity to the socket and initializes online status. Heartbeats renew the status TTL. Chat uses the local connection registry.
3. **Room and match creation.** The host creates a room, another player joins and both prepare. Room records the instance ID in Redis. Gateway sends START over the existing Game stream and waits for RUNNING. If creation fails, Gateway requests an instance-scoped rollback.
4. **Play and completion.** Send `playerJoin` with the room ID and then `playerAction` with the instance ID and increasing sequence numbers. Game broadcasts state snapshots. Game sends GameCompleted on explicit completion or when a configured test timer expires. Gateway calls Room.EndGame and acknowledges the event so Game can release the instance. The same players can prepare again.

## Request dispatch and error propagation

| Boundary | Client behavior |
| --- | --- |
| HTTP routing | Malformed JSON or unsupported operations generally return 400. Missing or invalid credentials on protected routes return 401. A request timeout returns 503. |
| Room mutations | A reused idempotency key with a different payload returns 409. Room RPC errors generally return 500. A failed Game start returns 503. Check room state before retrying. |
| TCP frames | Gateway checks the frame length, version and identity before dispatch. Protocol errors use a response frame. A rejected game action carries `accepted=false` and an error in the action response. |
| Disconnect | The local connection is removed. Gateway notifies Room with the socket ID. |

## Quick start

Requirements: Docker and Docker Compose. Go 1.26, JDK 25 and Maven are only needed for local development.

Create `.env` beside `docker-compose.yml`:

```env
MYSQL_ROOT_PASSWORD=root
MYSQL_DATABASE=user_data
MYSQL_USER=rin
MYSQL_PASSWORD=change-me
JWT_SECRET=replace-with-a-random-secret-at-least-32-bytes
```

Generate `JWT_SECRET` with `openssl rand -base64 48`. Use local development credentials only. Do not commit real secrets.
Optional overrides are `JWT_ISSUER` (default `gateway`), `JWT_AUDIENCE` (default `game-server`), `JWT_ACCESS_TOKEN_TTL` (default `15m`) and `JWT_SIGNING_ALGORITHM` (currently `HS256` only).

Start all application and monitoring services:

```bash
# Once before first launch, with Python 3 and OpenSSL 3+
python3 scripts/service_certs.py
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

State-changing requests may include an `Idempotency-Key` header (1–200 characters, without leading or trailing whitespace). The Gateway stores an HMAC of the canonical request, rejects a different payload with `409 Conflict`, and replays completed registration or mutation responses. Login always revalidates credentials through UserData and issues a new credential pair. Access JWTs are stateless; Redis stores only SHA-256 hashes of opaque Refresh Tokens. Authenticated mutation scopes use the verified JWT `sub`. Passwords and tokens are not included in idempotency keys or payload hashes. Omitting the header does not deduplicate retries.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/health` | Liveness response (`200 ok`) |
| `POST` | `/login` | Register or login, selected by `type` |
| `POST` | `/auth/refresh` | Rotate a Refresh Token and obtain a new credential pair |
| `POST` | `/auth/logout` | Revoke a Refresh Token family and close the user's current TCP connection |
| `POST` | `/login_session` | Validate a JWT (compatibility route) |
| `POST` | `/room/user` | Create a room |
| `POST` | `/room/room` | Get room info, join, leave or start a game |
| `POST` | `/room/userPreparation` | Set or cancel ready state |

### Register and login

Register:

```json
{"type":"register","accountId":"alice","password":"secret"}
```

Login:

```json
{"type":"login","accountId":"alice","password":"secret"}
```

Successful login returns a Gateway-signed JWT Access Token and an opaque Refresh Token:

```json
{"success":true,"accessToken":"<signed-jwt>","refreshToken":"<opaque-token>","tokenType":"Bearer","expiresAt":"<RFC3339>","expiresIn":900,"sessionId":"<same JWT; legacy alias>"}
```

Gateway limits `POST /login` over a rolling 60 seconds in shared Redis. Login allows 120 attempts per peer IP (`LOGIN_IP_RPM`) and 10 per normalized account. Registration allows 30 per peer IP (`REGISTER_IP_RPM`) and 5 per account. Both limits must pass. Invalid IP settings outside 1..100000 fall back to defaults. The direct peer is used even behind a proxy. HTTP 429 includes seconds until retry. Limiter outages and UserData overload return 503. Each Gateway also caps concurrent login and registration work at 210 combined (AUTH_MAX_INFLIGHT). Database admission precedes transaction creation and covers commit or rollback. Use backoff with jitter and reuse the original registration idempotency key.

For `POST /login`, malformed input returns `400`, duplicate registration or invalid login credentials return `401`, and a recognized downstream deadline error returns `503 Request timed out`. If UserData or the Refresh Token store is unavailable, login returns `503`. Other unexpected UserData errors or JWT signing failures return `500`. Login authentication is independent of Redis Session storage. The route timeout middleware only cancels the request context; it does not automatically write a `503` response.

Login always revalidates credentials through UserData and issues a fresh credential pair. Access JWTs are never stored or checked in Redis; Refresh Tokens are random 256-bit secrets, while Redis stores only their SHA-256 hashes and family metadata for seven days. Each successful refresh atomically rotates both credentials. Reusing a rotated Refresh Token revokes that family. Gateway still reserves a Redis Message ID for UserData's separate business idempotency contract, so login can return `503` if that reservation fails. Configure `JWT_SECRET` with at least 32 bytes. `HTTP_IDEMPOTENCY_HMAC_KEY` protects business idempotency records and should be a high-entropy deployment secret. Use HTTPS for credential exchange in production and store Refresh Tokens in secure client credential storage.

Refresh and logout requests use this body:

```json
{"refreshToken":"<opaque-token>"}
```

`POST /auth/refresh` does not require an Access Token and returns the same credential fields as login. `POST /auth/logout` returns `204`; unknown tokens are treated as idempotent logout. Logout revokes the known token family and closes the corresponding current Gateway TCP connection. Already-issued Access Tokens remain valid until their `exp` time.

### Validate access token

```json
{"sessionId":"<signed-jwt>"}
```

A valid Bearer JWT returns `{"success":true}`. Use `Authorization: Bearer <accessToken>` for protected HTTP requests. For a transition period, room routes and `/login_session` accept the legacy JSON `sessionId` field only when it contains a JWT; Redis Session IDs are no longer valid. Missing, invalid, expired, wrong-issuer or wrong-audience tokens return `401`. The `accessToken` is also returned in the legacy response field `sessionId` so older clients can migrate without changing response parsing.

### `POST /profile/themes`

Send `Authorization: Bearer <accessToken>`. Use `{}` to read yourself. Add up to 100 public profile IDs in `ids`, each nonblank and at most 128 bytes. Only the authenticated account can be updated. This example writes all three groups and reads two other profiles.

```json
{"ids":["alice","bob"],"save":true,"card":2,"home":1,"savePortrait":true,"portrait":3,"frame":0,"saveBio":true,"nickname":"Kai","signature":"Hello"}
```

Each flag replaces its group. Use `save` (`card` 0–5, `home` 0–4), `savePortrait` (`portrait` 0–8, `frame` 0–4) or `saveBio` (`nickname` 1–12, `signature` 0–32). Other groups stay unchanged. Text limits count UTF-16 code units after trimming. Control characters and line or paragraph separators are invalid.

Responses contain `self` and `items` in `ids` order. Missing values default to zero or empty strings. `hasPortrait` and `hasBio` indicate saved groups. Redis keys are `profile:theme:v1:<id>`, `profile:portrait:v1:<id>` and `profile:bio:v1:<id>`. Responses use `no-store`. Invalid input, unknown fields or bodies over 32 KiB return 400, authentication failures 401, wrong methods 405 and Redis failures 503.

### Room routes

Create a room:

```json
{"type":"createRoom","room_type":"custom","game_mode":"solo","sessionId":"<signed-jwt; prefer Authorization: Bearer>"}
```

```json
{"roomId":"12345"}
```

Get members:

```json
{"type":"getRoomInfo","sessionId":"<signed-jwt; prefer Authorization: Bearer>","roomId":"12345"}
```

Read `active_room_id`, `user_ids`, `room_type`, `game_mode`, `teams`, `maximum_size`, `status` and `game_instance_id`. The legacy `roomId` also carries the user list. Partial response below.

```json
{"success":true,"roomId":["alice","bob"]}
```

Use `joinRoom`, `leaveRoom` and `startGame` with `roomId` and the authenticated JWT. Join requires a free seat in a waiting room and lobby status. A successful start returns `gameInstanceId` for a running match or `searching: true` while matchmaking.

Set ready state:

```json
{"type":"setPreparation","sessionId":"<signed-jwt; prefer Authorization: Bearer>","roomId":"12345","targetStatus":true}
```

The response is `{"status":true}` or `{"status":false}`. The user must be in the room and the room must be `waiting`; setting an already-set value is a no-op, and setting `false` removes the user from the prepared list.

Create, join, leave, start-game and preparation mutations accept the same `Idempotency-Key` header. The key is scoped to the authenticated UserID obtained from verified JWT claims; the bearer token is excluded from the payload hash. Completed responses are retained for 24 hours by default. Reuse the key with a different operation or business payload to receive `409 Conflict`. `getRoomInfo` and `/login_session` are not covered by this client idempotency API. Omitting the header keeps legacy behavior.

## TCP API

Gateway listens on `:26527` inside the container (all interfaces); Compose publishes that port on the host. Each message is framed as `[4-byte big-endian body length][JSON body]`; body size must be from 1 byte through 64 KiB. Protocol version is `"1.0"`. `request_id` is optional input metadata; game join and action replies echo it.

Authenticate first with the JWT Access Token. Login may include an optional `deviceId`; successful login returns `loginSessionId` alongside the existing `sessionId` alias (which still contains the Access Token). TCP auth accepts the existing `data.token` and an optional `loginSessionId`; new Access Tokens are also mapped to their login session by JWT `jti`, so clients can omit the new field during migration.

```json
{"version":"1.0","request_id":"auth-001","type":"auth","data":{"token":"<signed-jwt>","loginSessionId":"<login-session-id>"}}
```

Heartbeat:

```json
{"version":"1.0","request_id":"hb-001","type":"heartbeat","data":null}
```

Heartbeat renews expiring lobby status for 30 seconds and socket ownership for 24 hours. Persistent membership stays persistent.

Heartbeat uses Redis `EXPIRE`, not `SET`: if the status key has already expired or was deleted, Redis reports no key to expire but no command error is returned, and Gateway still sends a successful heartbeat response. It does not recreate the status key.

Room chat uses `type: "room"` and a `room_id`; private chat uses `type: "private"` and a recipient user ID. Chat is delivered only to online TCP connections and is not persisted.

The current room-chat handler broadcasts to the user IDs stored in the room without checking that the sending user is a member of that room. `request_id` is accepted but not used for acknowledgements or deduplication; each delivered chat packet gets a Gateway-generated UUID.

TCP error codes include `INVALID_MESSAGE`, `UNAUTHENTICATED`, `AUTHENTICATION_FAILED`, `FORBIDDEN`, `NOT_FOUND`, `VERSION_MISMATCH`, `INTERNAL_ERROR` and `SERVER_CLOSED_ERROR`.

## TCP connection processing

`handler.HandleConnection` coordinates one persistent connection: it applies the unauthenticated and idle read deadlines, loops over framed messages, delegates each decoded message, and runs disconnect cleanup when the loop ends. It does not own detailed JSON parsing, authentication rules or per-message business dispatch.

The components live together in `gateway/internal/service/tcp/handler`:

- `DecodeMessage` calls `connection.ReadMessage` to read one length-prefixed frame, then decodes the JSON into `protocol.Message`. The existing `io.ReadFull` framing behavior is preserved, so partial TCP reads are supported. Invalid JSON is recoverable when the frame has been read successfully; the handler sends `INVALID_MESSAGE` and continues.
- `ValidateMessage` checks the protocol version and returns a structured `ProtocolError`. Existing auth and chat handlers continue to validate their payload fields; the refactor does not add new wire constraints.
- `Processor` coordinates version validation, authentication state and dispatch for one session. Its `Authenticator` and `RequestDispatcher` interfaces allow unit tests to use fakes. The TCP auth service validates the JWT using the shared Gateway Auth service and binds only the verified `sub` to that connection before adding it to `ConnectionManager`.
- The request dispatcher routes chat and heartbeat to their existing business handlers, forwards authenticated game messages, and turns unsupported types into the existing error response.
- The response writer uses the existing protocol response encoders and `Session.WriteMessage`, preserving JSON shapes, length-prefix framing, write deadlines and serialized writes.

Authentication failure and version mismatch still send their existing error packet and close that connection. Ordinary message errors keep the connection open. Session identity remains on the individual `connection.Session`; no connection state is shared between processors. `DisconnectHandler` still owns one-time local cleanup and the best-effort Room notification.

## Recruitment and private updates

Opt in with `private_updates: true` on every `playerJoin` or `playerReconnect`. Omitting the flag keeps the legacy public stream. The flag subscribes the authenticated connection to views the server has already authorized. It grants no access to other players.

```json
{"version":"1.0","type":"game","request_id":"j1","data":{"type":"playerJoin","room_id":"12345","private_updates":true}}
```

Use the instance ID from the join response. Movement and recruitment share one sequence per player. Rejections leave it unchanged. If the result is uncertain, reconnect and read your authoritative sequence before retrying.

```json
{"version":"1.0","type":"game","request_id":"r1","data":{"type":"playerAction","room_id":"12345","instance_id":"match","sequence":1,"action_type":"recruit","payload":{"template_id":"production-2","quantity":1}}}
```

- Players start without units. Each profession has five distinct templates of any cost (1–5). Recruit 1–100 copies by template_id. Legacy profession and cost requests require a unique match. The owner starts with one dedicated point per profession (view.recruitment.dedicated) and two free points. Only free points accrue and count toward balance, total_earned and total_spent. The example uses one production point and one free point to recruit the first producer (1.8 power).
- `GAME_INITIAL_FOOD` defaults to 300. Other starting balances are zero. `food`, `origin_ore`, `crystal_ore`, `tier1_core`, `tier2_core`, `tier3_core` and `mana_stone` are whole units. Recruitment points are separate. `GAME_RECRUITMENT_AMOUNT` defaults to 1 per `GAME_RECRUITMENT_INTERVAL` (30s). A late first join includes the completed cycles since match creation. Pausing freezes progress and still permits spending.
- `actionResponse` identifies the accepted or rejected request. Asynchronous pushes can arrive before or after it. `privateStateUpdate` carries your own state. `playerViewUpdate` carries the authorized subset for one other player. Neither uses the public `gameStateUpdate` revision. In `data.state`, keep the latest `revision` per instance, `viewer_id` and `target_id`. Clear local views on join or reconnect. Replace the entire target view on each newer update. Missing fields are unknown, explicit zeros are known, and an empty `view` revokes all previous fields.
- The owner's `view.recruitment` includes `balance`, `total_earned`, `total_spent`, `amount`, `interval_ms`, `next_at_unix_ms` and `paused`. A stopped timer has no next payment. An authorized observer sees only the balance. Each profession has a population count and a separate effective power in thousandths, so 2800 represents 2.8. Clients cannot grant visibility.
- If an update exceeds the 64 KiB TCP frame limit, its type gains a `Part` suffix. Group parts by instance, type, viewer, target and revision. Decode each `data.state.data` from base64 and concatenate in zero-based `index` order. Only parse and apply the JSON state after all `total` parts arrive. Discard incomplete groups on reconnect.

Run `python3 test/e2e/match_e2e.py --recruitment` for a two-client test with a one-second recruitment period in a disposable Docker project.

## TCP disconnect handling

TCP authentication requires Room.UserConnected to register ownership in Redis. A reconnect with a valid JWT returns room_id and instance_id in the auth response data when membership survives. For a previously joined match, send this frame with the returned IDs.

```json
{"version":"1.0","type":"game","request_id":"resume-1","data":{"type":"playerReconnect","room_id":"12345","instance_id":"match"}}
```

On an accepted reconnectResponse, replace local state with the snapshot and continue at your player's sequence + 1. Reconnection preserves the deadline. A first-time participant must use playerJoin. Waiting-room disconnects release the seat and transfer host ownership when needed.

Each account has at most one active TCP game connection within a Gateway process. Authenticating a new connection atomically replaces and closes the old socket; this does not revoke either device's refresh-token session. Logout revokes only the matching login session and disconnects the current owner only when its session ID matches. Disconnect cleanup checks the connection generation, so a late disconnect from a replaced socket cannot remove its successor. TCP ownership is currently process-local (the supplied Compose configuration has one Gateway); multi-Gateway deployments need a shared ownership registry and cross-node close notification. Room stores the current socket ID in Redis and rejects stale disconnects.

Disconnect behavior follows the user's current room/game state:

- A user outside a room, or already removed, is treated as a successful no-op.
- In a waiting room, Room removes the member and their `user_status:<user_id>` state in a Redis transaction. An empty room is deleted.
- During a game, Room retains membership and game state, records the user as disconnected, and keeps the status persistent until game end.
- At game end, disconnected members and their user-status keys are removed; connected members return to the waiting state. Repeating end-game cleanup leaves the resulting state unchanged.

Room uses its existing Message ID idempotency service for the disconnect RPC. Redis read/write failures are returned as errors; they are not reported as successful cleanup. Room integration tests cover its disconnect RPC behavior. Retries are bounded. A process crash or long outage can prevent delivery.

## Timeouts

Gateway registers every HTTP route through one route-registration function, which applies each route's policy centrally. `GET /health` has no additional timeout. Other HTTP routes use `GATEWAY_REQUEST_TIMEOUT` (default `10s`), and the derived request context is passed to downstream gRPC and Redis calls. The timeout middleware cancels that context when its deadline expires; cancellation is cooperative and does not forcibly stop a handler or automatically produce an HTTP `503`. For example, `/login` maps a downstream deadline error it receives to `503 Request timed out`; other handlers may return their existing error response. The HTTP response therefore depends on whether the handler and downstream operation observe and report cancellation.

TCP has separate authentication, idle-read, operation and write deadlines. Override values in the root `.env`; values must be positive Go durations such as `5s` or `1m`.

| Environment variable | Default | Meaning |
|---|---:|---|
| `GATEWAY_REQUEST_TIMEOUT` | `10s` | Total budget for one HTTP request |
| `HTTP_IDEMPOTENCY_LOGIN_TTL` | `15m` | Completed login idempotency record retention |
| `HTTP_IDEMPOTENCY_REGISTER_TTL` | `720h` | Completed registration idempotency record retention |
| `HTTP_IDEMPOTENCY_MUTATION_TTL` | `24h` | Completed authenticated mutation record retention |
| `HTTP_IDEMPOTENCY_HMAC_KEY` | `MYSQL_PASSWORD` in Compose | Key the canonical request HMAC stored for payload validation |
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

Gateway retries `UNAVAILABLE` for UserData login and Room info lookup, which are safe to repeat. The delay defaults to 200 ms and the maximum is 3 total attempts, within the original request context deadline. Registration and room mutations are not automatically retried by the gRPC retry policy. For HTTP client retries, sending the same `Idempotency-Key` reuses the original MessageID and replays or recovers the original response; requests without that header retain the legacy behavior and are not deduplicated. `DEADLINE_EXCEEDED` and other status codes are not retried automatically.

## HTTP routing and dependency injection

`router.NewHTTPRouter` is the HTTP composition point: it registers all existing paths through `RegisterRoute`, applies each route's `RoutePolicy`, and constructs handlers with their dependencies. Concrete clients are created in `cmd/server/main.go` and passed through `server.HttpServer` to the router.

HTTP handlers depend on small interfaces declared close to the consuming code. The login handler uses UserData, Message ID and JWT service interfaces. Room handlers receive identity from the shared JWT middleware context. Handlers do not import the concrete Redis, UserData or Room clients.

`adapter/redisstore.HTTPStore` implements Message ID and HTTP idempotency interfaces using Redis business records; it no longer provides authentication Session storage or lookup. The existing UserData client implements the login interface directly. The Room client exposes direct methods for the Room RPCs used by HTTP handlers, so handlers no longer call `GetClient()` to reach the generated gRPC client. This keeps concrete implementation selection in the composition path while allowing handlers to use fakes in unit tests.

## gRPC services

Gateway connects to UserData at `userdata:26530` and Room at `room:26529` inside Compose.

UserData RPCs are `UserRegistration` and `UserLogin`, defined in [`proto/user_info/login.proto`](proto/user_info/login.proto). Room RPCs are `GetRoomInfo`, `CreateRoom`, `JoinRoom`, `LeaveRoom`, `SetPreparation`, `StartGame`, `EndGame`, `UserConnected` and `UserDisconnected`, defined in [`proto/room/room_4_gateway.proto`](proto/room/room_4_gateway.proto).

### Game server

Game and Gateway use the existing bidirectional `GameService.Connect` stream for completion handoff. Game sends `GameCompleted`; Gateway calls Room's existing `RoomService.EndGame` RPC and returns `GameCompletionAck` on the same stream. Gateway retries `UNAVAILABLE` Room failures with the same idempotency ID and reconnects the Game stream with bounded backoff. The match timer invokes `Server.CompleteInstance` at the configured deadline. Room returns a `game_instance_id` at start, which Game associates with the room. On eventual notification failure, the instance remains in `FINISHING` and may be retried with the same completion ID. With GAME_REDIS_ADDR configured, Game replays unacknowledged completions after a process crash. Compose starts Game and configures Gateway's Game stream address.

```bash
cd game
go run ./cmd/game
```

By default it reads [`game/config/config.yaml`](game/config/config.yaml) and listens on `0.0.0.0:26531`. Set `GAME_CONFIG` to use another YAML config path. The server supports graceful shutdown on SIGINT/SIGTERM. Build it with `cd game && go build ./...`. The stream contract and message definitions are documented in [`game/proto/README.md`](game/proto/README.md).

When running Gateway outside Compose, set `GATEWAY_GAME_GRPC_ADDR` to the reachable Game gRPC address (for example, `127.0.0.1:26531`).

UserData maps password-hash/database admission exhaustion to `RESOURCE_EXHAUSTED`, repeated message IDs to `ALREADY_EXISTS`, and missing/invalid message ID state to `FAILED_PRECONDITION`. Gateway maps admission exhaustion to HTTP `503` with `Retry-After: 1`. Internal gRPC uses mTLS.

## State machine and business constraints

```text
TCP auth -> in_lobby
  createRoom -> in_room (creator becomes host)
  joinRoom: in_lobby -> in_room
  leaveRoom: in_room -> in_lobby
  startGame: waiting -> in_game; members -> in_game
  endGame: in_game/finished -> waiting; connected members -> in_room
```

The host can start a `waiting` room once everyone is prepared and the party meets the room and mode requirements. `SetPreparation` is valid only for a member in a `waiting` room; repeating the same ready value is a no-op. Room state transitions currently use `waiting` and `in_game`; `finished` is defined and accepted as an input to end-game cleanup, but the normal end-game path transitions directly back to `waiting`.

## Storage

### Redis

| Key | Value | TTL |
|---|---|---:|
| `user_status:<userId>` | User ID and status JSON | Lobby TTL 30 seconds, persistent while in a room |
| `room:<roomId>` | Room JSON | No expiration; deleted when the room becomes empty |
| `message_id:<uuid>` | `uncompleted` / `processing` / `completed`; UserData and Room atomically claim as `processing` | 1 hour; processing preserves the TTL and completion resets it to 1 hour |
| `message_id_lease:<uuid>` | UserData or Room owner token and `lease_until` timestamp | Same expiration as the reservation key; lease is 30 seconds |
| `idempotency:<sha256(scope, key)>` | HTTP idempotency JSON record; no raw client key or credentials | No expiry while `PROCESSING`; completed TTL depends on endpoint |
| `message_result:<uuid>` | Room's original mutation response payload | 24 hours |

User statuses include `in_lobby`, `in_room` and `in_game`; `in_lobby` is created after successful TCP authentication, not by HTTP login. Room status normally transitions between `waiting` and `in_game`; end-game cleanup also accepts `finished`, but normal game-end handling resets directly to `waiting`.


A live room membership survives socket replacement.

### UserData Message ID workflow

For requests carrying `Idempotency-Key`, Gateway atomically creates the idempotency record and reserves its internal UUID MessageID. Requests without the header keep the legacy flow, which creates a UUID and reserves it with Redis `SET NX`:

```text
key:   message_id:<uuid>
value: uncompleted
TTL:   1 hour
```

Gateway sends that same ID in the UserData gRPC request. `UserService` first checks MySQL for a completed `messages` row. If one exists, it replays the stored result and repairs Redis to `completed`. Otherwise it atomically claims the Redis key before looking up the user or running BCrypt:

| Redis state | UserData behavior | gRPC result |
|---|---|---|
| `uncompleted` | Atomically change to `processing`, then continue | Normal response if processing succeeds; business outcomes such as bad credentials may still be `result=false` |
| `processing` | Reject a concurrent request | `ABORTED` |
| `completed` with a stored result | Return the stored result | Normal RPC response |
| Key missing, blank ID, or any other value | Reject the invalid state | `FAILED_PRECONDITION` |

For a new registration, UserData hashes the password before opening the database transaction. It then inserts the user and the `messages` row in one MySQL transaction. If the account already exists, it records the request Message ID in a transaction and returns `result=false`. A concurrent account insert is resolved by the unique `uk_users_account_id` constraint; only that constraint is treated as an account conflict.

For login, UserData looks up the account and verifies the password, then records the Message ID in a short MySQL transaction. Gateway uses the successful result and account ID to issue an Access Token; the legacy `session_id` response field is ignored for authentication.

The business work and its `messages` completion row commit in MySQL before Redis is changed to `completed`. If validation, BCrypt, or the database transaction fails, UserData releases its Redis claim back to `uncompleted`, preserving the remaining TTL. If the MySQL transaction rolls back, its `messages` row rolls back too.

The `messages.message_id` column has the unique constraint `uk_messages_id`. Redis serializes concurrent UserData requests by atomically changing `uncompleted` to `processing`; MySQL does not acquire a processing claim. Its unique constraint remains a data-integrity guard, and a registration transaction that cannot insert its Message row also rolls back the new user.

The MySQL commit and Redis status update are separate operations, not one distributed transaction. If MySQL commits and the subsequent Redis status update fails, a retry finds the completed MySQL row first, restores Redis completion, and replays the stored business result without repeating registration or password verification. The `messages` row stores operation type and result. A successful login causes Gateway to issue a fresh JWT after UserData validates the credentials. Login responses are not cached in Redis; registration and business mutation responses still follow their idempotency retention policy. MySQL Message rows are cleaned up after 31 days, which covers the default 30-day registration replay period.

Gateway initially reserves each Message ID for 1 hour. UserData and Room preserve the existing TTL while the ID is `processing`, and reset it to 1 hour when they mark it `completed`. Either service can reclaim an expired lease while the reservation key still exists. Uncompleted IDs expire one hour after Gateway creates them; completed IDs expire one hour after completion. UserData cleans MySQL Message rows older than 31 days every day at 03:00; this schedule does not control Redis key expiry.

### Room Message ID workflow

Before sending a Room mutation RPC, Gateway generates a UUID and reserves `message_id:<uuid>` in the shared Redis with `SET NX`, value `uncompleted` and a 1-hour TTL. It sends the same ID in the Room gRPC request. Direct Room gRPC callers must reserve the key this way before calling a mutation; a missing key is rejected.

The Room service's `IdempotencyService` uses `WATCH` on both the status and lease keys. In one `WATCH`/`MULTI` transaction it claims `uncompleted` as `processing` and writes an owner token with `lease_until`. An expired Room lease can be taken over the same way:

| Redis state | Room behavior | gRPC result |
|---|---|---|
| `uncompleted` | Atomically change to `processing` and write a 30-second lease, then run the mutation; set `completed` and delete the lease after success | Normal RPC response |
| `processing` with expired lease | Atomically replace the owner token and `lease_until`, then run the mutation | Normal RPC response |
| `processing` | Reject a concurrent request with the same ID; it does not run the mutation | `ABORTED` |
| `completed` with a retained result | Return the original mutation result | Normal RPC response |
| Key missing, blank ID, or any other value | Do not run the mutation | `FAILED_PRECONDITION` |
| Redis unavailable | Do not run the mutation, or report claim/completion failure | `UNAVAILABLE` |

This applies to create, join, leave, preparation, start-game and end-game operations. Room info lookup is read-only and does not use Message IDs. If the Room operation returns an error, Room atomically releases the claim back to `uncompleted`.

The claim is atomic, so only one concurrent request with a given ID runs the mutation. Each mutation transaction watches the lease key and checks its owner token and deadline; Room room/user-state changes, `processing` → `completed`, lease deletion and a `message_result:<uuid>` response value are committed together. A process crash after claiming leaves `processing` until the 30-second lease expires; the next request can take over, provided the reservation key has not expired. A repeated completed MessageID returns the stored response for 24 hours. HTTP clients can recover the original mutation response after a Gateway crash by retrying with the same `Idempotency-Key`; the Gateway reuses the original MessageID. This does not claim distributed exactly-once execution across Redis and MySQL.

### MySQL

The `users` table stores an auto-increment ID, unique account ID and BCrypt password hash. The `messages` table stores a unique Message ID and the operation type/result needed to replay registration and login outcomes. It does not store session IDs. UserData deletes Message rows older than 31 days in a daily 03:00 cleanup. JPA currently uses `ddl-auto: update` for development; production should use managed schema migrations. UserData uses `MYSQL_DATABASE`, `MYSQL_USER` and `MYSQL_PASSWORD` from Compose.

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

The pool bounds active database connections and the acquisition timeout bounds how long a caller waits. UserData also applies a bounded admission gate before repository operations; its default is 10 active operations, 200 waiting callers and a 1-second admission wait. Keep its active limit at or below the Hikari maximum so admitted work does not simply accumulate inside Hikari. The JPA query timeout is a JDBC/provider hint, and socket timeout bounds network I/O rather than guaranteeing that MySQL cancels server-side work immediately. Monitor Hikari active, idle and pending connections alongside the database admission metrics, and validate slow-query behavior against an isolated database.

## Database admission control

All repository operations made through `UserService` pass through one fair semaphore. Defaults are aligned with the Hikari pool: at most 10 operations execute at once, at most 200 additional callers wait, and each waiter waits no longer than 1 second. Calls beyond the waiting limit, or calls that time out, fail with gRPC `RESOURCE_EXHAUSTED`; they are not reported as a missing user or successful registration.

Override the admission settings in the root `.env` and recreate UserData:

| Environment variable | Default | Meaning |
|---|---:|---|
| `USERDATA_DATABASE_MAX_CONCURRENCY` | `10` | Maximum simultaneous repository operations; keep aligned with `MYSQL_POOL_MAX_SIZE` |
| `USERDATA_DATABASE_MAX_WAITERS` | `200` | Maximum callers waiting for an admission permit; `0` rejects immediately when all permits are occupied |
| `USERDATA_DATABASE_ACQUIRE_TIMEOUT` | `1s` | Maximum time each caller waits for an admission permit |

The queue is bounded, but these waiting callers still occupy their existing gRPC request threads. The gate does not create a new thread pool. Grafana's **Database admission and bounded waiters** panel shows executing operations, waiters, peak execution concurrency and rejection rates. The Hikari pending metric remains useful for identifying pool contention outside or beyond this gate.

## Password hashing limits

UserData routes both BCrypt `encode()` (registration) and `matches()` (login) through one fair semaphore. Compose defaults are:

| Environment variable | Default | Meaning |
|---|---:|---|
| `USERDATA_PASSWORD_HASH_MAX_CONCURRENCY` | `10` | Simultaneous BCrypt executions; `0` disables the execution limit |
| `USERDATA_PASSWORD_HASH_ACQUIRE_TIMEOUT` | `5s` | Maximum time waiting for an execution permit |
| `USERDATA_PASSWORD_HASH_MAX_WAITERS` | `200` | Maximum queued waiters; `0` rejects immediately when no permit is available |

When all permits are occupied and the waiter limit is reached or its timeout expires, the request fails explicitly; it is not silently treated as a bad password or successful registration. These settings are useful for controlled performance experiments and should be evaluated alongside BCrypt latency, permit wait, throughput, CPU and rejection metrics.

### Map preview before joining

After START, authenticated room members can send a TCP game frame before locking their loadout.

```json
{"version":"1.0","type":"game","data":{"type":"mapPreview","room_id":"12345"}}
```

The `mapPreviewResponse` returns the instance ID and two public fields in `data.state`, `map_theme` and `map_theme_zh`. This read does not join the match, reserve a spawn or expose coordinates. Existing clients can still join directly.

#### Private maps and fog

Include `"private_updates":true` in the data of each `playerJoin` and `playerReconnect` to subscribe. Each instance and viewer has an independent map revision. The initial map contains the base at (0,0) and one adjacent crop.

- Replace the whole map on `mapSnapshot`, even when reconnecting at the same revision.
- For `mapUpdate` and `fogUpdate`, replace cells in `tiles` by relative coordinates and forget all cells in `hidden`. Apply a patch only if `base_revision` matches the local map revision, then advance to `revision`. A patch can combine several changes.
- For messages ending in `Part`, decode each Base64 payload in zero-based index order. Concatenate all `total` parts before decoding JSON. Use `playerReconnect` to restore a missing baseline.
- A `discovered` tile holds historical intelligence. A `scouted` tile provides live resources and remains usable after a route is cut. Only direct fog coverage clears knowledge. Scouting and intelligence changes are server-side operations.

#### Exploration actions

Random scouting starts on first admission. Each player has one clock with a base period of 20 seconds divided by one plus the exploration population. Zero explorers or no legal targets pauses the clock. Retargeting preserves its deadline. Changes to population and speed preserve the completed fraction.

```json
{"version":"1.0","type":"game","data":{"type":"playerAction","room_id":"12345","instance_id":"game-example","sequence":1,"action_type":"explore","payload":{"mode":"directional","x":8,"y":6}}}
```

Use `random` without coordinates, `manual` for one frontier cell, or `directional` for a destination, including points beyond the map. Coordinates are integers relative to the base. Directional selection breaks Manhattan distance ties randomly. Completing a manual target or reaching a destination restores random scouting.

Actions share the movement and recruitment sequence. Rejected actions do not consume it. Opt in with `private_updates: true` on each join and reconnect. The private `explorationUpdate` carries relative targets, population, mode, pause state, interval and remaining milliseconds, plus the active deadline in Unix milliseconds. Track its revision separately from inventory and maps.

By default matches have no deadline and snapshots omit `ends_at_unix_ms`. Use a positive `GAME_MATCH_DURATION` for timed tests. The last surviving player or team wins.

### Water and famine

Known water tiles carry `water_kind` of `fresh` or `sea`. Both use the same river crossing permission. Only scouting fresh water locks the player's permanent source. Reports and sea tiles cannot establish a source. Each player can independently use the same fresh tile.

Assign one idle production character by its local roster ID. Use the next movement sequence number. Assignment is permanent.

```json
{"version":"1.0","type":"game","data":{"type":"playerAction","room_id":"12345","instance_id":"game-example","sequence":2,"action_type":"assignWater","payload":{"character_id":"2"}}}
```

With `private_updates: true`, track `survivalUpdate` revisions independently. The owner's water record includes a status, relative position once known, local worker ID once bound and an active deadline in Unix milliseconds when applicable. Countdown displays should use the deadline between updates. The initial grace period runs for 180 seconds from match creation. Concealing an operating source starts a new 180-second period. The owner's scouting of the same tile restores supply automatically.

Each actual character consumes 10 food per 10 seconds by default, starting on first admission. Idle, trapped and water workers count. Heroes and unused recruitment points do not. Changes to population and rates are prorated, with a single rounding at settlement. When harvest and consumption coincide, food arrives first. Any unmet cost accumulates as interest-free food debt. All food credits pay debt before adding to stock. Finishing a cycle with exactly zero stock and no debt is sufficient.

Subscribed private views include `food_debt`, `food_consumption` and `food_production`. The latter two contain `amount` and `interval_ms` at current staffing. Each field can be granted independently. Run `python3 test/e2e/match_e2e.py --food-debt` to check two clients across eleven real consumption cycles.

Water shortage or outstanding food debt pauses recruitment income and halves exploration speed once. Saved recruitment points remain spendable. The famine record lists active reasons. Both shortages must clear to lift the penalty.

### Production actions and private updates

Use the next shared `playerAction` sequence, integer coordinates relative to your own base and a local decimal character ID. Rejected actions leave the sequence available for retry. Each action accepts exactly the fields shown.

| Action | Example payload | Effect |
| --- | --- | --- |
| `assignProduction` | `{"character_id":"2","x":1,"y":0}` | Assign an idle producer to a vacant scouted crop or mine |
| `recallProduction` | `{"x":1,"y":0}` | Release the producer and forfeit this cycle at that site |
| `transferProduction` | `{"from":{"x":1,"y":0},"to":{"x":2,"y":0}}` | Move to a vacant site |
| `replaceProduction` | `{"character_id":"4","x":1,"y":0}` | Hand over directly to an idle producer |
| `swapProduction` | `{"from":{"x":1,"y":0},"to":{"x":2,"y":0}}` | Exchange two of your own workers atomically |

The first assignment starts the player's production cycle. Each crop or mine must stay staffed for the whole cycle. Direct replacement and swapping preserve continuity and weight each worker's contribution by time. Recall followed by immediate reassignment forfeits that site's yield. Fog trapping also interrupts work. Water assignments remain permanent.

With `private_updates: true`, consume `productionUpdate` as a full owner snapshot with its own revision cursor. Reset the cursor when rejoining. Reassemble oversized `productionUpdatePart` messages in index order. The `production` and `consumption` clocks include `interval_ms`, `remaining_ms`, `paused` and an active `due_unix_ms`. Use the deadline for local countdowns. The snapshot includes food debt, current full-cycle consumption and production rates, and a `workers` list. Efficiency uses integer percentages. Check `eligible` for current-cycle continuity. Only scouted map cells can carry `occupied: true`. Replace each patched cell, clearing any previous occupancy when absent.

Run `python3 test/e2e/match_e2e.py --production` for a two-client Docker check.

### Resource contests

Use the existing Gateway `playerAction` envelope and the shared sequence. On scouted farms and mines, read `control`, `tile_revision`, `controlled_by_me` (defaults to false) and `protected_until_unix_ms` when present. Clear these fields when a tile leaves live vision.

| Action | Example payload | When to send |
| --- | --- | --- |
| `assignProduction` | `{"character_id":"2","x":1,"y":0,"tile_revision":1}` | Assign to an unclaimed site or your own protected vacancy |
| `contestResource` | `{"character_id":"2","x":1,"y":0,"tile_revision":2}` | Challenge an opponent working an unprotected site |

Two assignments based on the same vacancy can start a two-player contest within 500 ms if both players already scouted the site. Legacy assignments without a revision cannot trigger this shortcut. Challenges require an idle producer. Both producers remain reserved until resolution. A third player cannot join. The battle window includes relative `x` and `y`. Use the battle decisions below.

Production on the contested tile stops immediately. The winner automatically staffs the tile. A tie releases both workers and leaves the tile unclaimed. Protection starts at victory and ends 60 seconds after the winner's next scheduled production boundary. If the win starts a new clock, protection lasts 60 seconds from victory. Recalling a worker or changing the interval does not move the deadline.

### Battle decisions

The server opens a two-player battle after validating its trigger. With `private_updates: true`, the owner's `privateStateUpdate.view.battles` lists active decisions. Each contains `battle_id`, `kind`, `opponent`, `attacker` (siege only role flag), `due_unix_ms`, your `character_ids`, `power` in thousandths and `confirmed`. Treat absent battle lists as empty when replacing a snapshot. Decisions use the shared player action sequence.

| Action | Example payload | Effect |
| --- | --- | --- |
| `deployBattle` | `{"battle_id":"1","character_ids":["1","4"]}` | Replace your selection with idle military characters using local roster IDs. An empty array releases all selections. |
| `confirmBattle` | `{"battle_id":"1"}` | Freeze your current selection. |
| `abandonBattle` | `{"battle_id":"1"}` | Release your selection and confirm zero troops. |

Selected soldiers continue consuming food and cannot join another battle. The server resolves immediately on the second confirmation or at the deadline (default 15 seconds). Each side loses all deployed soldiers, including on a tie. Famine withdraws soldiers even after confirmation. The owner's `battle_results` contains their own losses and power, the opponent, end time and winner (empty for ties), filtered from the match's most recent 32 results.

### Base attacks

Send `attackBase` through the same Gateway `playerAction` sequence. Its payload is exactly two integer coordinates relative to the attacker's base, for example `{"x":17,"y":-4}`. The server resolves the occupant. The attacker needs live scouting of the enemy base, permission to attack and an available military character. Opening a siege does not deploy anyone. Use the battle decisions above. One incoming siege is allowed per base. Reciprocal attacks are possible with separate armies.

Scouted bases stay scouted through fog resets. On a scouted base, `base_status` is `normal`, `under_attack`, `protected` or `destroyed`. The map shows `protected_until_unix_ms` during protection. Spectators receive no attacker identity, deployed troops, damage, HP or loot in the map. Only the owner's private view contains `base_hp`, `base_max_hp` and `base_defense`. Even a full visibility grant excludes these values for another player.

Both deployed armies are consumed. Whole points of excess attack after defense reduce HP. Each point of actual damage transfers 10% of food and each ore, capped at 50% per resource and rounded down individually. A surviving base is protected for 60 seconds after settlement, including a tie or successful defense. Destruction transfers all seven inventory balances, eliminates the defender and cancels their other pending battles. Participant-only results include `attacker` and `loot` in inventory order (food, origin ore, crystal ore, cores 1 to 3, mana stone). A draw uses an empty winner ID.

### Hidden cores and mana stones

A fog reset clears known empty plains. Previously scouted hills, water, crops, mines and occupied tiles become discovered, with a frozen report. Unknown tiles stay unknown. Reset regions avoid every base. Only the worker's owner can reactivate a covered site by scouting it again.

The first player to scout a hidden reward automatically receives one item. The server keeps spawn locations and reset regions private. A subscribed winner receives `resourceClaimed` with `viewer_id`, a separate increasing `revision`, `resource` and `amount`. Use the inventory snapshot after reconnect. The server sends no public announcement. Run `python3 test/e2e/match_e2e.py --resource-events` to watch two clients through the first three-minute boundary.

### Match lifecycle and recovery

Compose runs one Game process. Choose `GAME_STATE_MODE` before starting it.

| Mode | During play | After a Game crash |
|---|---|---|
| `memory` (default) | Game owns live state in RAM. Redis holds a compact V2 `game_match:<instanceId>` record and one shared `game_server:<serverId>` lease per process. | Unfinished matches are lost. Room releases them after the lease expires and the grace period passes. |
| `checkpoint` | Game writes a full V1 snapshot before acknowledging state changes. | Game restores eligible snapshots with the original deadlines, including downtime. |

A disconnected player can reconnect while the original process is serving the match. In memory mode, gameplay edits cause no match snapshot writes. Gateway still checks sessions and room membership in Redis. Both modes persist pending completion notifications before delivery when Redis is configured. Game retries with the same completion ID until acknowledged. Room deduplicates delivery. Back up Redis according to the required durability. A lost Redis record can prevent recovery.

Game renews its process lease every 5 seconds with a 15-second TTL. Room checks lost ownership again under Redis WATCH after `ROOM_ORPHAN_GRACE` (30s by default). Allow extra time for the scan. A replacement process gets a fresh ID. For a standalone Game without `GAME_REDIS_ADDR`, disable Room's orphan watcher. This deployment supports a single Game endpoint.

On SIGTERM or SIGINT, Game rejects new matches while existing matches finish. Choose `GAME_DRAIN_TIMEOUT` for the deployment window and allow extra time for gRPC shutdown in Docker. The default is 15 seconds plus the configured match duration. Keep Gateway, Room and Redis running while draining Game. A simultaneous full-stack shutdown can interrupt completion delivery.

Use `python3 test/e2e/match_e2e.py --memory-crash` to verify lost-match cleanup and room reuse. Use `python3 test/e2e/match_e2e.py --recovery` to check snapshot recovery, pending-event replay and missing-record cleanup. Both use a disposable Docker project. The load scripts default to checkpoint mode for their revision assertions.

## Development and tests

Run `python3 test/e2e/match_e2e.py` from the repository root with Docker Compose v2 or newer. The isolated six-service stack uses temporary MySQL and Redis storage and random loopback ports. Two clients play two consecutive five-second rounds and a third reconnect scenario over real HTTP and TCP connections. The script checks state broadcasts, automatic completion, ACK and cleanup, room reset and distinct instance IDs. It also verifies that the removed HTTP callback returns 404. Restrict the internal Room gRPC service to trusted callers.

Go services are separate modules:

```bash
(cd gateway && go test ./...)
(cd room && go test ./...)
```

Gateway unit tests live under `gateway/test/unit_test` and cover retry policies, error classification, TCP framing, TCP handler decoding/validation/authentication/dispatch and connection state, HTTP route registration/timeout context behavior, JWT issuance/validation/middleware, and HTTP handler dependency injection using fakes. These TCP and HTTP handler unit tests do not start Redis or gRPC services. The existing read-timeout/disconnect lifecycle test is in `gateway/test/tcp_disconnect_test.go`. Integration tests for HTTP handlers, UserData/Room gRPC behavior, JWT HTTP/TCP identity binding, and Redis-backed business status flows live under `gateway/test/integration_test`. The Gateway integration tests use local test servers and a lightweight Redis-protocol stub; they do not require a separately running Redis service. All are included in `go test ./...`.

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
  -coverprofile=/tmp/gateway-integration.cover ./test/integration_test/...
go tool cover -func=/tmp/gateway-integration.cover
```

This is scoped coverage for the listed packages, not total Gateway coverage. Room unit tests live under `room/test/unit_test`; integration tests live under `room/test/integration_test` and exercise multi-step room flows through the Redis client. They use an in-process Redis protocol emulator by default so they run without skipping; set `RESILIENCE_REDIS_ADDR` to run them against an isolated Redis server.

```bash
cd room
go test ./test/unit_test/...
go test ./test/unit_test/... \
  -coverpkg=./internal/service,./internal/operation,./internal/function \
  -coverprofile=/tmp/room-unit.cover
go tool cover -func=/tmp/room-unit.cover
go test ./test/integration_test/... -count=1 -v
go test ./test/integration_test/... -count=1 \
  -coverpkg=./internal/service,./internal/operation,./internal/function \
  -coverprofile=/tmp/room-integration.cover
go tool cover -func=/tmp/room-integration.cover
```

Room unit and integration tests use an in-process Redis emulator by default and need no Redis daemon. Room integration tests also exercise the gRPC handlers through an in-memory transport, including lifecycle calls, leave-room cleanup, message result replay, failed-operation retry state, and disconnect room lookup. The emulator does not replace validation against a real Redis server. To do that, set `RESILIENCE_REDIS_ADDR` to an isolated test Redis; tests use unique keys and clean them up. The coverage commands are scoped to the Room service, operation, and function packages, not the whole Room module. Do not point tests at production or a shared development Redis. The `gateway/test/k6/benchmark.js` script requires a k6 build that includes the `k6/x/tcp` extension. It creates persistent test accounts; use a fresh `RUN_ID` for each run and clean only the generated test data afterward.

The heartbeat black-box script is:

```bash
go run test/e2e/heartbeat_blackbox.go
```

The heartbeat script creates persistent test accounts and a room and does not clean them up. It accepts `BASE_URL` and `TCP_ADDRESS`; `SEED_STATUS=1` additionally writes test status fixtures directly to Redis. Other repository smoke scripts are `bash test/e2e/curl_api_test.sh` (exercises HTTP routes and writes test accounts/room state) and `bash test/e2e/resilience-smoke.sh` (stops and restarts UserData and Redis to check bounded outage behavior). Run all black-box and load tests only against an isolated development stack; do not use production or shared Redis/MySQL data.

The K6 script's full default scenario ramps through 10, 25 and 50 VUs; it can be shortened with its environment variables such as `ITERATIONS` and scenario start times. It requires a k6 build with the `k6/x/tcp` extension and creates persistent test accounts. See [`gateway/test/k6/baseline.md`](gateway/test/k6/baseline.md) for recorded run conditions and interpretation notes.

UserData tests use the Maven Wrapper and require JDK 25:

```bash
cd userData/userdata
./mvnw clean verify
```

`verify` runs the Java tests and JaCoCo checks that require 100% line and branch coverage for `UserService`, `MessageService` and `DatabaseConstraintClassifier`. The UserData Dockerfile builds with `mvn package -DskipTests`, so a successful image build does not mean these tests ran.

## Security and current limitations

- Restrict published development ports to trusted networks, especially Room gRPC.
- Room chat does not check the sender’s membership in the target room.

- The default Compose Redis has no password or TLS; HTTP and gRPC have no TLS/service authentication.
- TCP connection state is held in one Gateway process's memory and is not shared across replicas.
- Repeated room creation can overwrite the current user status without removing an older membership.
- Chat is not persisted.
- Game completion is handed to Gateway over the bidirectional `GameService.Connect` stream; Gateway forwards it to Room's `EndGame` RPC and retries transient failures. Game uses `GAME_MATCH_DURATION` (default `0s`, unlimited), and defaults to in-memory gameplay. See Match lifecycle and recovery for failure behavior.
- Add request size and field validation, rate limiting, immediate JWT revocation and fine-grained authorization before production use.
- Metrics and dashboards are configured for local development/load testing. cAdvisor/container throttling metrics are not currently scraped.

## License

MIT License: see [LICENSE](LICENSE).

### Internal transport and TCP limits

UDP port 26528 is reserved for Gateway and has no listener or published mapping. Only Gateway ports 26526 and 26527 are exposed externally. Management and monitoring ports bind to loopback. Access Redis and MySQL via Compose, e.g. `docker compose exec redis redis-cli`. The shared network must remain trusted because Redis has no authentication.

Gateway verifies the DNS name of each gRPC server (Room, Game, UserData). Servers require a client certificate from a separate CA dedicated to Gateway. Each service mounts only its own directory read-only. The local certificate generator refuses to overwrite `.duverge-tls` and discards the CA keys. Before the 365-day certificates expire, stop services, move the directory aside, regenerate and recreate all four containers. Use managed certificates in production. Go services accept SERVICE_TLS_DIR for local runs. The default PEM directory for all services is /run/service.

Each TCP connection allows 60 frames/s with a burst of 100, including unauthenticated frames. Chat also allows 3/s with a burst of 6. Exceeding either limit returns RATE_LIMITED and closes the socket. Room chat checks active connection ownership, room status and online membership before broadcasting. Failed authorization returns FORBIDDEN. Both Docker match suites generate temporary credentials and exercise these controls.

The standalone Java UserData test clients require DNS access to `userdata:26530` and a trusted client PEM directory (`USERDATA_TEST_TLS_DIR` containing `ca.pem`, `cert.pem` and `key.pem`).

### Match load test

Run `python3 test/e2e/match_load.py` for three closed-loop bursts at 4 and 32 two-player rooms. Run `python3 test/e2e/match_load.py --rate 100 --moves 2000 --repeat 1` for 20 seconds at 100 scheduled moves per room per second. Requires Python 3.9+, OpenSSL 3+ and Docker Compose v2. Each run creates a disposable six-service project. Each move must be acknowledged, broadcast identically to both players and reflected in the final checkpoint revision. JSON latency percentiles measure time until both updates arrive, starting at actual send for bursts or scheduled send for paced tests. wire_ measures actual send to both receipts and lag_ measures send delay against schedule. Setup and warmup are excluded. Bursts use accumulated rate-limit tokens. Local tmpfs Redis results do not predict sustained capacity with production disk persistence.

Run `python3 test/e2e/auth_match_load.py` for default throttle checks, mixed authentication and gameplay, and overload recovery. Only the disposable stack increases both IP limits to 10000 after checking defaults. Account limits stay enabled. Each latency array contains P50, P95 and P99 in milliseconds.
