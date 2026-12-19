# Duverge

[English](README.md) | 中文

Duverge 是一个面向多人游戏场景的后端实验项目。项目包含 Go Gateway、Go Room、Go Game gRPC Server、Java/Spring UserData，以及 Redis 和 MySQL，使用 HTTP、TCP、gRPC 实现 JWT 身份认证、房间管理、准备状态和聊天，并通过 Prometheus 与 Grafana 监测服务和压测指标。

> 当前项目仍在开发中。本文档描述的是仓库当前代码中的实际接口和数据结构，不代表已经稳定的生产协议。接口、字段和 Redis key 可能继续变化。

## 目录

- [对局玩法与开发进度](#对局玩法与开发进度)
- [架构与服务](#架构与服务)
- [项目结构](#项目结构)
- [端到端请求工作流](#端到端请求工作流)
- [请求下发与错误返回](#请求下发与错误返回)
- [运行环境与启动](#运行环境与启动)
- [监控系统](#监控系统)
- [HTTP API](#http-api)
- [TCP 协议](#tcp-协议)
- [TCP 连接消息处理](#tcp-连接消息处理)
- [TCP 断线处理](#tcp-断线处理)
- [Gateway 超时设置](#gateway-超时设置)
- [HTTP 路由与依赖注入](#http-路由与依赖注入)
- [密码哈希并发限制](#密码哈希并发限制)
- [内部 gRPC API](#内部-grpc-api)
- [Redis 数据字典](#redis-数据字典)
- [MySQL 数据字典](#mysql-数据字典)
- [MySQL 连接池与查询超时](#mysql-连接池与查询超时)
- [数据库操作准入限制](#数据库操作准入限制)
- [状态机与业务约束](#状态机与业务约束)
- [测试与验证](#测试与验证)
- [安全与已知限制](#安全与已知限制)

## 对局玩法与开发进度

客户端通过 Gateway 的 HTTP 接口管理房间，通过已认证的 TCP 连接发送 `game` 消息。开局后先用 `mapPreview` 查看地图，再用 `playerJoin` 锁定阵容。后续 `playerAction` 共用玩家操作序号。启用 `private_updates` 接收私人状态，重连后用新快照重建视图。

### 房间、组队与匹配

| `room_type` | 单打 `solo` | 双打 `duo` |
|---|---|---|
| `custom` | 2–4 人直接开局 | 必须 2v2 |
| `match` | 1–3 人排队 | 1–3 人，三人按选队拆成 2+1 |
| `ranked` | 1–2 人排队 | 1–2 人排队 |
| `league` | 单人报名 | 邀请一名队友 |

创建时指定 `room_type`、`game_mode`，双打可用 `team_id` 选队（1 或 2）。等待期间房主可 `setMode`，成员可 `chooseTeam`，换队需经 `requestSwap`、`acceptSwap` 或 `declineSwap`。联赛邀请用 `inviteTeammate` 和 `revokeInvite`。非自定义房人数指报名小队，系统补齐四人。`startGame` 返回 `searching: true` 时仍在搜索，可 `cancelSearch`。用 `getRoomInfo` 刷新实际房间和实例。

### 开局、人口与时钟

主角色之外，军事、生产、探索各选 5 个不同模板，费用任意，可全选一费。局内按模板 ID 重复招募。每个职业分别记录人口和能力点，共六项，开局全为零。没有自动上阵的普通角色。招募先用该职业的 1 点专属额度，再用共享的 2 点自由额度。未花点数不占人口、不耗粮、不可交易。默认每 30 秒增加 1 自由点，战斗中也可招募。

每局独立调度，每名玩家的招募、生产和粮耗周期可分别调整。默认由 Game 进程在内存维护对局，Redis 保存进程租约等协调信息。进程存活时可重连，进程丢失后清理孤儿对局。可选快照恢复与优雅排空详见后文。

### 探索、迷雾与隐藏奖励

开局按种子等概率抽取十二种地图之一，特殊产出尚未启用。

| 中文名 | 英文名 | 特殊产出（待实现） |
|---|---|---|
| 冰河旅梦 | Glacial Reverie | 冰晶、远古化石 |
| 汉斯沙漠 | Hans Desert | 黄金、古代石板 |
| 喧闹丛林 | Raucous Jungle | 稀有种子、精灵遗物 |
| 稻中水乡 | Paddy Waterlands | 灵稻、碧水莲 |
| 极境孤岛 | Frontier Isle | 珊瑚、奇异兽卵 |
| 烬火山脉 | Emberfall Range | 龙鳞、火焰结晶 |
| 沉星海渊 | Starfall Abyss | 珍珠、沉船宝藏 |
| 暮光王庭 | Twilight Court | 装备图纸、历史文献 |
| 幽邃迷窟 | Hollow Labyrinth | 宝石、神秘矿物 |
| 云上天境 | Celestial Reach | 飞行生物、天空结晶 |
| 永寂陵园 | Everstill Necropolis | 灵魂碎片、诅咒遗物 |
| 幻彩菌林 | Prismatic Grove | 变异孢子、特殊药材 |

默认 21×21 地图共 441 格，固定 60 个资源地块（13.61%）。新地图暂停生成山丘，旧存档沿用原生成规则。基地相邻保底一丛普通浆果，附近保留淡水。其余作物在陆路可达的空地随机分布。作物字段 `crop_kind` 分别为 `berry`、`wheat`、`exotic_fruit`。

| 区域 | 源矿 | 晶矿 |
|---|---:|---:|
| 四个出生区（距各基地 1–3 格） | 4 | 0 |
| 四个扩张区（距各基地 5 格） | 4 | 0 |
| 四个交界区（每区各一座） | 4 | 4 |
| 中央 7×7 | 4 | 2 |
| 全图 | 16 | 6 |

距离按四方向曼哈顿距离计算，交界区沿中央横轴和纵轴各宽三格，排除中央区。全图共 480 源矿、180 晶矿。

个人地图区分未知、已发现（历史情报）和已侦查（实时可用）。只有已侦查格能向四邻扩展，路径断开不会降级。渡河由权限控制。

有探索人口时，单格基础耗时为 `20 / (探索人口 + 1)` 秒。支持指定单格或方向，切换目标保留进度，默认随机探索相邻未知格。零人口或无目标时暂停，不囤积探索次数。

| 奖励 | 对局分钟 | 每次重置范围 |
|---|---|---|
| 一级核心 | 3、6、9、12 | 4×4 |
| 二级核心 | 15、18 | 5×5 |
| 三级核心 | 20 | 6×6 |
| 魔石 | 25 起每 5 分钟 | 7×7 |

每次在秘密区域随机放一件奖励，首位实际侦查该格者获得。区域避开基地。空白平原恢复未知，原已侦查的山丘、水域和有内容的格子降为已发现。逐格重探，只有本人能解救被困工人。被困期间无法工作或离开，仍耗粮。

### 生产与饥荒

初始 150 粮，其余库存为零。每格限一人。每 10 秒，20 丛普通浆果、16 块麦田、2 格奇异果分别每格产 15、30、60 粮食。源矿和晶矿每 10 秒分别产 3 和 2，连续开采分别需 100 秒和 150 秒。作物无限，矿区初始储量均为 30，耗尽恢复空地，迷雾中的旧标记清除。效率默认 1，独立于费用，产量四舍五入为整数。整周期连续工作才结算，原子换人有效，撤回再派或争夺中断均失去当期产出。

首次侦查到的淡水锁定取水点，海水不可用。开局及水源被重置后各有三分钟恢复取水。手动绑定一名生产人员后不可撤回。每 10 秒每名实际人口消耗 10 粮，缺口持续累加为债务，粮食收入优先还债。清偿债务且没有生效的缺水状态才解除饥荒。

饥荒时探索速度减半，暂停招募点增长，禁止进攻、派兵防守和资源争夺。仍可生产、花已有点数招募、交易和回收。预警由客户端负责。

### 接触、战争与结算

侦查到他人基地或生产点、他人在自己已侦查区域开工、双方争夺资源，均可建立永久双向接触。双方记录首次接触的位置、时间和原因。接触后可私聊、定向交易。双打队友接触后共享地图，经济独立，从开局起禁止互攻和互相争夺。

多场战斗独立并行，每场限两人，派兵窗口 15 秒。`deployBattle` 选择军人，同一军人不能重复参战。`confirmBattle` 双方确认立即结算，超时按已选名单，`abandonBattle` 按零兵。双方投入全部损耗，平局也一样。

- 已知占用的地块只能主动争夺。双方基于同一空地版本在 500 毫秒内派工可自动触发争夺。第三人不能加入。胜者复工，平局无人控制。保护从获胜起持续至胜者下一生产周期边界后 60 秒，若当场新开周期则从当场计 60 秒。
- `attackBase` 攻击已侦查的敌方基地。默认生命值 10，对外隐藏，已侦查者可见受袭状态。每座基地同时只能防守一场，存活即保护 60 秒。每点实际伤害掠夺粮食和两种矿石各 10%，上限 50%。摧毁后转移全部七种库存，掠夺前撤销相关挂单。
- 存活时禁止观战。淘汰后用 `spectate` 查看目标完整私人视角，`stopSpectating` 退出。单打可选任意存活者，双打仅限存活队友。最后一人或一队获胜。结算记录排名、招募、损耗、探索、生产、拾取、饥荒时长、攻防、争夺和掠夺，支持重试投递。

### 交易、拍卖与回收

同刻先结算战斗。每名玩家的经济队列串行处理，拍卖优先于等待中的交易，不能打断执行中的交易。事件在所有参与者队首才开始倒计时。

- `tradeCreate` 指定已接触的玩家、双方物品与数量，可赠送或转让空闲军人。每个目标同时一笔，10 秒有效，无手续费。只预扣发起方物品，`tradeAccept` 时核验对方支付能力。`tradeReject`、`tradeCancel` 或超时退回。
- 饥荒玩家可 `auctionCreate`，每人限一场。其他存活者无需接触即可匿名 `auctionBid`。起价 1 粮，最少加 1，有效加价重置 5 秒窗口。只锁最高报价，截止时最高者成交。同价按服务器到达顺序，同刻可复现随机决胜。
- `systemSell` 即时换粮。源矿、晶矿每单位分别换 5、10 粮，军事人口每人 10 粮，一至三级核心分别换 100、200、400 粮，魔石换 500 粮。

### 科技与待实现内容

`upgradeTechnology` 立即升一级，无分支，不耗人口或招募点。每次可附加一个佐合物，跳过后不能补加。升级历史为私人数据。

| 目标等级 | 源矿 | 晶矿 | 额外消耗一件 |
|---|---:|---:|---|
| 1 | 30 | 0 | 无 |
| 2 | 30 | 15 | 一级核心或魔石 |
| 3 | 60 | 30 | 二级核心或魔石 |
| 4 | 60 | 30 | 三级核心或魔石 |

以下接口供后续扩展。默认对局尚未启用对应内容。

- 角色库、技能、地图限制（`AllowsHero`）、渡河能力（`SetRiverCrossing`）、情报授权（`Grant`、`Revoke`）、基地强化与修复（`SetBaseStats`、`RepairBase`）、特殊侦测（`EstablishContact`）和悬赏（`TradeException`）仍需具体玩法配置。
- `LevelProvider` 和 `CatalystProvider` 预留普通与特殊科技效果。`DiscoveryProvider` 支持在本人侦查时发现隐藏佐合物，生成条件待定。满级后预留 `MutationProvider` 消耗魔石触发异变，不再升级。
- [随机事件](game/internal/event)已有注册与可复现抽取（`NewRegistry`、`Select`）、选择校验（`Choice`）、效果计划（`EffectProvider`）、存档（`LifecycleCheckpoint`）及私人通知（`NoticeDelivery`）接口。正式事件池、实际执行、对局恢复和 Gateway 推送仍待接入。
- 后续工作还包括客户端对局界面与预警、赛季积分、联赛赛制与奖励、历史战绩、回放、家园和正式服压测。匹配队列本身不计算赛季积分。

[Game 测试说明](game/test/README.md)涵盖单元与集成测试。跨服务用例见 [test/e2e](test/e2e)。在仓库根目录运行以下命令。

```sh
(cd game && go test ./test/unit/... ./test/integration/...)
(cd gateway && go test -count=1 -run '^TestThemeSync$' ./test/integration_test/router)
```

## 架构与服务

```text
Client ──HTTP/TCP──> Gateway (Go)
                       ├──gRPC──> UserData (Java) ──> MySQL
                       └──gRPC──> Room (Go) ──> Redis :6379
Game (Go) 在 Compose 内监听 gRPC :26531，通过 Gateway 双向流通信
```

| 服务 | 语言 | 容器/端口 | 职责 |
|---|---|---|---|
| `gateway` | Go 1.26 | `26526` HTTP、`26527` TCP、`9091` metrics（仅内部） | 对外入口、JWT 身份认证、TCP 认证、heartbeat、聊天、HTTP 房间 API |
| `userdata` | Java 25 / Spring Boot | `26530` gRPC、`127.0.0.1:9091` metrics | 用户注册、BCrypt 密码校验与登录凭据验证 |
| `room` | Go 1.26 | `26529` gRPC、`9091` metrics（仅内部） | 房间、成员、准备状态、开始/结束游戏 |
| `redis` | Redis | `6379` | 用户在线状态、房间状态与业务幂等记录；Gateway JWT 身份验证不依赖 Redis |
| `mysql` | MySQL 8.4 | `3306` | UserData 用户持久化 |
| `prometheus` | Prometheus | `127.0.0.1:9090` | 抓取并保存各服务指标 |
| `grafana` | Grafana | `127.0.0.1:3000` | 查询 Prometheus 并展示仪表盘 |
| `adminer` | Adminer | `8080` | 开发环境数据库管理界面 |
| `redisinsight` | RedisInsight | `5540` | 开发环境 Redis 管理界面 |
| `game` | Go 1.26 | gRPC `26531`（Compose 内部） | 接受 Gateway `Connect` 双向流；通过 Gateway 中转实例完成通知 |

Compose 网络内通过服务名和容器端口通信：Gateway 访问 `userdata:26530`、`room:26529` 和 `redis:6379`；UserData 访问 `mysql:3306` 和 `redis:6379`；Room 访问 `redis:6379`。正常业务流程中客户端只连接 Gateway，Gateway 不直接访问 MySQL。Redis 由多个服务共享：Gateway 预留 message ID 并维护刷新令牌会话，UserData 或 Room 在各自处理成功后更新 message ID 状态。

Compose 将 Gateway HTTP/TCP、Room gRPC、UserData gRPC、MySQL、Redis、Adminer 和 RedisInsight 端口发布到未限定地址的宿主机端口，其他机器可能可以访问。Prometheus、Grafana 和 UserData metrics 明确绑定到 `127.0.0.1`；Gateway/Room metrics 只在 Compose 网络内可访问。其余发布端口仅用于开发环境，部署时必须按需限制网络访问。

Gateway 通过 Compose DNS `game:26531` 建立双向流连接。Gateway 通过同一条流转发开局、玩家加入、操作、状态广播和结束通知。

## 项目结构

```text
Duverge/
├── docker-compose.yml
├── .env                         # 本地环境变量，不应提交
├── gateway/                     # 对外 Gateway，Go
│   ├── cmd/server/main.go
│   ├── internal/router/         # HTTP 路由
│   ├── internal/middleware/     # HTTP 请求中间件
│   ├── internal/adapter/        # Redis Message ID/幂等记录适配器
│   ├── internal/server/         # HTTP/TCP 服务
│   ├── internal/service/html/   # HTTP handlers 和依赖接口
│   ├── internal/service/tcp/    # TCP 协议、认证、heartbeat、聊天
│   ├── proto/                   # Gateway 生成的 gRPC 代码
│   └── test/                    # Gateway 韧性测试和 K6 脚本
├── room/                        # Room gRPC 服务，Go
├── game/                        # Game gRPC Server，Go
│   ├── cmd/game/main.go
│   ├── config/config.yaml
│   ├── internal/config/         # 配置加载
│   ├── internal/server/         # 依赖组装与生命周期
│   ├── internal/transport/grpc/ # gRPC Server 和 Connect Handler
│   ├── proto/                   # Proto 文档和生成代码
│   │   └── gateway/gen/         # Game 侧生成代码
│   └── test/                    # Game 单元测试和集成测试
│       ├── unit/                # GameInstance / Manager 单元测试
│       └── integration/         # Main Server 生命周期集成测试
├── userData/userdata/           # UserData gRPC 服务，Java
├── proto/                       # gRPC/Protobuf 源文件
├── mysql/data/                  # 开发环境 MySQL 持久化目录
├── monitoring/                  # Prometheus 配置、Grafana provisioning 和 dashboard
├── scripts/                     # 黑盒/辅助脚本
└── runtime-validation-report.md # 历史验证记录
```


`mysql/data/` 是 Compose 挂载的本地 MySQL 数据目录，可能在运行时生成；它属于持久化开发数据，不是应用源代码。根目录 `.env` 是本地配置，不应提交生产凭据。

## 端到端请求工作流

1. **注册和登录**。Gateway 在 Redis 预留消息 ID，UserData 访问 MySQL 完成注册或验证密码。登录成功后 Gateway 签发短期 JWT 和刷新令牌。
2. **TCP 认证与聊天**。首帧携带访问令牌，Gateway 绑定玩家身份并初始化在线状态。心跳续期，聊天通过本机连接表投递。
3. **房间与开局**。房主建房，其他玩家加入，全员准备。Room 在 Redis 记录实例 ID，Gateway 经双向流发送 START 并等待 RUNNING。创建失败时按实例 ID 回滚。
4. **对局与结束**。玩家加入实例后按序发送操作。Game 广播状态快照，到时发送 GameCompleted。Gateway 调用 Room.EndGame 并返回确认，Game 随后清理实例。同一房间可再次准备开局。

## 请求下发与错误返回

| 环节 | 客户端观察到的结果 |
| --- | --- |
| HTTP 路由 | JSON 或操作类型错误通常返回 400，受保护路由缺少有效凭据返回 401，请求超时返回 503。 |
| 房间变更 | 同一幂等键对应不同请求时返回 409。Room RPC 错误通常返回 500。Game 创建失败返回 503，重试前应先确认房间状态。 |
| TCP 消息 | Gateway 检查帧长度、版本和身份后再分发。协议错误返回错误响应帧。Game 拒绝操作时在操作回执中返回 `accepted=false` 和错误说明。 |
| 断线 | Gateway 清理本机连接。已认证连接会通过 UserDisconnected 通知 Room。 |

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
JWT_SECRET=替换为至少 32 字节的随机密钥
```

可使用 `openssl rand -base64 48` 生成 `JWT_SECRET`。不要在源码或提交中保存真实密码或 JWT 密钥。`MYSQL_DATABASE`、`MYSQL_USER` 和 `MYSQL_PASSWORD` 会传给 `userdata` 与 `mysql`。
可选配置 `JWT_ISSUER`（默认 `gateway`）、`JWT_AUDIENCE`（默认 `game-server`）、`JWT_ACCESS_TOKEN_TTL`（默认 `15m`）和 `JWT_SIGNING_ALGORITHM`（当前仅支持 `HS256`）。

### 启动、查看和停止

```bash
# 首次启动或代码/Dockerfile 改动后
# 首次启动前生成本地开发证书，需要 Python 3 和 OpenSSL 3+
python3 scripts/service_certs.py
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

状态变更请求可以携带 `Idempotency-Key`（1–200 个字符，首尾不能有空格）。同一个逻辑请求重试时复用原 key；新请求使用新 key。Gateway 对规范化请求计算 HMAC，同 key 不同请求体返回 `409 Conflict`，已完成请求重放原 HTTP 状态码和响应体。登录每次都会向 UserData 验证凭据并签发新的 JWT，不缓存登录响应；注册和已认证变更仍使用 HTTP 幂等记录，已认证变更按 JWT `sub` 隔离。密码和 Token 不写入 Redis 幂等 key 或 payload hash。未提供 header 时不去重重试。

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
| `429` | 触发账号或来源 IP 限流，按 Retry-After 等待 |
| `503` | UserData 过载、限流器不可用、收到可识别的 deadline 错误（`Request timed out`）或 UserData gRPC 服务不可用（`UserData service unavailable`）；超时中间件本身不会自动返回此状态 |
| `500` | 其他 UserData、Redis 或数据库错误 |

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
  "accessToken": "<signed-jwt>",
  "refreshToken": "<opaque-token>",
  "tokenType": "Bearer",
  "expiresAt": "<RFC3339 timestamp>",
  "expiresIn": 900,
  "sessionId": "<same JWT; legacy response alias>"
}
```

Gateway 仅在 UserData 返回 `result=true` 后签发 Token；旧 `session_id` 响应字段不会作为身份凭据使用。登录可选传入 `deviceId`，响应新增独立的 `loginSessionId`；为兼容旧客户端，`sessionId` 仍是 Access Token 的别名。优先在后续 HTTP 请求中使用 `Authorization: Bearer <accessToken>`。为兼容旧客户端，受保护的房间路由暂时也接受 JSON `sessionId` 字段，但其值必须是 JWT，旧 Redis Session ID 不再有效。`/login` 本身不依赖 Redis Session。

错误：

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 `type` 不支持 |
| `401` | 用户名或密码错误 |
| `429` | 触发账号或来源 IP 限流，按 Retry-After 等待 |
| `503` | UserData 过载、限流器不可用、收到可识别的 deadline 错误、UserData 不可用、Message ID 预留失败或 Refresh Token Redis 操作失败 |
| `500` | 其他 UserData 错误或 JWT 签发错误 |

登录不写入 Redis Session，也不把 JWT 写入 Redis。Gateway 仍会为 UserData 的独立业务幂等契约预留 Redis Message ID；预留失败时登录返回 `503`，但已签发 JWT 的校验不访问 Redis。Gateway 从 `JWT_SECRET` 获取 HS256 密钥，缺少密钥时拒绝启动。登录重试会重新验证 UserData 并签发新的 Token，不使用登录响应缓存。注册仍可使用 `Idempotency-Key`；`HTTP_IDEMPOTENCY_HMAC_KEY` 用于业务幂等请求 HMAC，部署环境应配置高熵密钥。

### `POST /login_session`

兼容性 Token 校验端点。通过 Bearer JWT 认证成功时返回成功；JSON `sessionId` 仅作为旧客户端携带 JWT 的过渡方式。

请求：

```json
{
  "sessionId": "<signed-jwt>"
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
| `401` | Token 缺失、格式错误、签名无效、过期或 Claims 不匹配 |
| `503` | 当前端点无法提供认证服务 |

### `POST /profile/themes`

携带 `Authorization: Bearer <accessToken>`。发送 `{}` 读取自己，`ids` 最多附带 100 个公开资料查询，每个 ID 非空且不超过 128 字节。只能写入认证用户。下例同时更新三组字段并查询两人。

```json
{"ids":["alice","bob"],"save":true,"card":2,"home":1,"savePortrait":true,"portrait":3,"frame":0,"saveBio":true,"nickname":"Kai","signature":"Hello"}
```

分别用 `save`（`card` 0–5、`home` 0–4）、`savePortrait`（`portrait` 0–8、`frame` 0–4）、`saveBio`（`nickname` 1–12、`signature` 0–32）整组覆盖。未开启的组保留。文本去除首尾空白后按 UTF-16 码元计数，禁止控制符和行、段分隔符。

返回 `self` 和按 `ids` 顺序排列的 `items`，缺省字段为零或空串，`hasPortrait`、`hasBio` 表示是否已有对应数据。Redis 分组键为 `profile:theme:v1:<id>`、`profile:portrait:v1:<id>` 和 `profile:bio:v1:<id>`。响应禁止缓存。参数非法、未知字段或超过 32 KiB 返回 400，认证失败 401，方法错误 405，Redis 不可用 503。

### `POST /room/user`

当前支持的 `type`：

#### 创建房间：`createRoom`

请求：

```json
{
  "type": "createRoom",
  "room_type": "custom",
  "game_mode": "solo",
  "sessionId": "<signed-jwt; prefer Authorization: Bearer>"
}
```

成功响应 `200`：

```json
{
  "roomId": "12345"
}
```

创建者自动成为房主并加入房间，初始房间状态为 `waiting`，报名人数上限由房间类型和模式决定。

#### 创建房间错误

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 type 不支持 |
| `401` | 缺少或无效的 JWT |
| `500` | Room gRPC 调用失败 |

### `POST /room/room`

请求必须包含：

```json
{
  "type": "<operation>",
  "sessionId": "<signed-jwt; prefer Authorization: Bearer>",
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

> 上例仅展示兼容字段。实际房间号看 `active_room_id`，成员看 `user_ids`，另有 `room_type`、`game_mode`、`teams`、`maximum_size`、`status` 和 `game_instance_id`。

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
  "result": true,
  "gameInstanceId": "game-..."
}
```

等待中的房间由房主发起，全员须准备且满足房型人数要求。上例为已开局响应。返回 `searching: true` 时仍在匹配，尚无实例 ID。

#### 房间操作错误

| 状态码 | 条件 |
|---|---|
| `400` | JSON 非法或 type 不支持 |
| `401` | 缺少或无效的 JWT |
| `500` | Redis 或 Room gRPC 错误 |

Room gRPC 调用错误（包括加入条件不满足等业务错误）由当前 HTTP handler 统一返回 `500`；查询不存在的房间会返回 `401 Invalid room ID`。接口尚未按资源不存在、冲突或权限错误细分为 `404/409/403`。

### `POST /room/userPreparation`

设置当前用户的准备状态。

请求：

```json
{
  "type": "setPreparation",
  "sessionId": "<signed-jwt; prefer Authorization: Bearer>",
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

创建、加入、离开、开始游戏和设置准备状态等变更支持 `Idempotency-Key`。key 按 JWT 验证后解析出的 UserID 隔离；Token 不参与 payload hash。完成记录默认保留 24 小时。相同 key 用于不同操作或业务参数会返回 `409 Conflict`。`getRoomInfo`、`/login_session` 不在此客户端幂等范围内；缺少 header 时继续使用旧行为。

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
- `request_id` 是可选输入字段；游戏加入和操作回执会回显该字段，不用于去重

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
    "token": "<signed-jwt>"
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

1. 使用 Gateway Auth JWT Service 校验签名、算法、Issuer、Audience、`exp` 和必要 Claims；
2. 从验证后的 JWT sub 取得身份，调用 Room.UserConnected 原子登记新连接并恢复有效的成员关系。
3. Room 和 Redis 登记成功后才替换本地连接。登记失败时 TCP 认证失败，请稍后重试。
4. 允许 heartbeat、chat、game 消息。

认证失败不会绑定连接身份；已认证连接不能再次执行 auth 来切换 User ID。TCP 客户端继续使用既有 `data.token` 字段传 JWT，可选携带 `loginSessionId`。新 Access Token 的 JWT `jti` 会在 Redis 中映射到登录会话，因此迁移客户端时也可省略该字段；未在 Redis 登记的历史 JWT 仍可按旧方式认证。

同一 Gateway 进程内，每个账户最多保留一个活动 TCP 游戏连接。新连接认证成功后会原子替换并关闭旧连接，但不会撤销任一设备的 Refresh Token 会话。登出只撤销对应登录会话，且仅当当前连接所有者正是该会话时才断开连接。旧连接迟到的断线清理会检查连接代次，不会移除新连接。Redis 记录当前连接 ID，本地连接表负责关闭旧连接。跨 Gateway 主动关连接仍需单独实现。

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

心跳为有 TTL 的大厅状态续期 30 秒，保留房间和对局中的持久状态。正常环境推荐每 10 秒发送一次。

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

房主调用 HTTP `startGame` 成功后，Gateway 已收到 Game 返回的 RUNNING。每名玩家在已认证的 TCP 连接上分别发送以下 JSON 帧。使用实际房间号和返回的 `gameInstanceId` 替换示例值。非房主可在 playerJoin 中省略 instance_id，由 Gateway 从房间读取，之后使用 joinResponse 中的 instance_id。身份取自登录连接，Gateway 每次检查 Redis 房间成员、实例归属和 `in_game` 状态。

```json
{"version":"1.0","type":"game","request_id":"j1","data":{"type":"playerJoin","room_id":"12345","instance_id":"match"}}
```

等待 `data.type=joinResponse` 且 `accepted=true`。初始快照位于 `data.state`。每名玩家独立递增 sequence，从 1 开始。重复加入保留坐标和序号，按快照中该玩家的 sequence + 1 继续。

```json
{"version":"1.0","type":"game","request_id":"m1","data":{"type":"playerAction","room_id":"12345","instance_id":"match","sequence":1,"action_type":"move","payload":{"dx":1,"dy":0}}}
```

示例规则允许每轴移动 -1、0 或 1 格，不能同时为零。Game 拒绝跳号、重复序号、非法位移和未知操作，拒绝时不推进序号。加入和操作回执沿用 request_id，检查 `accepted` 和 `error`。Gateway 本地校验失败走标准 TCP 错误 response。

Game 通过 Broadcast 按网关和已加入用户定向发送完整快照。客户端按实例保留最大 revision，忽略重复或过期快照。操作超时可重新加入核对最新序号。默认内存模式下，移动不写入 Redis 对局快照。

```json
{"version":"1.0","type":"game","data":{"type":"gameStateUpdate","instance_id":"match","state":{"revision":2,"players":{"a":{"x":1,"y":0,"sequence":1}}}}}
```

在 gateway 目录运行 `go test -race ./test/integration_test/... -run TestPlayerStream -count=1`。测试需要同级 game 模块，使用临时 Game 进程、内存 Redis 和带帧协议的双向管道。

Game 和 Gateway 通过现有的 `GameService.Connect` 双向流传递实例完成通知。Game 发送 `GameCompleted`，Gateway 调用 Room 的 `RoomService.EndGame`，再通过同一条流返回 `GameCompletionAck`。Gateway 会使用相同幂等 ID 对 `UNAVAILABLE` 错误进行有限次重试，并在 Stream 断开后退避重连；通知失败时，Game 在 `FINISHING` 状态自动重试。Room 在开始游戏时返回 `game_instance_id`，Game 将其与 room ID 关联。Game 会在发送前持久化结束事件，重启后继续投递。

#### 招募与私人视图

每次加入或重连时传入 `private_updates: true` 订阅私人更新。省略该字段时继续使用旧版公共消息。订阅只控制是否接收推送，查看其他玩家的权限由 Game 服务判定。

```json
{"version":"1.0","type":"game","request_id":"j1","data":{"type":"playerJoin","room_id":"12345","private_updates":true}}
```

使用加入回执中的实例 ID。移动和招募共用每名玩家的操作序号。失败不消耗序号，超时后应重连确认已接受的序号，再决定是否重试。

```json
{"version":"1.0","type":"game","request_id":"r1","data":{"type":"playerAction","room_id":"12345","instance_id":"match","sequence":1,"action_type":"recruit","payload":{"template_id":"production-2","quantity":1}}}
```

- 初始普通角色为零。每个职业选择 5 个不同模板，费用可重复。用 template_id 招募 1 至 100 名同模板角色，旧版职业与费用组合只在唯一匹配时生效。本人 view.recruitment.dedicated 内 military、production、exploration 各 1 点，另有 2 点自由点。定时发放和余额、累计收支仅计算自由点。上例先扣 1 个生产专属点，再扣 1 个自由点，获得第一名生产角色，生产能力为 1.8。
- 初始粮食由 `GAME_INITIAL_FOOD` 指定，默认 150，其余库存为 0。粮食、源矿、晶矿、一级核心、二级核心、三级核心和魔石分别使用 `food`、`origin_ore`、`crystal_ore`、`tier1_core`、`tier2_core`、`tier3_core`、`mana_stone`，数量均为整数。招募点独立计算。默认每 30 秒（`GAME_RECRUITMENT_INTERVAL`）获得 1 点（`GAME_RECRUITMENT_AMOUNT`）。首次晚加入按开局以来的完整周期补发，暂停时冻结进度，已有余额仍可使用。
- 以 `actionResponse` 判断操作成败，异步推送可能在回执之前或之后到达。`privateStateUpdate` 发送本人状态，`playerViewUpdate` 发送获准查看的某个玩家的状态。两者与公共 `gameStateUpdate` 的版本独立。按实例、`viewer_id` 和 `target_id` 分别记录 `data.state.revision`。加入或重连时清空旧视图，之后用较新消息的 `view` 整体覆盖该目标的视图。缺失字段表示未知，显式的 0 表示已知数量为零，空对象表示撤销之前可见的全部信息。
- 本人 `view.recruitment` 包含余额 `balance`、累计获得 `total_earned`、累计消耗 `total_spent`、每次发放量 `amount`、周期 `interval_ms`、下次发放时间 `next_at_unix_ms` 和暂停状态 `paused`。获授权的观察者只能看余额。每个职业的 `population` 为人数，`power` 为实际能力点的千分值，例如 2800 表示 2.8 点。客户端不能自行授予权限。
- 单条更新超过 64 KiB 时，消息类型加 `Part` 后缀。按实例、类型、观察者、目标和版本分组，将每个 `data.state.data` 做 Base64 解码，按从 0 开始的 `index` 拼接。收齐 `total` 个分片后再解析完整 JSON 状态。重连时丢弃未收齐的分片。

运行 `python3 test/e2e/match_e2e.py --recruitment` 在独立 Docker 环境中验证两名玩家的招募和数据隔离，测试用发点周期为 1 秒。

#### 对局状态、故障恢复和排空

Compose 默认运行单个 Game 进程，通过 `GAME_REDIS_ADDR=redis:6379` 与 Room 共用 Redis。启动时可选择 `GAME_STATE_MODE`。

| 模式 | 对局运行中 | Game 进程崩溃后 |
|---|---|---|
| `memory`（默认） | 局内数据保存在内存。Redis 只为每局保存轻量 V2 记录 `game_match:<instanceId>`，每个进程共享一个 `game_server:<serverId>` 租约。 | 未结束的对局丢失。租约过期并经过宽限期后，Room 释放房间。 |
| `checkpoint` | 确认状态变化前写入完整 V1 快照。 | 恢复仍归属原房间的快照。停机时间计入原对局时长。 |

原进程仍在运行时，玩家断线可重新加入原局。内存模式下局内操作无需写入对局快照。Gateway 仍会读取 Redis 校验会话和房间成员。配置 Redis 后，两种模式都会在投递前保存待确认的结束通知，重启后按相同的完成 ID 重试。Room 按 ID 去重。Redis 记录丢失会影响恢复能力。

Game 每 5 秒续租，租约有效期 15 秒。进程重启后取得全新 ID。Room 发现原进程失联后等待 `ROOM_ORPHAN_GRACE`（默认 30 秒），再通过 Redis WATCH 复核归属和租约。扫描周期会增加少量延迟。单独运行 Game 且不设置 `GAME_REDIS_ADDR` 时，应关闭 Room 的孤立房间扫描。当前部署仅支持单个 Game 服务端点。

Game 收到 SIGTERM 或 SIGINT 后拒绝新局，允许已有对局继续至结束或排空超时。请按运维窗口设置 `GAME_DRAIN_TIMEOUT`（无限时模式默认 15 秒），并为 Docker 停止过程额外预留 gRPC 关闭时间。排空期间请保持 Gateway、Room 和 Redis 运行。同时关闭整套服务可能中断结束通知。

运行 `python3 test/e2e/match_e2e.py --memory-crash` 验证内存模式异常清理和房间复用。运行 `python3 test/e2e/match_e2e.py --recovery` 验证快照恢复、待确认事件重放和缺失快照清理。两者都使用独立 Docker 测试项目。负载脚本默认使用 checkpoint 模式，以便核对最终快照版本。

#### 对局计时与结束

Game 创建对局时抽取地图主题。房间成员可在锁定阵容前通过已认证的 TCP 连接查询主题。

```json
{"version":"1.0","type":"game","data":{"type":"mapPreview","room_id":"12345"}}
```

`mapPreviewResponse` 返回实例 ID，`data.state` 只包含 `map_theme` 和 `map_theme_zh`。重复查询不会占用出生位、创建角色或改变玩家操作序号。旧客户端仍可直接 `playerJoin`。

#### 个人地图和战争迷雾

每次发送 `playerJoin` 或 `playerReconnect` 时，在 data 中带上 `"private_updates":true` 可订阅个人地图及已有私人信息。地图以本方基地为 (0,0)，初始只显示基地和相邻作物。使用独立的地图版本号，按实例和 `viewer_id` 区分。

- `mapSnapshot` 完整替换客户端地图，包括重连时版本号未变的情况。
- `mapUpdate` 按相对坐标替换 `tiles` 中的格子。`fogUpdate` 还要求清除 `hidden` 中的格子及其历史记录。两者都只应用在本地版本等于 `base_revision` 时，成功后将版本设为 `revision`。多次变化可能合并发送。
- 超长消息的类型带有 `Part` 后缀。按 `index` 从零开始依次解码各片的 Base64 数据，拼齐 `total` 片后解析完整 JSON。丢失基线时重新发送 `playerReconnect` 获取快照。
- `discovered` 是发现时的历史记录，不能使用或向外延伸。`scouted` 提供实时资源信息，路径中断不影响其状态。只清除直接被迷雾覆盖的格子。客户端不能直接下达揭示命令。

#### 探索操作

首次成功加入后自动开始随机探索。所有探索角色共用一个计时器，基础单格耗时为 20 秒除以探索人口加一。没有探索人口或合法目标时暂停，不积攒额外次数。切换目标不重置计时，改变人口或效率时保留完成比例。

```json
{"version":"1.0","type":"game","data":{"type":"playerAction","room_id":"12345","instance_id":"game-example","sequence":1,"action_type":"explore","payload":{"mode":"directional","x":8,"y":6}}}
```

- `random` 只传 mode，未知和已发现的合法相邻格等概率入选。
- `manual` 指定一个可探索格，`directional` 指定远处终点。两者都传相对基地的整数 x、y。定向允许地图外的终点，按曼哈顿距离选择最近候选，同距随机。手动完成一格或定向抵达终点后恢复随机。
- 操作与移动、招募共用 sequence。无效请求不消耗序号。每次加入和重连带上 `private_updates: true`，可收到仅发给本人的 `explorationUpdate`。按实例和玩家分别处理 revision。使用相对坐标 target、destination 和 interval_ms、remaining_ms、paused、due_unix_ms 显示进度，暂停时没有截止时间。探索结果通过个人地图更新发送。

`GAME_MATCH_DURATION` 默认为 `0s`，对局无限时，加入回执和状态广播省略 `data.state.ends_at_unix_ms`。仅剩一名玩家或一个队伍时自动结算。

限时测试可设置 `90s` 或 `3m`。Game 创建实例时开始计时，重复 START、加入、重连均不改变截止时间。服务器以单调时钟判断到期，客户端按 Unix 毫秒截止时间显示倒计时。

限时局到期后拒绝新加入和移动，实例从 RUNNING 进入 FINISHING。完成通知使用 8 秒上下文，失败后从 250 毫秒开始倍增退避，最长间隔 10 秒，沿用原始完成 ID 和时间。Gateway 确认后，实例进入 FINISHED 并移除。开局回滚的 STOP 不会发送正常完成事件。

在 gateway 目录运行 `go test -race ./test/integration_test/... -run TestTimedMatchThroughGateway -count=1`，使用真实 Game 进程和模拟 Room gRPC 服务验证自动结束。

启动 Game Server：

```bash
cd game
go run ./cmd/game
```

默认读取 `game/config/config.yaml` 并监听 `0.0.0.0:26531`。Game 不直接连接 Room；实例完成后通过 `GameService.Connect` 双向流通知 Gateway，由 Gateway 调用 Room `EndGame`。可通过 `GAME_CONFIG` 指定其他 YAML 配置文件。收到 SIGINT 或 SIGTERM 后会尝试优雅关闭；构建检查可运行 `go build ./...`。协议及完成通知流程见 [`game/proto/README.md`](game/proto/README.md)。

在 Compose 外单独运行 Gateway 时，将 `GATEWAY_GAME_GRPC_ADDR` 设置为可访问的 Game gRPC 地址，例如 `127.0.0.1:26531`。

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
| `AUTHENTICATION_FAILED` | 认证失败 | JWT 缺失、签名无效、过期或 Claims 不匹配 |
| `FORBIDDEN` | 禁止操作 | 已认证连接重复 auth |
| `NOT_FOUND` | 资源不存在 | 房间不存在、私聊目标不在线 |
| `VERSION_MISMATCH` | 协议版本不支持 | version 不是 `1.0` |
| `INTERNAL_ERROR` | 内部错误 | Redis、网络或未分类服务错误 |
| `SERVER_CLOSED_ERROR` | 连接已关闭 | EOF/UnexpectedEOF |

认证失败和版本错误返回错误后会关闭 TCP 连接；普通业务错误通常保持连接。

## TCP 连接消息处理

`handler.HandleConnection` 负责协调一个持久 TCP 连接：设置认证前和空闲读取 deadline、循环读取带帧消息、委托处理解码后的消息，并在循环结束时触发断线清理。详细 JSON 解码、认证规则和各消息的业务分发已拆出。

相关组件都位于 `gateway/internal/service/tcp/handler`：

- `DecodeMessage` 调用 `connection.ReadMessage` 读取一个长度前缀帧，再将 JSON 解码为 `protocol.Message`。它保留现有由 `io.ReadFull` 支持的分帧读取行为，因此 TCP 分段到达时也能正常读取。帧读取成功但 JSON 非法时可以继续处理后续帧：发送 `INVALID_MESSAGE` 后继续循环。
- `ValidateMessage` 检查协议版本并返回结构化的 `ProtocolError`。认证和 chat handler 继续校验各自的 payload 字段；本次重构没有新增 wire 协议约束。
- `Processor` 为单个 Session 协调版本校验、认证状态和请求分发。`Authenticator` 与 `RequestDispatcher` 接口支持单元测试使用 fake。TCP auth 服务通过统一 Auth JWT Service 校验 Token，并只从已验证的 `sub` 写入身份后再将 Session 加入 `ConnectionManager`。
- 请求分发器把 chat 和 heartbeat 交给现有业务 handler；将 `game` 交给游戏消息处理器；未知消息类型仍返回现有错误响应。
- 响应 writer 使用现有协议响应编码器和 `Session.WriteMessage`，保留 JSON 格式、长度前缀帧、写入 deadline 和串行写入行为。

认证失败和版本不匹配仍发送原有错误包后关闭对应连接；普通消息错误仍保持连接。用户身份保存在各自的 `connection.Session` 中，不同连接的 Processor 不共享状态。`DisconnectHandler` 负责一次性本地清理；已认证连接断开时调用 Room 通知接口。

## TCP 断线处理

Gateway 的 TCP Read Loop 检测到 EOF、连接重置、读取 deadline 超时或其他不可恢复的读取错误时，会统一进入 Disconnect handler。同一连接只处理一次：从本地 ConnectionManager 移除并关闭 socket。Gateway 为已认证连接发送 UserDisconnected，携带独立连接 ID 和用于重试的消息 ID。

同一个 JWT 重连也会分配新的连接 UUID。Room 在更新状态的事务内检查当前连接 UUID，迟到的旧断线通知不会清除新连接。登录会话 ID 仍用于退出登录。

重连时先用有效 JWT 发送 auth。若仍在房间，成功响应的 data 包含 room_id 和 instance_id。若 instance_id 非空，已加入过该实例的玩家发送以下帧。

```json
{"version":"1.0","type":"game","request_id":"resume-1","data":{"type":"playerReconnect","room_id":"12345","instance_id":"match"}}
```

收到 reconnectResponse 且 accepted=true 后，用 state 覆盖本地快照，按 players 中自己的 sequence + 1 继续操作。截止时间保持不变。未加入过该局的成员先使用 playerJoin。若实例已经结束，请重新查询房间状态。

断线后的处理取决于用户所在状态：

- 用户不在房间或已被移出时，作为成功的空操作处理。
- 用户在等待房间时，Room 在 Redis 事务中移除成员和准备记录，必要时转移房主，并删除其 `user_status:<user_id>`；房间变空后按现有规则删除房间。
- 用户正在游戏时，保留房间成员关系和游戏状态，将用户标记为 `disconnected`，并让状态持续到游戏结束。
- 游戏结束时，移除断线成员及其用户状态；在线成员回到等待状态。重复执行结束清理不会改变已完成的状态。

Room 对断线消息执行幂等校验。通知只在超时预算内有限重试，Gateway 进程崩溃或依赖长期不可用时不保证送达。

## Gateway 超时设置

Gateway 的所有 HTTP 路由都通过统一注册函数应用集中定义的路由策略。`GET /health` 不额外设置超时；其他 HTTP 路由使用 `GATEWAY_REQUEST_TIMEOUT`（默认 `10s`），派生后的请求 context 会传给下游 gRPC 和 Redis 调用。超时中间件在 deadline 到期时取消 context；取消是协作式的，不会强制终止 handler，也不会自动生成 HTTP `503`。例如，`/login` 收到下游 deadline 错误时会映射为 `503 Request timed out`；其他 handler 仍按其现有错误映射响应。因此实际 HTTP 响应取决于 handler 和下游操作是否观察并报告取消。JWT 校验本身不访问 Redis；Redis 不可用不会阻止有效 JWT 的 HTTP 身份验证。

TCP 连接分别设置认证前等待、空闲读取、单次操作和写入超时。超时配置必须是正数 Go duration（例如 `3s`、`1m`）；无效配置会阻止 Gateway 启动。

| 环境变量 | 默认值 | 作用 |
|---|---:|---|
| `GATEWAY_REQUEST_TIMEOUT` | `10s` | 每个 HTTP 请求的总预算 |
| `HTTP_IDEMPOTENCY_LOGIN_TTL` | `15m` | 登录 HTTP 完成记录保留时间 |
| `HTTP_IDEMPOTENCY_REGISTER_TTL` | `720h` | 注册 HTTP 完成记录保留时间 |
| `HTTP_IDEMPOTENCY_MUTATION_TTL` | `24h` | 已认证变更 HTTP 完成记录保留时间 |
| `HTTP_IDEMPOTENCY_HMAC_KEY` | Compose 中默认使用 `MYSQL_PASSWORD` | 对规范化请求计算 HMAC，校验同 key 的请求内容 |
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

Gateway 对 UserData 登录和 Room 信息查询遇到 `UNAVAILABLE` 时重试；这两种操作可以安全重复。默认间隔为 200ms，最多尝试 3 次（包含首次调用），并受原请求的 context deadline 限制。gRPC 重试策略不会自动重试注册和房间变更。HTTP 客户端使用相同 `Idempotency-Key` 重试时，Gateway 会复用原 MessageID 并重放或恢复原响应；未携带该 header 时继续旧行为，不去重重试。`DEADLINE_EXCEEDED` 和其他状态码不会触发自动重试。

## HTTP 路由与依赖注入

`router.NewHTTPRouter` 是 Gateway HTTP 的组合入口：所有现有路径都经由 `RegisterRoute` 注册，并在这里集中应用每条路由的 `RoutePolicy` 和创建 handler。具体客户端在 `cmd/server/main.go` 创建，经 `server.HttpServer` 传入 router。

HTTP handler 依赖靠近消费方定义的窄接口。登录 handler 使用 UserData、Message ID 与 JWT 服务；Room handler 从统一 JWT 中间件注入的请求 Context 读取 User ID。handler 不再导入具体 Redis、UserData 或 Room client。

`adapter/redisstore.HTTPStore` 实现 Message ID 与 HTTP 幂等接口，并委托给 Redis 业务记录逻辑。现有 UserData client 直接满足登录接口。Room client 为 HTTP handler 使用的 RPC 提供直接方法，handler 不再通过 `GetClient()` 访问生成的 gRPC client。这样具体实现由组合入口选择，handler 可以在不启动 Redis 或 gRPC 服务的情况下用 fake 单测。

## 密码哈希并发限制

UserData 的注册 `PasswordEncoder.encode()` 和登录 `PasswordEncoder.matches()` 共用一个公平 Semaphore。Compose 默认配置如下：

| 环境变量 | 默认值 | 作用 |
|---|---:|---|
| `USERDATA_PASSWORD_HASH_MAX_CONCURRENCY` | `10` | 同时执行 BCrypt 的最大数量；设为 `0` 可关闭执行并发上限 |
| `USERDATA_PASSWORD_HASH_ACQUIRE_TIMEOUT` | `5s` | 等待执行许可的最长时间 |
| `USERDATA_PASSWORD_HASH_MAX_WAITERS` | `200` | 等待队列最大长度；设为 `0` 表示无可用许可时立即拒绝 |

修改根目录 `.env` 后重建 UserData：

```env
USERDATA_PASSWORD_HASH_MAX_CONCURRENCY=5
USERDATA_PASSWORD_HASH_ACQUIRE_TIMEOUT=5s
USERDATA_PASSWORD_HASH_MAX_WAITERS=200
```

```bash
docker compose up -d --build userdata
```

达到等待队列上限或获取许可超时会返回明确错误，不会被当成密码错误或注册成功。对照压测时应同时比较 BCrypt 执行 P95、等待 P95、端到端 P95、完成速率、CPU 和拒绝次数。

## 内部 gRPC API

### UserData：`UserDataService`

Proto：[`proto/user_info/login.proto`](proto/user_info/login.proto)

服务地址：`userdata:26530`

| RPC | 请求 | 响应 | 作用 |
|---|---|---|---|
| `UserRegistration` | `account_id`, `password` | `result` | 创建用户，账号重复时 `result=false` |
| `UserLogin` | `account_id`, `password` | `result`, 旧版 `session_id`（可忽略） | BCrypt 校验密码；Gateway 仅使用 `result`，以 `account_id` 作为已验证用户 ID 并自行签发 JWT |

UserData 负责用户凭据和密码哈希，不生成或校验 JWT。当前 Gateway 将已成功认证的 `account_id` 映射为 JWT `sub`；如果未来用户主键与 account ID 分离，应在 UserData 登录响应中增加明确的 user ID 字段并同步生成代码。

UserData 将密码哈希或数据库准入容量耗尽映射为 `RESOURCE_EXHAUSTED`，重复 Message ID 映射为 `ALREADY_EXISTS`，缺失/非法 Redis Message ID 状态映射为 `FAILED_PRECONDITION`。Gateway 将准入过载映射为 HTTP `503`，带 `Retry-After: 1`。内部 gRPC 使用双向 TLS。

### Room：`RoomService`

Proto：[`proto/room/room_4_gateway.proto`](proto/room/room_4_gateway.proto)

服务地址：`room:26529`

| RPC | 作用 |
|---|---|
| `GetRoomInfo` | 获取房间成员 ID |
| `CreateRoom` | 创建 5 位房间号，房主自动加入 |
| `JoinRoom` | 加入 waiting 且未满的房间 |
| `LeaveRoom` | 离开房间，空房间删除 |
| `SetPreparation` | 设置/取消准备 |
| `StartGame` | 所有成员准备后开始游戏，在 `room:<roomId>` 中记录新 `game_instance_id` 并返回该 ID |
| `UserConnected` | 注册当前 TCP 连接，恢复有效的房间和对局关联 |
| `UserDisconnected` | 校验连接 ID 后处理掉线 |
| `EndGame` | 结束并清理房间；Game 完成通知携带当前 instance ID 和稳定的完成事件 ID |

除只读的 `GetRoomInfo` 外，所有变更 RPC 请求都带有 `message_id`，并按 Redis 中的 `uncompleted`/`completed` 状态校验。详细流程和当前限制见 [Room Message ID 状态流程](#room-message-id-状态流程)。

### Game：`GameService`

Proto：[`proto/game/game_4_game.proto`](proto/game/game_4_game.proto)（Gateway 侧副本：[`proto/game/game_4_gateway.proto`](proto/game/game_4_gateway.proto)）

服务地址：默认 `0.0.0.0:26531`，通过 `game/config/config.yaml` 配置。

| RPC | 作用 |
|---|---|
| `Connect` | Gateway 与 Game Server 建立长期双向流，承载多玩家/多实例消息、心跳和 Game 完成事件 ACK |

Game Server 通过已有的 `GameService.Connect` 双向流连接 Gateway，Compose 已配置 Gateway 连接 Game 的地址。Game 将完成事件发给 Gateway，Gateway 调用 Room 的 `EndGame` 并在同一条流 ACK；遇到 `UNAVAILABLE` 会以稳定 completion ID 有限次重试，Stream 断开时 Gateway 会退避重连。Game 在对局到时后自动调用 `Server.CompleteInstance`。通知失败时实例保留在 `FINISHING`。收到确认后 Game 才删除持久化记录。双向流协议见 [`game/proto/README.md`](game/proto/README.md)。

## Redis 数据字典

Redis 默认无密码，开发环境地址为 `redis:6379`。下面的 key 是当前代码实际使用的格式。

### 用户在线/房间状态

#### `user_status:<userId>`

类型：String
首次创建 TTL：`30 seconds`
Heartbeat：只对已有 TTL 的状态续期，房间成员状态保持持久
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


重复创建房间仍可能让用户状态与旧房间成员记录不一致。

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
| `maximumSize` | integer | 按房间类型和模式确定 |
| `userIds` | string[] | 房间成员 |
| `hosterId` | string | 房主用户 ID |
| `prepared` | string[] | 已准备成员 |
| `disconnectedUserIds` | string[] | 游戏中断线成员；为空时省略 |
| `status` | string | 当前流程主要在 `waiting` 与 `in_game` 间切换；结束清理也接受 `finished`，正常结束操作会直接回到 `waiting` |

Room 使用 Redis `WATCH`/事务更新 `room:<roomId>` 和相关 `user_status:<userId>`，避免并发加入、离开和准备操作覆盖彼此的更新。

### Redis key 总览

| Pattern | 类型 | TTL | 写入者 | 读取者 |
|---|---|---:|---|---|
| `session_account:<userId>` | session:连接 UUID | 24 小时，心跳续期 | Room/Gateway | Room/Gateway |
| `user_status:<userId>` | JSON String | 创建时 30 秒；Room 更新后通常永久 | Gateway/Room | Gateway/Room |
| `room:<roomId>` | JSON String | 永久 | Room | Gateway/Room |
| `message_id:<uuid>` | String（`uncompleted` / `processing` / `completed`；UserData/Room 执行期间原子抢占为 `processing`） | 1 小时；processing 期间保留原 TTL，完成时重置为 1 小时 | Gateway 创建、UserData/Room 更新 | UserData/Room |
| `message_id_lease:<uuid>` | UserData 或 Room 的 owner token 与 `lease_until` 时间戳 | 与预留 key 同时过期；租约为 30 秒 | UserData/Room | UserData/Room |
| `idempotency:<sha256(scope, key)>` | HTTP 幂等 JSON 记录；不含原始 key 或密码 | `PROCESSING` 不过期；完成后按端点策略过期 | Gateway | Gateway |
| `message_result:<uuid>` | Room 变更操作的原始响应值 | 24 小时 | Room | Room |

### UserData Message ID 状态与事务流程

带 `Idempotency-Key` 的请求由 Gateway 原子创建 HTTP 幂等记录并预留内部 UUID MessageID。没有 header 的请求保留旧流程，为每次 gRPC 操作生成 UUID 并用 Redis `SET NX` 原子预留：

```text
key:   message_id:<uuid>
value: uncompleted
TTL:   1 小时
```

Gateway 把同一个 ID 放进 UserData 的 gRPC 请求。请求到达后，`UserService` 先查询 MySQL 是否已有该 ID 的完成记录；若有，则重放已持久化的注册/登录结果并修复 Redis 为 `completed`，不会重复执行用户操作。若没有，则原子抢占 Redis key，再查询用户或执行 BCrypt：

| Redis 状态 | UserData 行为 | gRPC 结果 |
|---|---|---|
| `uncompleted` | 原子改为 `processing` 后继续处理 | 处理后返回正常响应；例如密码错误仍可能是 `result=false` |
| `processing` | 拒绝同 ID 的并发请求 | `ABORTED` |
| `completed` 且结果仍保留 | 返回已保存的操作结果 | 正常 RPC 响应 |
| key 不存在、ID 为空或其他状态 | 拒绝无效状态 | `FAILED_PRECONDITION` |

注册流程：

1. 先检查账号是否已存在。若已存在，UserData 在 MySQL 事务中只写入 `messages` 记录，提交后把 Redis 状态改为 `completed`，并返回 `result=false`。
2. 若账号不存在，在打开数据库事务前执行 BCrypt。
3. 在同一个 MySQL 事务中再次检查账号，并写入 `users` 和 `messages` 两条记录。
4. MySQL 事务提交成功后，UserData 把 `message_id:<uuid>` 的 value 从 `processing` 改为 `completed`，并把 TTL 重置为 1 小时，再返回结果。

并发注册同一账号时，由 `uk_users_account_id` 唯一约束兜底；只有确认是这个账号约束冲突，才按账号已存在处理。Message ID 的冲突不会被误判为账号重复。

登录流程：

1. 在 MySQL 未找到完成记录后，先将 Redis 中的 Message ID 从 `uncompleted` 原子抢占为 `processing`，再查询账号并执行 BCrypt。
2. 无论密码正确、密码错误还是账号不存在，只要校验流程正常完成，UserData 都会在 MySQL 事务中记录该 Message ID。
3. MySQL 提交成功后，将 Redis 状态更新为 `completed`。
4. 登录成功后，Gateway 使用 account ID 作为 `sub` 签发 JWT。UserData 响应中的旧版 `session_id` 不参与身份验证，Gateway 不创建 Session Redis key。
5. Gateway 另生成 256 位随机不透明 Refresh Token，只将其 SHA-256 十六进制摘要写入 Redis，并返回 Access Token 与 Refresh Token。Access Token 仍无状态校验；UserData 所需 Message ID 的 Redis 预留保持不变。

`POST /auth/refresh` 不要求 Access Token。客户端提交 `refreshToken` 后，Gateway 校验 Redis 中的服务端记录，并原子地将旧 token 标记为已轮换、创建同一 family 的新 token；Refresh Token 每次有效轮换后重新获得 7 天有效期。旧 token 再次出现会撤销整个 family，拒绝刷新。Redis key 使用 `refresh:token:<sha256>` 保存账号、family、创建/到期时间和状态，`refresh:family:<family-id>` 保存 family 状态；两个 key 均按绝对到期时间设置 TTL。

`POST /auth/logout` 接受 Refresh Token 并撤销其 token family。若该记录能映射到当前账号，Gateway 也会移除并关闭该账号当前持有的 TCP 连接。此操作不会撤销已经签发的 Access Token；Access Token 在自身 `exp` 到期前仍有效。Refresh Token 和 access/refresh 交换接口在生产环境必须通过 HTTPS 访问，客户端应将 Refresh Token 放在系统安全凭据存储中。

MySQL 中业务操作与 `messages` 完成记录先一起提交，随后才把 Redis 改为 `completed`。Message ID 缺失或 Redis 状态不合法时，请求会在用户查询和 BCrypt 前失败。BCrypt、数据库操作或事务提交失败时，UserData 会把自己抢占的 Redis 状态释放回 `uncompleted`，并保留剩余 TTL；事务回滚时，`users`/`messages` 写入也会一起回滚。

Redis 通过 `uncompleted → processing` 原子抢占并发请求，MySQL 不负责抢占，只保存已完成记录；`uk_messages_id` 仍作为数据完整性保护。如果 MySQL 已提交、随后 Redis 更新失败，Redis 保持 `processing`。重试会先查到 MySQL 完成记录，重放数据库中保存的操作结果，并将 Redis 修复为 `completed`，不会重复执行业务。UserData 另存租约 key，包含 owner token 和绝对 `lease_until` 时间戳；运行期间每 10 秒续租 30 秒。若进程崩溃，租约到期后另一个 UserData 请求可原子接管，并在 MySQL 确认没有完成记录后继续执行。

`messages` 表保存操作类型和结果，不保存 session ID。MySQL 完成记录是 UserData 的恢复依据；如果记录已被清理，就无法从该 MessageID 重建结果。登录重放仍由 Gateway 再次向 UserData 校验，并在成功后签发新的 JWT 和 Refresh Token；JWT 不写入 Redis，Refresh Token 仅以 SHA-256 摘要写入 Redis。Gateway 已完成的 HTTP 幂等记录会按端点策略缓存原 HTTP 状态码和响应体。注册/登录仍是 MySQL 与 Redis 的分步提交，不构成跨 Redis/MySQL 的分布式事务。

Gateway 创建 Message ID 时设置 1 小时 TTL；UserData 或 Room 将状态设为 `processing` 时保留原 TTL，设为 `completed` 时把 TTL 重置为 1 小时。只要预留 key 仍存在，UserData 和 Room 都能接管已过期的租约。未完成 ID 从 Gateway 创建起一小时后过期，已完成 ID 从完成时起一小时后过期。UserData 每天 03:00 清理超过 31 天的 MySQL Message 记录；这不会改变 Redis key 的 TTL。

### Room Message ID 状态流程

Gateway 调用 Room 的变更 RPC 前，会生成 UUID，并通过共享 Redis 的 `SET NX` 预留 `message_id:<uuid>`，初始值为 `uncompleted`、TTL 为 1 小时，再把同一个 ID 放入 Room gRPC 请求。直接调用 Room gRPC 的客户端也必须先按此方式预留 key；Redis 中没有该 key 时，Room 会拒绝请求。

Room service 层的 `IdempotencyService` 使用 `WATCH` 同时监视状态 key 与租约 key，并在同一个 `WATCH`/`MULTI` 事务内将 `uncompleted` 抢占为 `processing`、写入 owner token 和 `lease_until`。过期租约也会以同样方式接管：

| Redis 状态 | Room 行为 | gRPC 结果 |
|---|---|---|
| `uncompleted` | 原子改为 `processing` 并写入 30 秒租约后执行变更；成功后改为 `completed` 并删除租约 | 正常 RPC 响应 |
| `processing` 且租约已过期 | 原子替换 owner token 和 `lease_until` 后执行变更 | 正常 RPC 响应 |
| `processing` | 拒绝相同 ID 的并发请求，不执行变更 | `ABORTED` |
| `completed` 且结果仍保留 | 返回已保存的操作结果 | 正常 RPC 响应 |
| key 不存在、ID 为空或其他状态 | 不执行变更 | `FAILED_PRECONDITION` |
| Redis 不可用 | 不执行变更，或报告抢占/完成状态写入失败 | `UNAVAILABLE` |

该流程覆盖创建房间、加入、离开、设置准备状态、开始游戏和结束游戏。`GetRoomInfo` 是只读操作，不使用 Message ID。Room 业务操作返回错误时，会原子释放抢占并恢复为 `uncompleted`。

相同 ID 的并发请求通过租约抢占保证只有一个会执行 Room 变更。每个变更事务都会监视租约 key 并校验 owner token 与截止时间；房间/用户状态变更、`processing` → `completed`、删除租约和写入 `message_result:<uuid>` 会一起提交。若进程在抢占后崩溃，`processing` 会保留到 30 秒租约过期；只要预留 key 仍存在，后续请求即可接管。完成结果保留 24 小时，Room 对重复 MessageID 返回原结果。HTTP 客户端使用相同 Idempotency-Key 重试时，Gateway 会复用原 MessageID，从而可在 Gateway 崩溃后恢复结果。该机制不代表 Redis 与 MySQL 之间具备分布式 exactly-once 保证。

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
| `operation_type` | VARCHAR，可空 | 可重放结果所属的 `login` 或 `register` 操作 |
| `operation_result` | BOOLEAN，可空 | 原始登录/注册布尔结果 |

`MessageService` 每天 03:00 清理 31 天前的 Message 记录，覆盖默认 30 天注册回放期限。当前 UserData 只通过 gRPC 暴露注册和登录，不提供用户查询、修改密码或删除用户的公开 API。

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

连接池上限限制实际数据库连接数，连接获取超时限制单个调用等待连接的时长。UserData 还会在 repository 操作前执行有界准入：默认最多 10 个操作同时执行、最多 200 个调用等待，等待上限为 1 秒。请让执行上限不大于 Hikari 最大连接数，避免准入后的操作继续堆积在连接池中。JPA 查询超时属于 JDBC/provider 提示；socket timeout 限制网络 I/O，并不保证 MySQL 服务端立即停止正在执行的 SQL。应同时观察 Hikari active/idle/pending 和数据库准入指标，并在隔离数据库中验证慢查询行为。

## 数据库操作准入限制

`UserService` 中所有 repository 操作共用一个公平信号量。默认最多 10 个操作同时执行，最多 200 个额外调用等待，每个等待调用最多等 1 秒。等待队列满或等待超时后，gRPC 返回 `RESOURCE_EXHAUSTED`；不会把过载伪装成用户不存在或注册成功。等待者使用现有 gRPC 请求线程，不会额外创建线程池。

可在根目录 `.env` 调整并重建 UserData：

| 环境变量 | 默认值 | 含义 |
|---|---:|---|
| `USERDATA_DATABASE_MAX_CONCURRENCY` | `10` | 同时执行的 repository 操作上限；建议与 `MYSQL_POOL_MAX_SIZE` 对齐 |
| `USERDATA_DATABASE_MAX_WAITERS` | `200` | 等待准入许可的调用上限；设为 `0` 时无空闲许可就立即拒绝 |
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

HTTP 登录签发令牌；只有随后 TCP `auth` 成功，Gateway 才创建 `in_lobby` 状态。创建房间会让创建者直接进入 `in_room`。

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
4. 成员人数和队伍分配符合房型及模式要求，排队房还需匹配补齐四人。

## 测试与验证

在仓库根目录使用 Python 3 和 Docker Compose v2 或更新版本运行双人对局测试：

```bash
python3 test/e2e/match_e2e.py
```

脚本构建 Gateway、Room、Game 和 UserData，启动独立 MySQL 和 Redis，使用随机本机端口和临时数据库。两名客户端通过 HTTP 注册、登录并使用真实 TCP 连接加入同一房间，先连续玩两局，再用第三局验证断线重连，每局 5 秒。最后验证等待房主转移、10 秒测试空闲超时和空房间清理。测试校验移动广播、旧 HTTP 结束接口返回 404、到时自动结束、Room 状态复位、Game 收到确认并清理实例，以及再次开局获得新实例 ID。Redis 只用于读取验证，不写入测试夹具。脚本退出时清理本次 Compose 项目。正常部署默认不限时。

已移除 HTTP 结束回调。Game 通过双向流触发 Gateway 调用内部 Room.EndGame。请限制 Room 的 gRPC 端口 26529 仅供受信网络访问。

Gateway 和 Room 是独立 Go module：

```bash
cd gateway && go test ./...
cd ../room && go test ./...
```

Gateway 单元测试位于 `gateway/test/unit_test`，覆盖重试策略、错误分类、TCP 帧读写、TCP handler 解码/校验/认证/分发和连接状态、HTTP 路由注册/超时 context 行为、HTTP handler 依赖注入、JWT 签发与验证、共享 middleware 中间件，以及 Refresh Token 随机生成、SHA-256 哈希、过期/撤销、轮换、重放检测、并发竞争和 Redis 故障。读取超时及断线清理、HTTP Store 测试也位于该目录。集成测试位于 `gateway/test/integration_test`，覆盖 HTTP 登录签发双 Token、Access Token 校验、Refresh Token 轮换和重放、并发刷新、登出撤销及 TCP 连接关闭，并保留 UserData/Room gRPC、JWT HTTP/TCP 认证和 Redis 业务状态测试。Gateway 集成测试使用本地测试服务、Refresh Token 的原子内存测试 Store 和轻量级 Redis 协议 stub，不需要单独启动 Redis；Refresh Token Redis Lua 脚本仍应在部署 Redis 上做一次环境级验证。以上测试都会由 `go test ./...` 运行。

JWT 签发与校验（`gateway/internal/service/auth/jwt.go`）及 HTTP 鉴权中间件（`gateway/internal/middleware/jwt.go`）合并覆盖率为 95.4%；Auth 相关业务在单元与集成测试合并后的覆盖率为 94.0%。Gateway 全模块覆盖率不包含在 Auth 覆盖率目标内。

```bash
cd gateway
go test -count=1 -coverpkg=./internal/service/auth \
  -coverprofile=/tmp/gateway-auth-core.cover ./test/unit_test/...
go test -count=1 \
  -coverpkg=./internal/service/auth,./internal/service/html/login,./internal/service/html/sessionLogin,./internal/service/tcp/auth \
  -coverprofile=/tmp/gateway-auth-related.cover ./test/unit_test/... ./test/integration_test/...
go tool cover -func=/tmp/gateway-auth-related.cover
```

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
  -coverprofile=/tmp/gateway-integration.cover ./test/integration_test/...
go tool cover -func=/tmp/gateway-integration.cover
```

该命令统计的是指定包的覆盖率，不代表整个 Gateway 的总覆盖率。Room 单元测试位于 `room/test/unit_test`；集成测试位于 `room/test/integration_test`，通过 Redis 客户端验证多步骤房间流程。默认使用进程内 Redis 协议模拟器，因此不会因未配置 Redis 而跳过；设置 `RESILIENCE_REDIS_ADDR` 后可改为连接隔离的 Redis 服务。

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

Room 单元和集成测试默认使用进程内 Redis 模拟器，不需要启动 Redis。Room 集成测试还通过内存传输调用 gRPC handler，覆盖完整房间流程、主动离房清理、消息重放拒绝、失败操作保留重试状态，以及断线时查找房间等场景。模拟器不能替代真实 Redis 服务验证；要测试真实 Redis，请将 `RESILIENCE_REDIS_ADDR` 设置为隔离的测试 Redis 地址。测试使用唯一 key 并在结束时清理。覆盖率命令只统计 Room 的 service、operation 和 function 包，不代表整个 Room 模块。不要将测试指向生产或共享开发 Redis。

Game Server 的测试按类型放在 `game/test/unit` 和 `game/test/integration`。从 `game/` 目录运行：

```bash
go test ./test/unit/...
go test ./test/integration/...
go test ./...
go test -race ./...
```

覆盖率需要显式包含被测的内部包：

```bash
go test -coverpkg=./internal/instance \
  -coverprofile=/tmp/game-unit-coverage.out ./test/unit/...
go tool cover -func=/tmp/game-unit-coverage.out

go test -coverpkg=./internal/server \
  -coverprofile=/tmp/game-integration-coverage.out ./test/integration/...
go tool cover -func=/tmp/game-integration-coverage.out
```

当前 Game 单元测试对 `internal/instance` 的语句覆盖率为 **94.2%**；Game Server 与 gRPC Stream Transport 集成测试合计覆盖率为 **62.7%**。更多测试说明见 [`game/test/README.md`](game/test/README.md)。

仓库里的 K6 生命周期脚本位于 `gateway/test/k6/benchmark.js`，需要包含 `k6/x/tcp` 扩展的 k6 构建。脚本会创建并持久化测试账号，每轮使用新的 `RUN_ID`，不要直接在生产数据上运行。默认场景按 10、25、50 VU 分阶段启动；压测记录和结果解释见 [`gateway/test/k6/baseline.md`](gateway/test/k6/baseline.md)。

Heartbeat 黑盒脚本：

```bash
go run test/e2e/heartbeat_blackbox.go
```

该脚本覆盖登录、TCP auth、heartbeat、房间和聊天链路；会创建不会自动清理的测试账号和房间。可用 `BASE_URL`、`TCP_ADDRESS` 覆盖入口；`SEED_STATUS=1` 会额外直接写入 Redis 测试状态。其他 smoke 脚本为 `bash test/e2e/curl_api_test.sh`（覆盖 HTTP 路由并写入测试账号/房间状态）和 `bash test/e2e/resilience-smoke.sh`（停止并重启 UserData、Redis，以验证故障期间请求有界返回）。运行所有黑盒/压测脚本前请确认服务已启动，并只使用隔离的开发环境，勿连接生产或共享 Redis/MySQL。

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
- TCP 连接管理器是单实例内存状态，Gateway 多副本时不会共享在线连接；
- 同一用户的新 TCP 连接会覆盖本实例连接 map 中的旧连接引用；没有跨副本连接注册表；
- 多 Gateway 之间尚未实现跨节点踢线。
- 聊天消息目前不持久化；
- Room chat 当前不检查发送者是否属于目标房间；
- Room key 永久保存，只有空房间会删除；
- UserData 使用 `ddl-auto: update`，生产环境应使用正式 migration；
- 应增加请求体大小、字段长度、账号格式和速率限制；
- 无状态 Access Token 在过期前不能即时撤销；若需要强制注销，应另行设计短 TTL、密钥轮换或撤销机制；
- Game 已加入 Compose，并通过 `GameService.Connect` 与 Gateway 建立双向流；完成事件由 Gateway 转发到 Room，Game 支持基础移动和状态同步，支持定时结束，尚未定义胜负与积分规则；
- 当前若客户端正常关闭 TCP，服务端会记录 EOF 日志，这是连接生命周期日志，不等同于业务失败。

## License

本项目使用 [MIT License](LICENSE)。

### 内部通信与 TCP 限流

26528 预留给 Gateway UDP，暂未监听或映射。Compose 仅对外发布 Gateway 的 26526 和 26527。管理界面和监控端口仅绑定本机。Redis 和 MySQL 通过 Compose 内网访问，可使用 `docker compose exec redis redis-cli`。共享内网中的容器仍须可信，Redis 没有启用认证。

Gateway 与 Room、Game、UserData 之间的 gRPC 强制双向 TLS。Gateway 校验服务 DNS 名，服务端只信任专门签发 Gateway 证书的客户端 CA。每个容器只读挂载自己的证书目录。开发脚本不会覆盖已有的 `.duverge-tls`，签发后销毁 CA 私钥。证书有效期 365 天，更新时停服并移走旧目录，重新生成后重建四个容器。生产环境请使用受管证书。Go 服务本地启动时可将 SERVICE_TLS_DIR 指向对应子目录，默认路径为 /run/service。UserData 默认从 /run/service 加载 PEM 文件。

每条 TCP 连接每秒恢复 60 条消息额度，上限 100 条。聊天另有每秒 3 条、上限 6 条的额度。认证前的消息也计入。超限返回 RATE_LIMITED 并断开。房间聊天校验当前连接归属、用户所在房间和在线成员列表，拒绝时返回 FORBIDDEN。运行 `python3 test/e2e/match_e2e.py` 和 `python3 test/e2e/match_e2e.py --recovery` 验证，测试自动生成临时证书。

独立运行 Java 的 UserData 测试工具时，需要能够解析并访问 `userdata:26530`，并将 `USERDATA_TEST_TLS_DIR` 指向受信任的客户端证书目录，包含 `ca.pem`、`cert.pem` 和 `key.pem`。

### 对局压力测试

在仓库根目录运行，依赖 Python 3.9+、OpenSSL 3+ 和 Docker Compose v2。脚本使用独立项目、随机回环端口、临时证书和临时数据库，退出时清理。默认使用 32 个双人房间。每个玩家交替移动，收到确认和双方一致的广播后再发下一步。每轮打印 JSON，校验失败时以非零状态退出。

```bash
# 4 和 32 房间的突发测试，各 3 轮，每房间每轮 160 次操作
python3 test/e2e/match_load.py
# 每房间每秒计划 100 步，持续 20 秒
python3 test/e2e/match_load.py --rate 100 --moves 2000 --repeat 1
```

突发模式统计发送到收到两份广播的耗时，定速模式从计划发送时间开始计时，包含积压和压测端调度延迟。wire_ 从实际发送计时，lag_ 记录客户端发包延误。moves_s 为所有房间的总操作数/秒。登录、开局、预热和最终 Redis 快照检查不计入吞吐。Redis 计数覆盖整个测试实例，包括 Lua 内部读取和后台清理。保留限流，每轮突发使用令牌桶积累的额度，不能把突发吞吐当作持续容量。测试栈 Redis 使用 tmpfs，生产环境 AOF 和公网延迟需单独测量。

### 注册登录保护和联合压测

Gateway 通过 Redis 共享 60 秒滑动窗口。登录每个来源 IP 默认 120 次（LOGIN_IP_RPM）、每个账号 10 次。注册每个来源 IP 默认 30 次（REGISTER_IP_RPM）、每个账号 5 次。两种操作独立计数，同一操作必须同时满足两个限制。IP 配置超出 1 到 100000 时使用默认值。账号去除首尾空白后转小写并散列。来源取直接连接地址，忽略转发头。共享 NAT 或反向代理后的玩家会共用 IP 额度。

HTTP 429 携带距下次可尝试的秒数，UserData 过载或限流 Redis 故障返回 503 和 Retry-After。客户端应等待指定时间并加入随机退避，注册重试沿用原 Idempotency-Key。注册和登录共享每个 Gateway 最多 210 个在途请求（AUTH_MAX_INFLIGHT），超出直接返回 503。数据库许可在开事务前获取，事务内的同步调用复用该许可，提交或回滚后释放。两个等待队列默认各 200，执行许可仍各 10，长队列可能增加响应时间。

运行 `python3 test/e2e/auth_match_load.py` 先检查默认限流，再在独立测试栈内把两个 IP 额度提高到每分钟 10000，模拟同一台压测机上的多个用户。账号限制保持启用。每阶段 32 个双人房间，每房间每秒 80 步，持续 10 秒。输出延迟数组依次为 P50、P95、P99（毫秒）。auth_tps 只计窗口内完成的请求，认证延迟包括窗口结束后排空的请求。最后连续三轮分别用 300 个并发注册和登录请求验证过载及恢复。测试依赖同上。可用 TEST_HASH_WORKERS=6 复测较小的 BCrypt 并发度，正式默认值仍为 10。
