# Gateway ↔ Game gRPC Protocol (`game`)

本文档对应 `game_4_game.proto`。Gateway 侧副本位于 `proto/game/game_4_gateway.proto`；两份文件定义相同的 wire contract，仅 `go_package` 按各自 Go module 调整。修改协议时应同步两份文件，并在发布前比较消息、字段编号和 RPC 定义。

## 1. Overview

协议定义 Gateway 与 Game Server 节点之间的内部通信。Gateway 持有客户端 TCP 连接，负责认证后的客户端消息解析、会话和连接管理、将玩家消息路由到 Game；Game 管理 Game Instance 生命周期并执行业务逻辑，向 Gateway 返回结果、状态和事件。Game Instance 本身不依赖 gRPC 网络层，建议由 Game 服务的适配层转换 Proto 消息与内部命令/事件。

采用 gRPC 双向流是为了让同一条长连接同时承载 Gateway 到 Game 的命令和 Game 主动发出的状态/广播，避免为每个玩家建流，并支持低延迟持续同步。一个流可携带多个玩家、房间和 Instance 的消息。协议不涉及 Room 匹配、UserData 或客户端 TCP 帧格式。

## 2. Architecture

```mermaid
flowchart LR
  C[Game clients] <-->|TCP| GW[Gateway\nTCP/session owner]
  GW <-->|Connect bidirectional stream\nmultiple players and instances| GS[Game Server node]
  GS --> GI[Game Instance adapter / logic]
  GI -. internal commands and events .-> GS
  GW -->|RoomService.EndGame| R[Room Service]
```

Gateway 根据 `instance_id` 定位 Game Server 节点，并基于 `user_id` 将 Game 返回的玩家目标映射到仍然有效的客户端会话。`game_server_id` 标识发送端节点；多 Gateway/多 Game 节点下的注册、租约、负载均衡与故障转移由服务发现/调度层预留，不由 Proto 决定。

## 3. Service definition

```proto
service GameService {
  rpc Connect(stream GatewayMessage) returns (stream GameMessage);
}
```

`Connect` 是唯一 RPC，双方均可独立发送消息；调用建立后，每个方向保持顺序，但两个方向之间没有全序保证。生产部署应使用内部认证（如 mTLS）及有界消息大小、发送队列和超时策略。一个 Gateway 可按 Game 节点建立若干连接；不是每玩家一条连接。

## 4. Envelope and message definitions

`GatewayMessage` / `GameMessage` 是流上的信封。公共字段为：

| Field | Type | Meaning |
|---|---|---|
| `message_id` | `string` | 每条消息唯一标识；重试时沿用原值以便去重。 |
| `request_id` | `string` | 命令与结果关联；无请求关联的主动推送可为空。 |
| `gateway_id` | `string` | 发送消息的 Gateway 实例标识。 |
| `game_server_id` | `string` | Game 响应/事件的来源节点标识。 |
| `protocol_version` | `uint32` | 协议主版本，当前为 `1`。 |
| `sent_at` | `google.protobuf.Timestamp` | 发送时间；用于观测，不应用作唯一排序依据。 |
| `body` | `oneof` | 具体消息类型；每个信封必须设置且只设置一个分支。 |

Proto3 未设置的标量会取默认值；接收端仍须校验必填语义字段（例如 ID 非空）。`request_id` 和 `message_id` 是不同概念：前者关联一次业务请求，后者标识单条传输消息。

### Gateway → Game (`GatewayMessage.body`)

| Message | Fields and use |
|---|---|
| `PlayerJoin` | `user_id`, `instance_id`, `room_id` 标识玩家与目标；`initial_data` 是可选、游戏定义的初始化字节。请求结果对应 `JoinResponse`。 |
| `PlayerLeave` | `user_id`, `instance_id`, `reason` (`LeaveReason`) 请求移除玩家；可用于主动离开或连接断开通知。 |
| `PlayerAction` | `user_id`, `instance_id`, 单调递增的玩家 `sequence`, `action_type`, 游戏定义的 `payload`。类型化外层字段稳定，payload 仅承载游戏特定动作数据。 |
| `PlayerReconnect` | `user_id`, `instance_id`, `reconnect_token`, `last_seen_sequence` 请求恢复会话并从已知位置继续同步。令牌由部署层安全管理。 |
| `GameControl` | `instance_id`, `action` (`ControlAction`), `reason`。用于 Start/Pause/Resume/Stop/Drain 等明确控制命令。 |
| `Heartbeat` | `nonce`, `lease_seconds`。探测流健康并协商期望租约；响应必须回送相同 nonce。 |

### Game → Gateway (`GameMessage.body`)

| Message | Fields and use |
|---|---|
| `JoinResponse` | `user_id`, `instance_id`, `accepted`, `error_code`, `error_message`, 可选 `initial_state`；带原请求 `request_id`。 |
| `ActionResponse` | `user_id`, `instance_id`, `sequence`, `accepted`, 错误字段及可选 `result`；按动作序号与请求关联。 |
| `PlayerStateUpdate` | 目标 `user_id`, `instance_id`, `sequence`, 玩家状态快照/增量字节。Gateway 转发至该玩家会话。 |
| `GameStateUpdate` | `instance_id`, `sequence`, Instance 级状态快照/增量字节；Gateway 可按房间/订阅范围转发。 |
| `Broadcast` | `instance_id`, `target_user_ids`, `to_all_players`, `topic`, `payload`。定向玩家列表或全体范围；接收端应要求 `to_all_players` 与目标列表语义不冲突。 |
| `GameEvent` | `instance_id`, `event_type`, 可选 `target_user_ids`, `payload`，表达业务事件通知。 |
| `InstanceStatus` | `instance_id`, `state` (`InstanceState`), `detail`，通知启动、运行、排空、结束处理中、已结束、停止或失败。 |
| `HeartbeatResponse` | 回显 `nonce` 并给出 `lease_seconds`；仅确认通信活性，不代表业务健康的完整诊断。 |
| `ErrorResponse` | `code`, `message`, `retryable`。用于不能对应单个已知业务响应的协议/处理错误；可包含原 `request_id`。 |

`ErrorCode` 是应用层错误分类，不替代 gRPC status。连接级不可恢复错误使用 gRPC status 结束流；单条消息的可恢复业务错误使用对应响应或 `ErrorResponse`。`LeaveReason` 和 `ControlAction` 的 `*_UNSPECIFIED` 值不可作为有效操作。

## 4.1 Game completion routed through Gateway

Completion is carried on the existing `GameService.Connect` bidi stream; Game does not connect to Room. Once authoritative game logic decides an instance is complete, it calls `Server.CompleteInstance`. Game moves the instance to `FINISHING` and sends a `GameCompleted` event containing stable `completion_id`, `instance_id`, `room_id`, and completion time. Any connected Gateway stream can receive it. Gateway calls the existing Room `RoomService.EndGame` RPC with the same completion ID as `message_id`, then sends a correlated `GameCompletionAck` on that same stream. `handled=true, room_updated=false` means Room safely rejected an obsolete/missing instance association, so Game can still clean up the finished instance.

The Room RPC client retries `UNAVAILABLE` failures up to the configured number of attempts. Each RPC attempt has a bounded deadline; a deadline expiry is returned immediately rather than replayed under the expired context. Retries reuse the completion ID; Room's Redis completion marker makes duplicate requests safe. Gateway also reconnects its long-lived Game stream with bounded exponential backoff and sends heartbeat messages. If Gateway/Room handling ultimately fails or the stream closes before ACK, Game retains the instance in `FINISHING`; the deadline loop retries with the same completion ID and timestamp, backing off from 250 ms to 10 s. When GAME_REDIS_ADDR is set, Game persists the pending completion in the match checkpoint before sending it. The Game process replays this event until Gateway confirms handling. The completion ID and timestamp survive a restart, including when Room committed but the ACK was lost.

Room creates a unique `game_instance_id` when `StartGame` succeeds, stores it with the room, and returns it in `StartGameResponse`. Game logic associates its local instance with that ID and the room ID. Room validates the active association and atomically updates room/player state with a `game_completion:<message_id>` deduplication marker (24-hour retention). An old instance cannot mutate a newer game. Room-bound matches automatically invoke Server.CompleteInstance at GAME_MATCH_DURATION (default 60s). Snapshots include ends_at_unix_ms. No winner or score is assigned.

## 5. Communication flows

### Join, action, response, and server push

```mermaid
sequenceDiagram
  participant C as Client
  participant GW as Gateway
  participant G as Game node
  participant I as Game Instance
  participant R as Room Service
  C->>GW: TCP join request
  GW->>G: PlayerJoin (message_id, request_id, user_id, instance_id)
  G->>I: join command (internal adapter)
  I-->>G: result
  G-->>GW: JoinResponse (same request_id)
  GW-->>C: join result over TCP
  C->>GW: TCP PlayerAction
  GW->>G: PlayerAction (message_id, request_id, sequence)
  G->>I: action command
  I-->>G: action result/state event
  G-->>GW: ActionResponse (same request_id and sequence)
  G-->>GW: Broadcast / GameEvent (unsolicited, request_id may be empty)
  GW-->>C: route to targeted session(s)
  I->>G: explicit completion
  G->>GW: GameCompleted (stable completion_id)
  GW->>R: EndGame (same completion_id)
  R-->>GW: result
  GW->>G: GameCompletionAck
```

### Heartbeat

```mermaid
sequenceDiagram
  participant GW as Gateway
  participant G as Game node
  loop every configured interval
    GW->>G: Heartbeat (nonce, lease_seconds)
    G-->>GW: HeartbeatResponse (same nonce)
  end
  Note over GW,G: Missed lease/deadline triggers reconnect policy
```

### Stream loss and reconnect

```mermaid
sequenceDiagram
  participant GW as Gateway
  participant G1 as Previous Game node
  participant G2 as Selected Game node
  GW-xG1: stream lost
  GW->>GW: mark stream unavailable; buffer or reject bounded in-flight work
  GW->>G2: Connect new stream
  GW->>G2: Heartbeat / connection registration
  GW->>G2: PlayerReconnect(user_id, instance_id, last_seen_sequence)
  G2-->>GW: JoinResponse or ErrorResponse
  Note over GW,G2: Scheduler must route the instance to an owner or recover its state
```

After stream loss, gRPC does not replay messages. The Gateway reconnects with bounded exponential backoff and jitter, re-registers its identity, then resends only commands whose delivery outcome is unknown using the original `message_id`/`request_id`. Receivers should deduplicate by `(gateway_id, message_id)` for a documented retention window. Actions may additionally deduplicate by `(user_id, instance_id, sequence)`. These are protocol hooks; durable dedupe, buffering, state recovery and exactly-once effects are not implemented by the schema. If ownership cannot be recovered, return a retryable unavailable error rather than silently routing an instance to two nodes.

## 6. Error handling

- **Malformed protocol message:** reject missing IDs, unknown/empty `oneof`, invalid version or semantically invalid fields. Use `ErrorResponse` when the stream remains usable; use gRPC `INVALID_ARGUMENT` for a fatal stream contract violation.
- **Business failure:** return the matching response with `accepted=false` and a stable `ErrorCode`; include `request_id`. Do not encode expected failures as transport errors.
- **Transport/connection failure:** gRPC status and deadlines govern the stream. Retry `UNAVAILABLE`/transient failures with backoff; do not retry permanent authentication or invalid-argument failures automatically.
- **Duplicate or reordered action:** use `message_id` and action `sequence` for dedupe/order checks. A duplicate may receive the prior result or `ERROR_CODE_ALREADY_PROCESSED`; sequence gap handling is game-specific.
- **Flow control:** bound outbound queues and payload sizes. State updates may be coalesced/dropped according to game semantics; command responses and control messages should not be silently dropped.

## 7. Compatibility and versioning

The current protobuf package is `game`; a breaking contract change should move to a versioned package such as `game.v2` and a new service as needed. `protocol_version` provides an explicit handshake/diagnostic check and is currently `1`; incompatible versions should fail stream setup clearly. Adding optional fields or new `oneof` alternatives/enums is generally compatible, but older readers ignore unknown fields and must tolerate unknown enum numeric values. Never change a field number/type or reuse a removed field number/name: mark it `reserved` and deprecate before removal. Keep the two checked-in copies synchronized and compare generated descriptors in CI when CI is introduced.

## 8. Code generation

Prerequisites: `protoc` (Protocol Buffers compiler), official `protoc-gen-go`, and official `protoc-gen-go-grpc`. Install matching current releases with:

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
```

Ensure `$(go env GOPATH)/bin` is on `PATH`, and that the `google/protobuf/timestamp.proto` include directory from the protoc installation is available. From repository root:

```sh
protoc -I . -I "$(brew --prefix)/include" \
  --go_out=gateway --go_opt=module=gateway \
  --go-grpc_out=gateway --go-grpc_opt=module=gateway \
  proto/game/game_4_gateway.proto

protoc -I . -I "$(brew --prefix)/include" \
  --go_out=game --go_opt=module=game \
  --go-grpc_out=game --go-grpc_opt=module=game \
  proto/game/game_4_game.proto
```

On non-Homebrew systems, replace the second `-I` with the directory containing `google/protobuf/timestamp.proto`. Output layout:

```text
gateway/proto/game/gen/game_4_gateway.pb.go
gateway/proto/game/gen/game_4_gateway_grpc.pb.go
game/proto/gateway/gen/game_4_game.pb.go
game/proto/gateway/gen/game_4_game_grpc.pb.go
```

The Gateway module already depends on gRPC and protobuf. `game/go.mod` defines the isolated Game module with the same library versions; the generated package is used by the Game server transport and can also be built independently.

## 9. Usage examples

Illustrative protobuf text format for a Gateway join command (normally generated Go structs are sent):

```text
message_id: "gw-a:01JJOIN"
request_id: "join-req-42"
gateway_id: "gateway-a"
protocol_version: 1
sent_at { seconds: 1797000000 }
player_join { user_id: "user-7" instance_id: "match-91" room_id: "room-3" }
```

Game join result:

```text
message_id: "game-node-2:01JRESP"
request_id: "join-req-42"
game_server_id: "game-node-2"
protocol_version: 1
sent_at { seconds: 1797000001 }
join_response { user_id: "user-7" instance_id: "match-91" accepted: true }
```

Unsolicited instance broadcast:

```text
message_id: "game-node-2:01JEVENT"
game_server_id: "game-node-2"
protocol_version: 1
broadcast {
  instance_id: "match-91"
  to_all_players: true
  topic: "round.started"
  payload: "<game-specific bytes>"
}
```
