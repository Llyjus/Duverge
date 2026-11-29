# Duverge

[English](README.md) | 中文

Duverge 是一个面向多人游戏场景的后端实验项目。项目采用 Gateway、Room、UserData 分层服务，使用 HTTP、TCP、gRPC、Redis 和 MySQL 实现用户认证、会话管理、房间管理、准备状态、游戏状态和聊天，并通过 Prometheus 与 Grafana 监测服务和压测指标。

> 当前项目仍在开发中。本文档描述的是仓库当前代码中的实际接口和数据结构，不代表已经稳定的生产协议。接口、字段和 Redis key 可能继续变化。

## 目录

- [架构与服务](#架构与服务)
- [项目结构](#项目结构)
- [端到端请求工作流](#端到端请求工作流)
- [请求下发与错误返回](#请求下发与错误返回)
- [运行环境与启动](#运行环境与启动)
- [监控系统](#监控系统)
- [HTTP API](#http-api)
- [TCP 协议](#tcp-协议)
- [TCP 断线处理](#tcp-断线处理)
- [Gateway 超时设置](#gateway-超时设置)
- [密码哈希并发限制](#密码哈希并发限制)
- [内部 gRPC API](#内部-grpc-api)
- [Redis 数据字典](#redis-数据字典)
- [MySQL 数据字典](#mysql-数据字典)
- [MySQL 连接池与查询超时](#mysql-连接池与查询超时)
- [数据库操作准入限制](#数据库操作准入限制)
- [状态机与业务约束](#状态机与业务约束)
- [测试与验证](#测试与验证)
- [安全与已知限制](#安全与已知限制)

## 架构与服务

```text
Client
  ├── HTTP :26526 ─┐
  └── TCP  :26527 ─┴──> Gateway (Go)
                           ├──gRPC :26529──> UserData (Java) ──> MySQL :3306
                           │                       └────────────┐
                           ├──gRPC :26528──> Room (Go) ─────────┤
                           └────────────────────────────────────┴──> Redis :6379
                                  session / message_id /
                                    user / room 状态

Prometheus ──抓取──> Gateway :9091、Room :9091、UserData :9091
Grafana ──────────> Prometheus
```

| 服务 | 语言 | 容器/端口 | 职责 |
|---|---|---|---|
| `gateway` | Go 1.26 | `26526` HTTP、`26527` TCP、`9091` metrics（仅内部） | 客户端入口；注册/登录、会话、TCP 认证/聊天/heartbeat、房间 HTTP API、下游 gRPC 调用 |
| `userdata` | Java 25 / Spring Boot `4.2.0-M1` | `26529` gRPC、`127.0.0.1:9091` metrics | 用户注册、BCrypt 密码校验、请求幂等状态和 MySQL 访问 |
| `room` | Go 1.26 | `26528` gRPC、`9091` metrics（仅内部） | 房间成员、准备状态、游戏状态；房间状态保存在 Redis |
| `redis` | Redis | `6379` | 共享 session 索引、message ID 状态、在线用户状态和房间状态 |
| `mysql` | MySQL 8.4 | `3306` | UserData 用户持久化 |
| `prometheus` | Prometheus | `127.0.0.1:9090` | 抓取并保存各服务指标 |
| `grafana` | Grafana | `127.0.0.1:3000` | 查询 Prometheus 并展示仪表盘 |
| `adminer` | Adminer | `8080` | 开发环境数据库管理界面 |
| `redisinsight` | RedisInsight | `5540` | 开发环境 Redis 管理界面 |
| `game` | 未启用 | - | Compose 中暂时注释，TCP `game` 消息目前没有业务实现 |

Compose 网络内通过服务名和容器端口通信：Gateway 访问 `userdata:26529`、`room:26528` 和 `redis:6379`；UserData 访问 `mysql:3306` 和 `redis:6379`；Room 访问 `redis:6379`。正常业务流程中客户端只连接 Gateway，Gateway 不直接访问 MySQL。Redis 由多个服务共享：Gateway 预留 message ID 并创建 session key，UserData 或 Room 在各自处理成功后更新 message ID 状态。

Compose 将 Gateway HTTP/TCP、Room gRPC、UserData gRPC、MySQL、Redis、Adminer 和 RedisInsight 端口发布到未限定地址的宿主机端口，其他机器可能可以访问。Prometheus、Grafana 和 UserData metrics 明确绑定到 `127.0.0.1`；Gateway/Room metrics 只在 Compose 网络内可访问。其余发布端口仅用于开发环境，部署时必须按需限制网络访问。

## 项目结构

```text
Duverge/
├── docker-compose.yml
├── gateway/
│   ├── cmd/server/                 # HTTP、TCP、metrics 服务入口
│   ├── internal/client/{redis_client,retry,room,userdata}/
│   ├── internal/{errors,function,metrics,router,server}/
│   ├── internal/service/html/{health,login,room,serverResponse,sessionLogin}/
│   ├── internal/service/tcp/{auth,chat,connection,game,handler,heartbeat,protocol}/
│   ├── proto/{room,userdata}/gen/  # Gateway 使用的 Go gRPC 生成代码
│   └── test/{unit_test,integration_test,k6}/
├── room/
│   ├── cmd/server/                 # Room gRPC 服务入口
│   ├── internal/{client,entity,function,metrics,operation,router,server,service}/
│   ├── proto/gen/                  # Room 使用的 Go gRPC 生成代码
│   └── test/{unit_test,integration_test}/
├── userData/userdata/
│   ├── src/main/java/              # Spring Boot gRPC 服务
│   ├── src/main/protobuf/          # UserData protobuf 源文件
│   ├── src/main/resources/         # Spring 配置
│   └── src/test/                   # 单元和集成测试
├── proto/                          # 共享 .proto 源文件
├── monitoring/                     # Prometheus、Grafana provisioning 和 dashboard
├── scripts/                        # API、heartbeat 和 resilience 检查
├── test/                           # 仅有旧 Python 测试 Dockerfile（未加入 Compose）
├── game/                           # 仅有 Dockerfile，Go module/入口源码缺失
└── runtime-validation-report.md    # 历史运行验证快照
```

`gateway/internal/service/tcp/router/` 目录不存在；TCP 消息分发实现在 `gateway/internal/service/tcp/handler/handler.go`。Room 的 `internal/router` 虽存在，目前只是空 package stub。`proto/room/room_4_gateway.proto` 和 `room/room_4_room.proto` 分别定义 Gateway 与 Room 使用的 Go service contract；UserData proto 位于 `userData/userdata/src/main/protobuf/`。`test/` 只有一个引用了缺失 `requirements.txt` 和测试源码的 Dockerfile，且未接入 Compose；`game/` 也只有一个引用了缺失 Go module/入口文件的 Dockerfile。`runtime-validation-report.md` 是历史快照，不是当前代码的权威说明；使用其中结论前应重新对照当前实现。

`mysql/data/` 是 Compose 挂载的本地 MySQL 数据目录，可能在运行时生成；它属于持久化开发数据，不是应用源代码。根目录 `.env` 是本地配置，不应提交生产凭据。

## 端到端请求工作流

以下时序描述当前代码实现；gRPC 和 Redis 调用仅在 Compose 网络内部，客户端通过 Gateway 的 HTTP 或 TCP 入口访问。

### 注册和登录：Gateway → UserData → MySQL/Redis

```text
客户端              Gateway                 Redis               UserData              MySQL
  │ POST /login       │                       │                     │                    │
  │ type=register     │                       │                     │                    │
  ├──────────────────>│                       │                     │                    │
  │                   │ SETNX message_id:<id> │                     │                    │
  │                   ├──────────────────────>│ uncompleted，1 小时  │                    │
  │                   │ UserRegistration(id, account, password)    │                    │
  │                   ├───────────────────────────────────────────>│                    │
  │                   │                       │ 检查 ID 状态         │                    │
  │                   │                       │<────────────────────┤                    │
  │                   │                       │                     │ BCrypt + 事务
  │                   │                       │                     ├───────────────────>│
  │                   │                       │                     │ users + messages   │
  │                   │                       │                     │<───────────────────┤
  │                   │                       │ 设置 completed      │                    │
  │                   │                       │<────────────────────┤                    │
  │                   │<───────────────────────────────────────────┤                    │
  │<──────────────────┤ result                 │                     │                    │
```

1. 客户端向 `POST /login` 发送 `type: "register"` 或 `type: "login"`。
2. Gateway 生成 UUID，通过 Redis `SET NX` 预留 `message_id:<uuid>`，初始值为 `uncompleted`、TTL 为 1 小时；同一个 ID 会放入 UserData gRPC 请求。
3. UserData 要求 Redis 状态为 `uncompleted`。状态缺失或不合法时，在业务处理前失败；状态为 `completed` 时拒绝重复请求。
4. 注册时，UserData 在开启数据库事务前用 BCrypt 哈希密码，然后在同一个 MySQL 事务中写入用户和请求 message。账号已存在时，仍记录这次已处理请求并返回 `result=false`。
5. 登录时，UserData 查询用户并验证 BCrypt 哈希。只要流程正常完成，密码正确、密码错误和账号不存在都会记录到 MySQL。
6. 只有 MySQL 事务提交后，UserData 才将 Redis message 状态改为 `completed`，并把 TTL 重置为 1 小时。响应携带相同的 message ID。
7. 仅登录成功时 UserData 才返回 session ID。Gateway 将两个 session 索引（`session:<id>` 和 `session_account:<account>`，TTL 均为 7 天）写入 Redis 并返回给客户端。普通 HTTP 登录**不会**创建 `user_status`；客户端之后完成 TCP `auth` 时才创建此 key。

MySQL 提交与 Redis 状态更新不是分布式事务。如果 MySQL 已提交但 Redis 更新失败，重试可能被拒绝或被已持久化的 message ID 阻止；服务不会保存并重放首次响应。这是防止重复执行，不是响应重放式幂等。

### 创建或变更房间：Gateway → Room → Redis

```text
客户端              Gateway                 Redis                 Room
  │ POST /room/...    │                       │                     │
  │ sessionId         │                       │                     │
  ├──────────────────>│ GET session:<id>      │                     │
  │                   ├──────────────────────>│ account ID           │
  │                   │ SETNX message_id:<id> │                     │
  │                   ├──────────────────────>│ uncompleted，1 小时  │
  │                   │ 变更 RPC + 同一个 message ID                │
  │                   ├────────────────────────────────────────────>│
  │                   │                       │ 检查 uncompleted     │
  │                   │                       │<─────────────────────┤
  │                   │                       │ WATCH / 更新房间和   │
  │                   │                       │ 用户状态             │
  │                   │                       │<─────────────────────┤
  │                   │                       │ 设置 completed      │
  │                   │                       │<─────────────────────┤
  │                   │<────────────────────────────────────────────┤
  │<──────────────────┤ HTTP 结果              │                     │
```

- Gateway 通过 Redis session 映射解析 `sessionId` 得到账号，不信任调用方传入的 user ID。
- 对 `CreateRoom`、`JoinRoom`、`LeaveRoom`、`SetPreparation`、`StartGame` 和 `EndGame`，Gateway 会预留新的 message ID 并通过 gRPC 转发给 Room。
- Room 检查共享 Redis 状态并执行房间/用户状态操作；仅操作成功后才把 message ID 设为 `completed`，TTL 为 1 小时。
- 并发成员、准备、游戏或断线状态变更使用 Redis transaction / `WATCH`，避免互相覆盖。房间最多 4 人；只能由房主在 `waiting` 状态、至少 2 名成员且所有成员已准备时开始游戏。
- `GetRoomInfo` 是只读操作，不使用 message ID。每个新的 HTTP 变更请求都会生成新 ID，因此不会把客户端重试识别为同一 HTTP 操作。
- 房间和用户状态存储在 Redis，不存储在 MySQL。空房间会删除；非空房间没有 TTL。

### TCP session、heartbeat 与聊天

```text
客户端                 Gateway                Redis
  │ TCP connect           │                      │
  │ auth(session token)   │                      │
  ├──────────────────────>│ GET session:<token>  │
  │                       ├─────────────────────>│ account ID
  │                       │ SET user_status      │
  │                       │ 注册本地 socket
  │<──────────────────────┤ auth success
  │ heartbeat             │ EXPIRE 状态：30 秒
  │ room/private chat     │ 投递给在线 TCP socket
```

TCP 连接上的第一条业务消息必须是携带登录 session token 的 `auth`。Gateway 在 Redis 验证 session 后，以 `in_lobby` 状态创建/覆盖 `user_status:<userId>`，TTL 为 30 秒，然后把 socket 注册到当前 Gateway 进程的内存连接管理器。Heartbeat 只把状态 key 的 TTL 刷新为 30 秒，不修改用户房间/游戏状态；客户端应在过期前发送，当前建议每 10 秒发送一次。房间聊天依据 Redis 房间成员 ID 投递给已连接成员；私聊投递给一个在线用户。聊天不持久化。

### TCP 断线和游戏结束

TCP 连接关闭或读取超时后，Gateway 会在本地移除 socket。Room 的 protobuf 和服务端实现了 `UserDisconnected` RPC，但 Gateway 启动时把 disconnect notifier 传为 `nil`，因此运行中的 Gateway **不会调用该 RPC**。当前 TCP 断线只清理 Gateway 本地连接，Room/Redis 房间成员清理尚未接入此事件。若直接调用该 RPC，Room 会在修改状态前将请求中的 session 与 Redis 当前 `session_account:<userId>` 映射比较。

- 直接调用 RPC 且用户在等待房间时：Room 移除成员及其 user-status key；房间变空时删除房间。
- 直接调用 RPC 且用户正在游戏时：Room 保留成员和游戏状态，并记录 `connection_status: "disconnected"`。游戏结束时清除断线成员及其状态 key，将在线成员恢复为 `in_room`，清空准备列表并把房间重置为 `waiting`；若没有成员则删除房间。
- Room 的断线 RPC 使用 `uncompleted` → `completed` message ID 状态约定。当前 Gateway TCP disconnect handler 不生成 ID，也不调用此 RPC。

当前 `/room/endGame` 通过 Gateway 暴露游戏结束操作，但没有内部服务认证，不应暴露到不可信网络。

## 请求下发与错误返回

本节按当前代码说明请求从网络入口到客户端响应的完整路径。以下记录的是实际错误映射；内部服务错误并不总是原样传递给客户端。

### HTTP：请求 → Gateway handler → 依赖服务 → HTTP 响应

1. HTTP 服务在 `:26526` 接收请求，先经过 `http.TimeoutHandler`，再按路径分发。超过配置的请求超时时间时，超时包装器返回 HTTP `503` 和 `Request timed out\n`。路由按路径注册，handler 没有显式限制 HTTP method。
2. 对应 handler 解析 JSON body 并校验操作 `type`。JSON 格式错误或不支持的操作类型返回 HTTP `400`。成功结果以 JSON 返回；handler 错误通过 `http.Error` 以纯文本返回。
3. handler 按操作调用 Redis 和/或 gRPC。Gateway 通常不会把下游状态码或错误详情原样传递；客户端实际收到的映射如下。

| 路由 / 层 | 成功下发与响应 | 返回给 HTTP 客户端的错误 |
| --- | --- | --- |
| `/login` → UserData → MySQL，再由 Gateway → Redis | Gateway 将 `message_id:<id>` 预留为 `uncompleted`；UserData 校验 ID，在 MySQL 执行账号操作，并在事务提交后标记为 `completed`。Gateway 随后在 Redis 创建登录 session 并返回登录结果。 | JSON 错误或未知 `type`：`400`；重复注册或凭据无效：`401`；Redis 预留失败、UserData `UNAVAILABLE` 或请求 deadline：`503`；其他 UserData 错误或 session 创建错误：`500`。特别是，登录 handler 当前不会把 session 创建时的 Redis 错误分类为 `503`。 |
| `/login_session` → Redis | Gateway 查询 `session:<token>`，有效时返回关联的 user ID。 | session 无效/过期：`401`；Redis 不可用：`503`；JSON 格式错误：`400`；其他错误：`500`。 |
| `/room/user`、`/room/room`、`/room/userPreparation` → Redis session 查询 → Room gRPC | Gateway 从 session 解析用户，调用对应 Room RPC，并返回操作结果或房间信息。变更操作携带 message ID；Room 操作成功后将其标记为 `completed`。 | JSON 格式错误/不支持的 type：`400`；session 查询错误：`500`（包括 key 不存在或过期；这些 handler 没有将它转换为 `401`）；Room RPC 错误：`500`；操作结果为 `false` 或房间结果为空：`401`。 |
| `/room/endGame` → Room gRPC | Gateway 调用 Room 结束游戏操作并返回 `{"status": <bool>}`。 | JSON 格式错误/不支持的 type：`400`；Room 或 message ID/Redis 错误：`500`。此路由不校验用户 session。 |

Room 和 Redis 操作错误不会在上述房间 handler 中细分为面向客户端的状态码，通常以通用 HTTP `500` 纯文本返回；请求超时包装器也可能独立返回 `503`。这些房间 handler 会先查询 session，再判断操作 `type`；session 缺失/无效时可能先返回 `500`，不会到达未知类型的 `400` 分支。UserData 的密码哈希/数据库准入过载会返回 gRPC `RESOURCE_EXHAUSTED`，但 Gateway 登录 handler 当前将它（以及其他非 timeout、非 `UNAVAILABLE` 的 UserData 错误）映射为通用 HTTP `500`。Gateway 调用会使用 HTTP 请求 context，但 Room 中已经使用 `context.Background()` 启动的 Redis 工作不保证会因 HTTP 请求超时而停止。`/login_session` 对无效 session 调用 `http.Error` 后没有立即 return，当前 `401` body 会在错误文本后继续追加 `{"success":false}`。

### TCP：帧读取 → 解码/认证 → 分发 → 响应帧

1. Gateway 读取 4 字节大端序 body 长度及 JSON body（最大 64 KiB）。长度为零/超限、不完整帧或 socket 读取错误会进入连接错误处理。EOF 和读取超时返回 `SERVER_CLOSED_ERROR`；其他读取/帧错误返回 `INTERNAL_ERROR`，随后关闭连接。
2. Gateway 解码 JSON 消息并校验协议版本 `1.0`。JSON 无法解析时返回 `INVALID_MESSAGE`，然后继续读取；版本不支持时返回 `VERSION_MISMATCH` 并关闭连接。
3. 认证前只接受 `auth`。其他类型返回 `UNAUTHENTICATED`，连接保持打开。处理 `auth` 时，Gateway 在 Redis 校验 session、写入 `user_status:<userId>`，并将 socket 注册到本进程的内存连接管理器，之后才返回成功响应。auth 数据格式错误返回 `INVALID_MESSAGE`；session 被拒绝返回 `AUTHENTICATION_FAILED`（目前 session 查询错误，包括 Redis 查询错误，也会被包装为认证失败）；写入用户状态失败返回 `INTERNAL_ERROR`。所有 auth 失败都会关闭连接。
4. 已认证连接上的 `chat` 分发到房间聊天或私聊，`heartbeat` 刷新 Redis 中用户状态的 TTL。`game` 目前只记录日志，不会执行业务分发或发送响应。重复 `auth` 返回 `FORBIDDEN` 但连接保持打开；不支持的顶层消息类型返回 `INVALID_MESSAGE` 并保持连接。
5. TCP 响应是 JSON packet，包含协议版本、`type: "response"` 和 `success`；错误时 `data` 中包含 `error_code` 和 `detail`。聊天/heartbeat 操作成功返回后才发送成功确认。聊天错误映射为：输入无效 → `INVALID_MESSAGE`；房间/接收方不存在或离线 → `NOT_FOUND`；禁止操作 → `FORBIDDEN`；服务器已关闭 → `SERVER_CLOSED_ERROR`；其他错误 → `INTERNAL_ERROR`。Heartbeat 的任何操作错误都映射为 `INTERNAL_ERROR`。这些操作错误通常不会关闭连接；写响应失败则结束处理。

| TCP 错误位置 | 错误帧 / 处理行为 |
| --- | --- |
| JSON body 无法解析 | `INVALID_MESSAGE`；继续读取 |
| 协议版本不支持 | `VERSION_MISMATCH`；关闭连接 |
| 认证前收到非 auth 消息 | `UNAUTHENTICATED`；继续读取 |
| auth 数据格式错误 / session 被拒绝 / 写状态失败 | `INVALID_MESSAGE` / `AUTHENTICATION_FAILED` / `INTERNAL_ERROR`；关闭连接 |
| 聊天消息格式错误/聊天 subtype 不支持 | `INVALID_MESSAGE`；继续读取 |
| 房间或私聊目标不可用 | `NOT_FOUND`；继续读取 |
| Heartbeat Redis/操作错误 | `INTERNAL_ERROR`；继续读取 |
| 认证后收到不支持的消息类型 | `INVALID_MESSAGE`；继续读取 |

当前 TCP `Packet` 响应结构没有 `request_id` 字段，因此成功响应 helper 不会回显请求中的 request ID。`game` 消息路径也没有响应；客户端不能将其视为已确认。任何响应写入失败都会结束连接处理并触发本地断线清理。

## 运行环境与启动

### 要求

- Docker
- Docker Compose
- Git
- 本地开发时可选：Go 1.26、JDK 25、Maven

### 配置 `.env`

在 `docker-compose.yml` 同级目录创建 `.env`：

```env
MYSQL_ROOT_PASSWORD=root
MYSQL_DATABASE=user_data
MYSQL_USER=rin
MYSQL_PASSWORD=change-me
```

不要在源码或提交中保存真实密码。`MYSQL_DATABASE`、`MYSQL_USER` 和 `MYSQL_PASSWORD` 会传给 `userdata` 与 `mysql`。

### 启动、查看和停止

```bash
# 首次启动或代码/Dockerfile 改动后
docker compose up -d --build

# 查看状态
docker compose ps

# 查看日志
docker compose logs -f gateway
docker compose logs -f room
docker compose logs -f userdata

# 停止容器但保留 MySQL 数据卷目录
docker compose down
```

健康检查：

```bash
curl -i http://127.0.0.1:26526/health
# HTTP/1.1 200 OK
# ok
```

`GET /health` 只检查 Gateway liveness，不检查 Redis、UserData、Room 或 MySQL。Compose 会等待 MySQL health check 后再启动 UserData，但 Gateway/Room 只按容器启动顺序依赖 Redis；两个 Go 服务启动时会 ping Redis，若 Redis 尚未就绪可能直接退出。查看日志，确认 Redis 健康后重启退出的服务。

清空开发环境 Redis（会删除当前 Redis 数据库中的全部 key，谨慎执行）：

```bash
docker compose exec redis redis-cli FLUSHALL
```

## 监控系统

`docker compose up -d --build` 会同时启动 Prometheus 和 Grafana。Prometheus 配置位于 [`monitoring/prometheus.yml`](monitoring/prometheus.yml)，Grafana 会自动配置 Prometheus 数据源并加载 [`monitoring/dashboards/userdata-load-correlated.json`](monitoring/dashboards/userdata-load-correlated.json)。

| 页面/服务 | 地址 | 用途 |
|---|---|---|
| Prometheus | <http://127.0.0.1:9090> | PromQL 查询；在 **Status → Targets** 检查抓取目标是否为 `UP` |
| Grafana | <http://127.0.0.1:3000> | **Dashboards → Load Tests → UserData Load Correlation** |
| Adminer | <http://127.0.0.1:8080> | 开发环境 MySQL 管理界面 |
| RedisInsight | <http://127.0.0.1:5540> | 开发环境 Redis 管理界面 |
| UserData health | <http://127.0.0.1:9091/actuator/health> | Spring Actuator 健康端点 |
| UserData 指标 | <http://127.0.0.1:9091/actuator/prometheus> | 本机直接查看 Spring/Micrometer 指标 |

Grafana 初始账号密码为镜像默认值 `admin` / `admin`（若已更改则使用现有凭据）；首次进入后请修改默认密码。Gateway 和 Room 的 `9091` 指标端口只在 Compose 网络内提供，Prometheus 可以访问，但没有映射到宿主机。

Prometheus 每 5 秒抓取 Gateway 和 Room 的 `/metrics`；UserData 的采集间隔是 250 ms，抓取超时是 200 ms。仪表盘可关联查看进程 CPU、BCrypt 耗时/并发/等待、UserData gRPC 与数据库耗时、Gateway HTTP 耗时、请求速率及 JVM/连接池指标。

常用 PromQL：

```promql
# BCrypt 当前执行数，按 encode / verify 区分
password_hash_in_flight{job="userdata",operation="encode"}
password_hash_in_flight{job="userdata",operation="verify"}

# BCrypt 总执行数及等待许可数
password_hash_active{job="userdata"}
password_hash_waiting{job="userdata"}

# BCrypt 执行耗时 P95
histogram_quantile(0.95,
  sum by (le, operation) (
    rate(userdata_password_operation_seconds_bucket{job="userdata"}[1m])
  )
)

# BCrypt 每秒完成次数
sum by (operation) (
  rate(userdata_password_operation_seconds_count{job="userdata"}[1m])
)

# 获取 BCrypt 执行许可的等待时间 P95
histogram_quantile(0.95,
  sum by (le) (
    rate(userdata_password_permit_wait_seconds_bucket{job="userdata"}[1m])
  )
)
```

主要 UserData 指标：

| 指标 | 含义 |
|---|---|
| `password_hash_active` | 正在执行的 BCrypt 任务总数 |
| `password_hash_waiting` | 当前等待执行许可的请求数 |
| `password_hash_active_max` | 进程启动以来观测到的 BCrypt 执行并发峰值 |
| `password_hash_in_flight{operation}` | 当前正在执行的哈希数，`operation` 为 `encode` 或 `verify` |
| `password_hash_in_flight_max{operation}` | 按操作区分的进程生命周期并发峰值 |
| `userdata_password_operation_seconds_*` | encode/verify 执行耗时、次数和直方图桶 |
| `userdata_password_permit_wait_seconds_*` | 获取 BCrypt 执行许可的等待耗时 |
| `password_hash_permit_timeout_total` | 等待许可超时而拒绝的次数 |
| `password_hash_permit_queue_full_total` | 等待队列达到上限而拒绝的次数 |
| `userdata_grpc_server_requests_seconds_*` | UserData gRPC 请求耗时 |
| `userdata_database_operation_seconds_*` | UserData 数据库操作耗时 |
| `hikaricp_connections_active` | 当前从连接池借出、正在使用的连接数 |
| `hikaricp_connections_idle` | 已建立但空闲、可供借用的连接数 |
| `hikaricp_connections_max` | 连接池配置的最大连接数 |
| `hikaricp_connections_pending` | 当前等待从连接池获取连接的调用数 |
| `userdata_database_active` | 已准入且当前正在执行的数据库操作数 |
| `userdata_database_waiting` | 当前等待数据库操作准入许可的调用数 |
| `userdata_database_active_max` | 进程启动以来观测到的数据库操作执行并发峰值 |
| `userdata_database_permit_wait_seconds_*` | 等待数据库操作准入许可的耗时 |
| `userdata_database_permit_timeout_total` | 等待准入许可超时而拒绝的请求数 |
| `userdata_database_permit_queue_full_total` | 有界等待队列已满而拒绝的请求数 |

并发峰值 Gauge 在 UserData 重启时重置。短暂的压测阶段可能刚好发生在两次采集之间，导致瞬时峰值没有被抓到；可延长测试阶段或缩短采集间隔。Prometheus `rate()` 是窗口平均速率，并非瞬时并发数或单次请求耗时。

注意：仪表盘的 **Container CPU throttling** 面板依赖 cAdvisor/cgroup 指标，但当前 Prometheus 没有配置 cAdvisor target，因此该面板可能为空。**Process CPU** 面板使用 Spring 的 `process_cpu_usage` 查询 UserData；Gateway/Room 的 Go collector 提供的是 `process_cpu_seconds_total`，所以它们在当前面板查询中可能没有数据。Go 进程 CPU 可用以下查询查看，结果单位是 CPU-seconds/second，`1` 相当于一个 CPU 核满载：

```promql
rate(process_cpu_seconds_total{job="gateway"}[1m])
rate(process_cpu_seconds_total{job="room"}[1m])
```

## HTTP API

Gateway HTTP 地址：

```text
http://127.0.0.1:26526
```

所有 JSON 请求都应使用：

```http
Content-Type: application/json
```

### `GET /health`

服务存活检查，不依赖认证。

响应：

```text
ok
```

状态码：`200`

### `POST /login`

同一路由通过 `type` 区分注册和登录。

#### 注册

请求：

```json
{
  "type": "register",
  "accountId": "alice",
  "password": "secret"
}
```

成功响应 `200`：

```json
{
  "success": true
}
```

错误：

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 `type` 不支持 |
| `401` | `accountId` 已存在 |
| `503` | 请求超时、UserData gRPC 服务不可用，或 Redis message ID 预留失败 |
| `500` | 其他 UserData/数据库错误，或 session 创建期间的 Redis 错误 |

密码由 UserData 使用 BCrypt 保存，Gateway 不直接访问 `users` 表。

#### 登录

请求：

```json
{
  "type": "login",
  "accountId": "alice",
  "password": "secret"
}
```

成功响应 `200`：

```json
{
  "success": true,
  "sessionId": "<opaque-session-id>"
}
```

错误：

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 `type` 不支持 |
| `401` | 用户名或密码错误 |
| `503` | 请求超时、UserData gRPC 服务不可用，或 Redis message ID 预留失败 |
| `500` | 其他 UserData 错误，或 session 创建期间的 Redis 错误 |

登录成功后，Gateway 会在 Redis 创建两个 TTL 为 7 天的 session key。只有客户端随后通过 TCP `auth` 后才会创建 TTL 为 30 秒的用户状态 key（详见 [Redis 数据字典](#redis-数据字典)）。

### `POST /login_session`

校验 Gateway 创建的 session。

请求：

```json
{
  "sessionId": "<opaque-session-id>"
}
```

成功响应 `200`：

```json
{
  "success": true
}
```

错误：

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法 |
| `401` | session 不存在、为空或已过期 |
| `503` | Redis/session 存储不可用，服务暂时无法校验 session |

### `POST /room/user`

当前支持的 `type`：

#### 创建房间：`createRoom`

请求：

```json
{
  "type": "createRoom",
  "sessionId": "<session-id>"
}
```

成功响应 `200`：

```json
{
  "roomId": "12345"
}
```

创建者自动成为房主并加入房间，初始房间状态为 `waiting`，最大人数为 `4`。

#### 创建房间错误

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 type 不支持 |
| `401` | Room 返回空房间 ID / 创建失败 |
| `500` | session 查询、Redis 或 Room gRPC 调用错误 |

### `POST /room/room`

请求必须包含：

```json
{
  "type": "<operation>",
  "sessionId": "<session-id>",
  "roomId": "<room-id>"
}
```

#### 查询房间：`getRoomInfo`

响应 `200`：

```json
{
  "success": true,
  "roomId": ["alice", "bob"]
}
```

> 当前响应字段名 `roomId` 实际承载用户 ID 数组，这是现有代码行为；后续建议改成 `userIds`。

#### 加入房间：`joinRoom`

响应 `200`：

```json
{
  "result": true
}
```

约束：用户必须有 Redis `user_status` 且状态为 `in_lobby`；房间必须处于 `waiting` 且未满。

#### 离开房间：`leaveRoom`

响应 `200`：

```json
{
  "result": true
}
```

用户状态变为 `in_lobby`；房间空后会删除 `room:<roomId>`。

#### 开始游戏：`startGame`

响应 `200`：

```json
{
  "result": true
}
```

约束：请求者必须是房主、房间处于 `waiting`、所有成员已准备、至少有 2 名玩家。成功后房间变为 `in_game`，所有成员变为 `in_game`。

#### 房间操作错误

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 type 不支持 |
| `500` | session 查询、Redis 或 Room gRPC 错误 |

Room gRPC 调用错误（包括加入条件不满足等业务错误）由当前 HTTP handler 统一返回 `500`；查询不存在的房间会返回 `401 Invalid room ID`。接口尚未按资源不存在、冲突或权限错误细分为 `404/409/403`。

### `POST /room/userPreparation`

设置当前用户的准备状态。

请求：

```json
{
  "type": "setPreparation",
  "sessionId": "<session-id>",
  "roomId": "12345",
  "targetStatus": true
}
```

响应：

```json
{
  "status": true
}
```

约束：用户必须在房间内，房间必须处于 `waiting`。重复设置 `true` 是 no-op；设置 `false` 会从准备列表移除用户。

### `POST /room/endGame`

该接口设计为由 Game 服务调用，不是普通用户接口。

请求：

```json
{
  "type": "endGame",
  "roomId": "12345"
}
```

当前成功响应：

```json
{
  "status": true
}
```

结束游戏后房间回到 `waiting`，准备列表清空，成员状态回到 `in_room`。

这里的 `status` 是当前 handler 实际返回的字段（使用 `SetPreparationResponse` 结构），不是 `result`。请求需要 `type` 和 `roomId`，不校验用户 session。当前接口没有额外的内部服务认证，不能直接暴露到不可信网络。

Room 对不存在或状态既不是 `in_game` 也不是 `finished` 的房间会把结束操作作为 no-op 成功；`finished` 状态会执行清理。Gateway 返回 HTTP `200` 和 `{"status":true}`。

## TCP 协议

Gateway TCP 端口（容器内监听所有网卡，Compose 会将其发布到宿主机）：

```text
:26527
```

### 帧格式

每条消息使用长度前缀帧：

```text
[4 字节 Big-Endian body length][JSON body]
```

- body 长度必须大于 `0`
- body 最大 `64 KiB`
- JSON 协议版本为 `"1.0"`
- `request_id` 是可选输入字段；当前服务端不会在 response packet 中回显，也不用于去重

基础消息：

```json
{
  "version": "1.0",
  "request_id": "req-001",
  "type": "heartbeat",
  "data": null
}
```

### 认证：`auth`

必须是连接建立后的第一类业务消息：

```json
{
  "version": "1.0",
  "request_id": "auth-001",
  "type": "auth",
  "data": {
    "token": "<session-id>"
  }
}
```

成功响应：

```json
{
  "version": "1.0",
  "type": "response",
  "success": true
}
```

认证成功后 Gateway 会：

1. 校验 `session:<sessionId>`；
2. 将当前 TCP 连接注册到内存连接管理器；
3. 创建/覆盖 `user_status:<userId>`；
4. 允许 heartbeat、chat、game 消息。

### Heartbeat：`heartbeat`

请求：

```json
{
  "version": "1.0",
  "request_id": "hb-001",
  "type": "heartbeat",
  "data": null
}
```

成功响应：

```json
{
  "version": "1.0",
  "type": "response",
  "success": true
}
```

Heartbeat 只执行 Redis `EXPIRE user_status:<userId> 30`，不会改变用户状态字段。客户端应至少在 30 秒 TTL 到期前发送一次，推荐每 10 秒发送一次。

Heartbeat 使用 Redis `EXPIRE` 而不是 `SET`：如果状态 key 已过期或被删除，Redis 返回“没有 key 可续期”但不产生命令错误，Gateway 仍会返回成功响应，也不会重新创建该 key。

### Chat：`chat`

#### 房间聊天

```json
{
  "version": "1.0",
  "request_id": "chat-001",
  "type": "chat",
  "data": {
    "type": "room",
    "data": {
      "room_id": "12345",
      "type": "text",
      "content": "hello room"
    }
  }
}
```

Gateway 会读取 `room:<roomId>` 的 `userIds`，向当前在线成员发送：

```json
{
  "version": "1.0",
  "type": "chat",
  "success": true,
  "data": {
    "message_id": "<uuid>",
    "sender_id": "alice",
    "type": "text",
    "content": "hello room"
  }
}
```

发送者随后收到对应 request 的成功 response。

当前 room-chat handler 不检查发送者是否属于目标房间，只按 Redis 房间成员列表广播。`request_id` 不参与 acknowledgement 或去重；每个投递的 chat packet 使用 Gateway 新生成的 UUID。

#### 私聊

```json
{
  "version": "1.0",
  "request_id": "chat-002",
  "type": "chat",
  "data": {
    "type": "private",
    "data": {
      "to": "bob",
      "type": "text",
      "content": "hello"
    }
  }
}
```

目标用户必须存在于 Gateway 的在线连接管理器中。当前聊天消息没有持久化到 MySQL 或 Redis。

### `game`

`game` 消息类型已经保留，但当前 Gateway 只记录日志，没有业务响应或游戏逻辑。

### TCP 错误码

错误 response 的 `data`：

```json
{
  "error_code": "INVALID_MESSAGE",
  "detail": "非法消息格式"
}
```

当前错误码：

| error_code | 含义 | 常见触发条件 |
|---|---|---|
| `INVALID_MESSAGE` | 消息格式错误 | 非法 JSON、未知 type、chat 字段缺失 |
| `UNAUTHENTICATED` | 未认证 | 未认证连接发送非 auth |
| `AUTHENTICATION_FAILED` | 认证失败 | session 不存在、过期或没有用户 |
| `FORBIDDEN` | 禁止操作 | 已认证连接重复 auth |
| `NOT_FOUND` | 资源不存在 | 房间不存在、私聊目标不在线 |
| `VERSION_MISMATCH` | 协议版本不支持 | version 不是 `1.0` |
| `INTERNAL_ERROR` | 内部错误 | Redis、网络或未分类服务错误 |
| `SERVER_CLOSED_ERROR` | 连接已关闭 | EOF/UnexpectedEOF |

认证失败和版本错误返回错误后会关闭 TCP 连接；普通业务错误通常保持连接。

TCP 认证成功响应本身不包含 `request_id`。若房间聊天向多个在线 socket 广播时某个 socket 写入失败，已先收到消息的成员不会回滚；发送者可能收到 `INTERNAL_ERROR`，而不是成功确认。

## TCP 断线处理

Gateway 的 TCP Read Loop 检测到 EOF、连接重置、读取 deadline 超时或其他不可恢复的读取错误时，会对每个连接执行一次 Disconnect handler，移除本地 ConnectionManager 中的连接并关闭 socket。Room 的 protobuf 和服务端实现了 `UserDisconnected` gRPC 方法，但 Gateway 启动时向 TCP server 传入的 disconnect notifier 是 `nil`。因此运行中的 Gateway 不会发送此 RPC，TCP 断线目前不会触发 Room/Redis 成员清理。

如果直接调用 Room 的 `UserDisconnected` RPC，Room 会将请求中的 session 与 Redis 当前的 `session_account:<user_id>` 映射比较，旧 session 会被忽略；状态更新会通过 `WATCH` 同时检查 session、房间和用户状态。等待房间中的断线用户会被移除，空房间删除；游戏中的用户会保留成员关系并标记 `connection_status: "disconnected"`，到游戏结束时再清理断线成员并恢复在线成员状态为 `in_room`。

Room 断线 RPC 使用 Message ID 幂等服务。当前 Gateway TCP disconnect handler 不生成 Message ID，也不调用此 RPC。Room 集成测试覆盖的是 RPC 层行为，不代表 Gateway 的 TCP 断线流程已经接通。

## Gateway 超时设置

Gateway 的 HTTP 路由通过 `http.TimeoutHandler` 使用统一请求超时。Gateway 自身的 Redis 调用和 UserData/Room gRPC 调用会收到请求 context；超时后 HTTP 返回 `503 Request timed out`。但 Room 内部当前部分 Redis 操作使用 `context.Background()`，HTTP deadline 不一定能取消已经进入 Room 的 Redis 工作。Redis/session 存储自身不可用时，`POST /login_session` 返回 HTTP `503 Session service unavailable`；无效或过期 session 仍返回 HTTP `401`。

TCP 连接分别设置认证前等待、空闲读取、单次操作和写入超时。超时配置必须是正数 Go duration（例如 `3s`、`1m`）；无效配置会阻止 Gateway 启动。

| 环境变量 | 默认值 | 作用 |
|---|---:|---|
| `GATEWAY_REQUEST_TIMEOUT` | `10s` | 每个 HTTP 请求的总预算 |
| `GATEWAY_GRPC_RETRY_MAX_ATTEMPTS` | `3` | 可安全重试的下游 gRPC 调用总尝试次数，包含第一次 |
| `GATEWAY_GRPC_RETRY_INTERVAL` | `200ms` | 可安全重试的下游调用之间的等待间隔 |
| `GATEWAY_TCP_UNAUTHENTICATED_TIMEOUT` | `10s` | TCP 建连后完成认证的最长时间 |
| `GATEWAY_TCP_IDLE_TIMEOUT` | `45s` | 两次 TCP 消息读取之间允许的最长空闲时间 |
| `GATEWAY_TCP_OPERATION_TIMEOUT` | `5s` | TCP auth、chat、heartbeat 等操作的 context deadline |
| `GATEWAY_TCP_WRITE_TIMEOUT` | `10s` | 单次 TCP 写入的 deadline |

Docker Compose 默认使用上述值。可在项目根目录 `.env` 覆盖，例如：

```env
GATEWAY_REQUEST_TIMEOUT=8s
GATEWAY_GRPC_RETRY_MAX_ATTEMPTS=3
GATEWAY_GRPC_RETRY_INTERVAL=200ms
GATEWAY_TCP_UNAUTHENTICATED_TIMEOUT=12s
GATEWAY_TCP_IDLE_TIMEOUT=60s
GATEWAY_TCP_OPERATION_TIMEOUT=4s
GATEWAY_TCP_WRITE_TIMEOUT=5s
```

修改后重建 Gateway：

```bash
docker compose up -d --build gateway
```

Gateway 对 UserData 登录和 Room 信息查询遇到 `UNAVAILABLE` 时重试；这两种操作可以安全重复。默认间隔为 200ms，最多尝试 3 次（包含首次调用），并受原请求的 context deadline 限制。注册和房间状态变更不会自动重试。Room 变更请求带有 Message ID 状态校验，但每个新的 HTTP 请求都会生成新 ID，因此不能去重 HTTP 客户端重试。`DEADLINE_EXCEEDED` 和其他状态码不会触发重试。

## 密码哈希并发限制

UserData 的注册 `PasswordEncoder.encode()` 和登录 `PasswordEncoder.matches()` 共用一个公平 Semaphore。Compose 默认配置如下：

| 环境变量 | 默认值 | 作用 |
|---|---:|---|
| `USERDATA_PASSWORD_HASH_MAX_CONCURRENCY` | `10` | 同时执行 BCrypt 的最大数量；设为 `0` 可关闭执行并发上限 |
| `USERDATA_PASSWORD_HASH_ACQUIRE_TIMEOUT` | `5s` | 等待执行许可的最长时间 |
| `USERDATA_PASSWORD_HASH_MAX_WAITERS` | `100` | 等待队列最大长度；设为 `0` 表示无可用许可时立即拒绝 |

修改根目录 `.env` 后重建 UserData：

```env
USERDATA_PASSWORD_HASH_MAX_CONCURRENCY=5
USERDATA_PASSWORD_HASH_ACQUIRE_TIMEOUT=5s
USERDATA_PASSWORD_HASH_MAX_WAITERS=100
```

```bash
docker compose up -d --build userdata
```

达到等待队列上限或获取许可超时会返回明确错误，不会被当成密码错误或注册成功。对照压测时应同时比较 BCrypt 执行 P95、等待 P95、端到端 P95、完成速率、CPU 和拒绝次数。

## 内部 gRPC API

### UserData：`UserDataService`

Proto：[`proto/user_info/login.proto`](proto/user_info/login.proto)

服务地址：`userdata:26529`

| RPC | 请求 | 响应 | 作用 |
|---|---|---|---|
| `UserRegistration` | `message_id`, `account_id`, `password` | `message_id`, `result` | 创建用户，账号重复时 `result=false` |
| `UserLogin` | `message_id`, `account_id`, `password` | `message_id`, `result`, `session_id` | BCrypt 校验密码；成功生成 session ID |

UserData 负责用户凭据和密码哈希；Gateway 负责将 UserData 返回的 session 写入 Redis。

UserData 将密码哈希或数据库准入容量耗尽映射为 `RESOURCE_EXHAUSTED`，重复 Message ID 映射为 `ALREADY_EXISTS`，缺失/非法 Redis Message ID 状态映射为 `FAILED_PRECONDITION`。Gateway 当前把这些登录错误映射为 HTTP `500`。Gateway 与 Room gRPC client 使用 insecure transport credentials，服务间没有 TLS 或认证。

### Room：`RoomService`

Proto：[`proto/room/room_4_gateway.proto`](proto/room/room_4_gateway.proto)

服务地址：`room:26528`

| RPC | 作用 |
|---|---|
| `GetRoomInfo` | 获取房间成员 ID |
| `CreateRoom` | 创建 5 位房间号，房主自动加入 |
| `JoinRoom` | 加入 waiting 且未满的房间 |
| `LeaveRoom` | 离开房间，空房间删除 |
| `SetPreparation` | 设置/取消准备 |
| `StartGame` | 房主在所有成员准备后开始游戏 |
| `EndGame` | 结束游戏并恢复 waiting 状态 |
| `UserDisconnected` | 根据 session 校验断线用户并清理 Room/Redis 状态；Gateway TCP 断线流程当前未接入此 RPC |

除只读的 `GetRoomInfo` 外，所有变更 RPC 请求都带有 `message_id`，并按 Redis 中的 `uncompleted`/`completed` 状态校验。详细流程和当前限制见 [Room Message ID 状态流程](#room-message-id-状态流程)。

## Redis 数据字典

Redis 默认无密码，开发环境地址为 `redis:6379`。下面的 key 是当前代码实际使用的格式。

### Session 双向索引

#### `session:<sessionId>`

类型：String
TTL：`7 days`
值：

```text
session_account:<accountId>
```

用途：由 TCP auth、`/login_session` 和 Gateway 房间 HTTP API 反查账号。

#### `session_account:<accountId>`

类型：String
TTL：`7 days`
值：

```text
session:<sessionId>
```

用途：保证同一账号只有一个当前 session。重新登录时 Gateway 会删除旧的双向索引。

### 用户在线/房间状态

#### `user_status:<userId>`

类型：String
首次创建 TTL：`30 seconds`
Heartbeat：只刷新 TTL 到 `30 seconds`
Room/Game 服务更新时：TTL 通常为 `0`（永久，直到业务显式覆盖或删除）

当前 JSON 值：

```json
{
  "user_id": "alice",
  "status": "in_room",
  "room_id": "12345"
}
```

`room_id` 仅在用户位于房间时出现；游戏中断线时还可能出现 `connection_status: "disconnected"`。

允许的状态：

| 状态 | 含义 |
|---|---|
| `in_lobby` | 已登录，在大厅 |
| `in_room` | 已加入房间 |
| `in_game` | 游戏进行中 |

注意：`in_lobby` 由 TCP `auth` 成功后创建，不是 HTTP 登录的副作用。Gateway heartbeat 不更新 `status`，只续期；Room 的创建、加入、离开、开始游戏和结束游戏负责更新状态 JSON。

同一账号再次成功登录时，Gateway 会先删除旧 session 的双向索引，再写入新 session，但不会主动关闭使用旧 session 认证的 TCP socket；之后新连接会覆盖本 Gateway 进程内连接 map 中该账号的旧连接引用。Heartbeat 的 `EXPIRE` 不会重建已经过期或删除的 `user_status` key，但当前 handler 仍会把无 Redis 命令错误的调用确认成功。

TCP `auth` 每次都会把 `user_status` 写成 `in_lobby`，不会从已有房间/游戏状态恢复成员关系；因此用户仍在 `room:<roomId>` 中时重连，可能造成房间成员列表与状态 key 不一致。`createRoom` 也不会先检查用户是否已在其他房间，重复创建会覆盖其状态 key，但不会移除旧房间中的成员记录。

### 房间

#### `room:<roomId>`

类型：String
TTL：`0`（无过期时间，除非房间为空时删除）
值：

```json
{
  "roomId": "12345",
  "maximumSize": 4,
  "userIds": ["alice", "bob"],
  "hosterId": "alice",
  "prepared": ["alice"],
  "status": "waiting"
}
```

字段：

| 字段 | 类型 | 说明 |
|---|---|---|
| `roomId` | string | 5 位房间号 |
| `maximumSize` | integer | 当前固定为 `4` |
| `userIds` | string[] | 房间成员 |
| `hosterId` | string | 房主用户 ID |
| `prepared` | string[] | 已准备成员 |
| `disconnectedUserIds` | string[] | 游戏中断线成员；为空时省略 |
| `status` | string | 当前流程主要在 `waiting` 与 `in_game` 间切换；结束清理也接受 `finished`，正常结束操作会直接回到 `waiting` |

Room 使用 Redis `WATCH`/事务更新 `room:<roomId>` 和相关 `user_status:<userId>`，避免并发加入、离开和准备操作覆盖彼此的更新。

### Redis key 总览

| Pattern | 类型 | TTL | 写入者 | 读取者 |
|---|---|---:|---|---|
| `session:<sessionId>` | String | 7 天 | Gateway | Gateway |
| `session_account:<accountId>` | String | 7 天 | Gateway | Gateway |
| `user_status:<userId>` | JSON String | 创建时 30 秒；Room 更新后通常永久 | Gateway/Room | Gateway/Room |
| `room:<roomId>` | JSON String | 永久 | Room | Gateway/Room |
| `message_id:<uuid>` | String（`uncompleted` / `completed`） | 1 小时；完成时重新计 1 小时 | Gateway 创建、UserData/Room 更新 | UserData/Room |

### UserData Message ID 状态与事务流程

Gateway 收到注册或登录请求后，为这次 gRPC 操作生成 UUID，并用 Redis `SET NX` 原子预留：

```text
key:   message_id:<uuid>
value: uncompleted
TTL:   1 小时
```

Gateway 把同一个 ID 放进 UserData 的 gRPC 请求。请求到达后，`UserService` 先调用 `IdempotencyService` 读取 Redis，再查询用户或执行 BCrypt：

| Redis 状态 | UserData 行为 | gRPC 结果 |
|---|---|---|
| `uncompleted` | 允许继续处理 | 处理后返回正常响应；例如密码错误仍可能是 `result=false` |
| `completed` | 拒绝重复处理 | `ALREADY_EXISTS` |
| key 不存在、ID 为空或其他状态 | 拒绝无效状态 | `FAILED_PRECONDITION` |

注册流程：

1. 先检查账号是否已存在。若已存在，UserData 在 MySQL 事务中只写入 `messages` 记录，提交后把 Redis 状态改为 `completed`，并返回 `result=false`。
2. 若账号不存在，在打开数据库事务前执行 BCrypt。
3. 在同一个 MySQL 事务中再次检查账号，并写入 `users` 和 `messages` 两条记录。
4. MySQL 事务提交成功后，UserData 把 `message_id:<uuid>` 的 value 从 `uncompleted` 改为 `completed`，并把 TTL 重置为 1 小时，再返回结果。

并发注册同一账号时，由 `uk_users_account_id` 唯一约束兜底；只有确认是这个账号约束冲突，才按账号已存在处理。Message ID 的冲突不会被误判为账号重复。

登录流程：

1. 验证 Redis 中的 Message ID 状态，然后查询账号并执行 BCrypt。
2. 无论密码正确、密码错误还是账号不存在，只要校验流程正常完成，UserData 都会在 MySQL 事务中记录该 Message ID。
3. MySQL 提交成功后，将 Redis 状态更新为 `completed`。
4. 只有登录成功时，UserData 才生成 session ID；Gateway 收到响应后再单独写入 session Redis key。

若 Message ID 缺失或 Redis 状态不合法，请求会在用户查询和 BCrypt 前失败。BCrypt、数据库操作或事务提交失败时，不会标记为 `completed`；事务回滚时，`users`/`messages` 的写入也会一起回滚，Redis 保持 `uncompleted`。重复 ID 若在并发时都读到了 `uncompleted`，数据库 `uk_messages_id` 唯一约束负责最终拦截；注册事务因 Message 写入冲突失败时，新用户也会回滚。

MySQL 提交与 Redis 状态更新不是一个分布式事务。如果 MySQL 已提交、随后 Redis 更新失败，数据库操作已经完成，但 Redis 可能仍是 `uncompleted`。此时重试不会重放第一次响应，数据库唯一约束会阻止重复插入。

当前 `messages` 表只保存唯一 Message ID 和创建时间，不保存业务响应或登录 session。因此 `completed` 的重复请求会返回 gRPC `ALREADY_EXISTS`，不会返回第一次的结果；这提供了重复执行保护，还不是完整的响应重放式幂等。Gateway 对 UserData 登录的 `UNAVAILABLE` 会用同一个 Message ID 重试；若第一次其实已经提交、只是响应丢失，重试会遇到 `ALREADY_EXISTS`。Gateway 当前没有为 `ALREADY_EXISTS` 或 `FAILED_PRECONDITION` 设置专门的 HTTP 映射，会走通用错误响应。

Gateway 创建 Message ID 时设置 1 小时 TTL；UserData 或 Room 标记为 `completed` 时会把 TTL 重新设置为 1 小时。未完成的 ID 从 Gateway 创建起一小时后过期，已完成的 ID 从完成时起一小时后过期。MySQL 的一天前 Message 清理方法不控制 Redis key 的过期时间。

### Room Message ID 状态流程

Gateway 调用 Room 的变更 RPC 前，会生成 UUID，并通过共享 Redis 的 `SET NX` 预留 `message_id:<uuid>`，初始值为 `uncompleted`、TTL 为 1 小时，再把同一个 ID 放入 Room gRPC 请求。直接调用 Room gRPC 的客户端也必须先按此方式预留 key；Redis 中没有该 key 时，Room 会拒绝请求。

Room service 层的 `IdempotencyService` 在执行业务操作前检查状态：

| Redis 状态 | Room 行为 | gRPC 结果 |
|---|---|---|
| `uncompleted` | 执行变更；成功后改为 `completed`，并重新设置 1 小时 TTL | 正常 RPC 响应 |
| `completed` | 拒绝重复 ID | `ALREADY_EXISTS` |
| key 不存在、ID 为空或其他状态 | 不执行变更 | `FAILED_PRECONDITION` |
| Redis 不可用 | 不执行变更，或报告完成状态写入失败 | `UNAVAILABLE` |

该流程覆盖创建房间、加入、离开、设置准备状态、开始游戏和结束游戏。`GetRoomInfo` 是只读操作，不使用 Message ID。Room 业务操作返回错误时，ID 保持 `uncompleted`。

状态读取、Room 操作和写入 `completed` 是分开的步骤，并非一个原子操作。两个携带同一 `uncompleted` ID 的并发请求可能同时通过检查并执行；如果 Room 操作成功但写入 `completed` 失败，Redis 仍可能是 `uncompleted`，重试时可能再次执行。已完成的请求会被拒绝，Room 不保存或重放第一次的响应。Gateway 每次收到新的 HTTP 请求都会生成新的 ID，因此 HTTP 客户端重试不会被这个机制去重。Gateway 当前也不会自动重试 Room 变更 RPC。

## MySQL 数据字典

数据库由 `.env` 中的 `MYSQL_DATABASE` 指定，默认是 `user_data`。UserData 使用 JPA `ddl-auto: update`，开发环境会自动更新表结构。

### `users`

实体：`com.duverge.userdata.entity.User`
表名：`users`

| 列 | 类型/属性 | 说明 |
|---|---|---|
| `id` | BIGINT，自增，主键 | JPA `IDENTITY` 主键 |
| `account_id` | VARCHAR（JPA 默认命名策略） | 用户登录账号，代码通过 `findByAccountId` 查询 |
| `password` | VARCHAR | BCrypt 哈希，不保存明文密码 |

### `messages`

实体：`com.duverge.userdata.entity.Message`
表名：`messages`

| 列 | 类型/属性 | 说明 |
|---|---|---|
| `id` | BIGINT，自增，主键 | JPA `IDENTITY` 主键 |
| `message_id` | VARCHAR，唯一约束 `uk_messages_id` | Gateway 为每个注册/登录 gRPC 请求生成的 UUID |
| `created_at` | DATETIME | 该请求 Message 记录的创建时间 |

`MessageService` 提供删除一天前记录的方法，但当前代码没有自动调度或调用该清理方法。当前 UserData 只通过 gRPC 暴露注册和登录，不提供用户查询、修改密码或删除用户的公开 API。

实体字段为 `users(id, account_id, password)`（account/password 非空，账号唯一约束为 `uk_users_account_id`）及 `messages(id, message_id, created_at)`（message 唯一约束 `uk_messages_id`）。当前没有检入 SQL migration；表结构由 JPA `ddl-auto: update` 创建/更新。

## MySQL 连接池与查询超时

UserData 使用 HikariCP。默认最多建立 10 个数据库连接；连接池无空闲连接时，借用连接最多等待 3 秒。MySQL TCP 建连超时为 3 秒，socket I/O 超时为 5 秒；Hibernate/JPA 默认查询超时设为 3 秒（配置单位为毫秒）。

可在根目录 `.env` 覆盖：

| 环境变量 | 默认值 | 含义 |
|---|---:|---|
| `MYSQL_POOL_MAX_SIZE` | `10` | Hikari 最大连接数 |
| `MYSQL_POOL_CONNECTION_TIMEOUT_MS` | `3000` | 等待获取连接的上限，毫秒 |
| `MYSQL_POOL_VALIDATION_TIMEOUT_MS` | `2000` | 校验连接的最长时间；必须小于获取连接超时 |
| `MYSQL_QUERY_TIMEOUT_MS` | `3000` | JPA 查询超时提示，毫秒 |
| `MYSQL_CONNECT_TIMEOUT_MS` | `3000` | MySQL TCP 建连超时，毫秒 |
| `MYSQL_SOCKET_TIMEOUT_MS` | `5000` | MySQL socket I/O 超时，毫秒 |

修改后重建 UserData：

```bash
docker compose up -d --build userdata
```

连接池上限限制实际数据库连接数，连接获取超时限制单个调用等待连接的时长。UserData 还会在 repository 操作前执行有界准入：默认最多 10 个操作同时执行、最多 10 个调用等待，等待上限为 1 秒。请让执行上限不大于 Hikari 最大连接数，避免准入后的操作继续堆积在连接池中。JPA 查询超时属于 JDBC/provider 提示；socket timeout 限制网络 I/O，并不保证 MySQL 服务端立即停止正在执行的 SQL。应同时观察 Hikari active/idle/pending 和数据库准入指标，并在隔离数据库中验证慢查询行为。

## 数据库操作准入限制

`UserService` 中所有 repository 操作共用一个公平信号量。默认最多 10 个操作同时执行，最多 10 个额外调用等待，每个等待调用最多等 1 秒。等待队列满或等待超时后，gRPC 返回 `RESOURCE_EXHAUSTED`；不会把过载伪装成用户不存在或注册成功。等待者使用现有 gRPC 请求线程，不会额外创建线程池。

可在根目录 `.env` 调整并重建 UserData：

| 环境变量 | 默认值 | 含义 |
|---|---:|---|
| `USERDATA_DATABASE_MAX_CONCURRENCY` | `10` | 同时执行的 repository 操作上限；建议与 `MYSQL_POOL_MAX_SIZE` 对齐 |
| `USERDATA_DATABASE_MAX_WAITERS` | `10` | 等待准入许可的调用上限；设为 `0` 时无空闲许可就立即拒绝 |
| `USERDATA_DATABASE_ACQUIRE_TIMEOUT` | `1s` | 等待准入许可的最长时间 |

Grafana 的 **Database admission and bounded waiters** 面板展示正在执行数、等待数、历史执行峰值及拒绝速率。Hikari pending 指标仍可用于观察此准入入口之外的连接池竞争。

## 状态机与业务约束

### 用户状态

```text
TCP auth 成功
   │
   ▼
in_lobby ── create/join ──► in_room ── startGame ──► in_game
   ▲                         │                      │
   └──────── leaveRoom ◄─────┘                      │
                                                     │
                         endGame ◄───────────────────┘
                              ▼
                          in_room
```

HTTP 登录只建立 session 索引；只有随后 TCP `auth` 成功，Gateway 才创建 `in_lobby` 状态。创建房间会让创建者直接进入 `in_room`。

### 房间状态

```text
创建 ──► waiting ── startGame ──► in_game
  ▲          │                         │
  │          └── leave/准备操作         │
  └──────────── endGame ◄──────────────┘
```

开始游戏的必要条件：

1. 请求者是 `hosterId`；
2. 房间状态为 `waiting`；
3. 所有成员都在 `prepared`；
4. 成员数量至少为 `2`；
5. 成员数量不能超过 `maximumSize`（当前为 `4`）。

## 测试与验证

Gateway 和 Room 是独立 Go module：

```bash
cd gateway && go test ./...
cd ../room && go test ./...
```

Gateway 测试按类型拆分：重试策略、错误分类、TCP 帧读写和连接生命周期等单元测试位于 `gateway/test/unit_test`；HTTP handler、UserData/Room gRPC 行为和 Redis 会话流程等集成测试位于 `gateway/test/integration_test`。Gateway 集成测试使用本地测试服务和轻量级 Redis 协议 stub，不需要单独启动 Redis。两类测试都会由 `go test ./...` 一并运行。

在仓库根目录仅运行某一类 Gateway 测试：

```bash
(cd gateway && go test ./test/unit_test)
(cd gateway && go test ./test/integration_test)
```

统计主要 HTTP、认证和 UserData 客户端路径的集成测试覆盖率：

```bash
cd gateway
go test -count=1 \
  -coverpkg=./internal/client/userdata,./internal/service/html/login,./internal/service/html/sessionLogin,./internal/service/auth,./internal/function,./internal/errors \
  -coverprofile=/tmp/gateway-integration.cover ./test/integration_test
go tool cover -func=/tmp/gateway-integration.cover
```

该命令统计的是指定包的覆盖率，不代表整个 Gateway 的总覆盖率。Room 单元测试位于 `room/test/unit_test`；集成测试位于 `room/test/integration_test`，通过 Redis 客户端验证多步骤房间流程。默认使用进程内 Redis 协议模拟器，因此不会因未配置 Redis 而跳过；设置 `RESILIENCE_REDIS_ADDR` 后可改为连接隔离的 Redis 服务。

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

Room 单元和集成测试默认使用进程内 Redis 模拟器，不需要启动 Redis。Room 集成测试还通过内存传输调用 gRPC handler，覆盖完整房间流程、主动离房清理、消息重放拒绝、失败操作保留重试状态，以及断线时查找房间等场景。模拟器不能替代真实 Redis 服务验证；要测试真实 Redis，请将 `RESILIENCE_REDIS_ADDR` 设置为隔离的测试 Redis 地址。测试使用唯一 key 并在结束时清理。覆盖率命令只统计 Room 的 service、operation 和 function 包，不代表整个 Room 模块。不要将测试指向生产或共享开发 Redis。

仓库里的 K6 生命周期脚本位于 `gateway/test/k6/benchmark.js`，需要包含 `k6/x/tcp` 扩展的 k6 构建。脚本会创建并持久化测试账号，每轮使用新的 `RUN_ID`，不要直接在生产数据上运行。默认场景按 10、25、50 VU 分阶段启动；压测记录和结果解释见 [`gateway/test/k6/baseline.md`](gateway/test/k6/baseline.md)。

Heartbeat 黑盒脚本：

```bash
go run scripts/heartbeat_blackbox.go
```

该脚本覆盖登录、TCP auth、heartbeat、房间和聊天链路；会创建不会自动清理的测试账号和房间。可用 `BASE_URL`、`TCP_ADDRESS` 覆盖入口；`SEED_STATUS=1` 会额外直接写入 Redis 测试状态。其他 smoke 脚本为 `bash scripts/curl_api_test.sh`（覆盖 HTTP 路由并写入测试账号/房间状态）和 `bash scripts/resilience-smoke.sh`（停止并重启 UserData、Redis，以验证故障期间请求有界返回）。运行所有黑盒/压测脚本前请确认服务已启动，并只使用隔离的开发环境，勿连接生产或共享 Redis/MySQL。

UserData 使用 Maven Wrapper 运行测试，需要 JDK 25：

```bash
cd userData/userdata
./mvnw clean verify
```

`verify` 会运行 Java 测试和 JaCoCo 检查；`UserService`、`MessageService`、`DatabaseConstraintClassifier` 要求行覆盖率与分支覆盖率均为 100%。UserData Dockerfile 使用 `mvn package -DskipTests` 构建镜像，因此镜像构建成功不代表 Java 测试已执行。

## 安全与已知限制

当前项目适合本地开发和学习，不应直接作为生产服务部署：

- Compose 中 Redis 没有密码和 TLS；
- Compose 会将 Gateway、Room gRPC、UserData gRPC、MySQL、Redis、Adminer、RedisInsight 发布到宿主机网卡；只有 Prometheus、Grafana 和 UserData metrics 绑定到 loopback；
- HTTP 没有 HTTPS；
- gRPC 没有 TLS 或服务间认证；
- `/room/endGame` 没有内部调用认证；
- TCP 连接管理器是单实例内存状态，Gateway 多副本时不会共享在线连接；
- 同一用户的新 TCP 连接会覆盖本实例连接 map 中的旧连接引用；没有跨副本连接注册表；
- 旧 session key 被删除后，已认证的 TCP socket 不会重新校验 session 或主动断开，因此 Redis session 失效不等于已建立连接被撤销；
- TCP 重连会把用户状态重置为 `in_lobby`；重复创建房间也可能覆盖当前房间状态而保留旧房间成员记录；
- 聊天消息目前不持久化；
- Room chat 当前不检查发送者是否属于目标房间；
- Room key 永久保存，只有空房间会删除；
- UserData 使用 `ddl-auto: update`，生产环境应使用正式 migration；
- 应增加请求体大小、字段长度、账号格式和速率限制；
- 应考虑 session 撤销、重放防护和更细粒度的授权；
- `game` 服务尚未启用，TCP `game` 消息目前只是占位；
- 当前若客户端正常关闭 TCP，服务端会记录 EOF 日志，这是连接生命周期日志，不等同于业务失败。

## License

本项目使用 [MIT License](LICENSE)。
