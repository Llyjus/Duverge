# 殊途 · Game 组件搭建顺序

对应玩法设计 V0.1 §19.3。以下是实施计划。新增目录仅用 .gitkeep 保留，首次添加 Go 文件时可删除对应占位文件。

## 组件如何接入

沿用 internal/instance 的 GameInstance 管理每局状态，由它协调各玩法包。玩法包只接收必要数据，不反向导入 instance，也不直接调用 gRPC。每个组件按以下步骤开发。

1. 在对应目录的 types.go 定义输入、状态、结果和错误。区分可持久化状态与发给玩家的视图。
2. 在 rules.go 实现规则。由调用方传入时间、配置和必要的随机种子，避免组件自行启动计时器。
3. 在 rules_test.go 覆盖成功、边界、重复指令和失败后状态不变。
4. 在 instance 中接入指令或到期事件，统一校验玩家身份和对局状态，原子更新相关数据。扩展 persistence.go 的检查点与恢复测试。
5. 需要联网时再扩展协议和 transport/grpc，按玩家过滤结果。补充 test/integration 用例。

## 分阶段实施与验收

| 顺序 | 组件 | 工作与验收 |
|---|---|---|
| 1 | instance（已有）、scheduler | 扩展 loop.go 的 runMatch，按最近到期时间唤醒。区分玩法事件与对局结束，保留 Complete 和完成通知重试。模拟时钟验证恢复后不会重复结算。 |
| 2 | character、loadout、player、population、power | 定义角色模板和独立角色实例，校验并锁定阵容，初始化四人。验证相同角色可以独立工作，同类全局被动只生效一次。 |
| 3 | economy、recruitment | 建立库存及独立的招募点余额。正常状态下推进 30 秒增加 1 点，首次招募一名 1 费角色后对应专属点归零、人口加一。余额不足时两者都不变。 |
| 4 | tile、world、fog、exploration | 用固定种子生成地块和出生点，按玩家构建视图。验证甲探索完成后能看到资源，未探索的乙收到的数据中没有资源详情。 |
| 5 | production、survival | 按周期结算产粮和人口消耗。用普通农田与三人口验证每 10 秒产 15、耗 30。断粮后验证暂停招募点增长，恢复后正常增长。 |
| 6 | battle、settlement | 接入争夺、基地伤害、掠夺、淘汰和胜负。验证同一战斗只结算一次，最后一人获胜后沿用现有完成流程。 |
| 7 | technology、diplomacy、trade、event | 依次接入科技扣费与加成、关系校验、双边交易和随机事件。验证交易超时无损失，重复确认不会重复转账，战斗与交易独立计时。 |

## 首次联调

先完成第 1 至 3 步。用测试时钟推进到第 29 秒和第 30 秒，检查只有到期时发点。招募后保存并恢复，核对余额、角色实例、人口和下次发点时间。从 game 目录执行 go test ./... 回归现有测试。

文中的数值用于 V0.1 测试，统一从配置读取。第 5 步前确认地块容量、储量和饥荒时能否花存点。第 6 步前确认多点战力伤亡、平局、战中招募和重复争夺规则。现有截止时间触发完成，接入第 20 分钟终局阶段前需明确最终胜利条件。

## 阶段一调度器

每个定时房间独立维护任务堆，和对局截止时间共用一个计时器。通过 NewTimedManager 创建管理器并提供完成回调。普通实例没有事件循环，修改任务会返回 ErrInvalidState。玩法通过 GameInstance 调用下列方法，由实例锁串行处理。单独使用 scheduler.New 时由调用方同步访问并传入时间。

```go
err := match.RegisterTask(scheduler.Task{
    ID: "player-1:example:1", Type: "example",
    OwnerType: scheduler.Player, OwnerID: "player-1",
    Interval: 30 * time.Second, Recurring: true,
})
```

- Interval 必须为正。Recurring 默认为 false，此时 Interval 是单次延迟。ID 在本局内唯一，已执行的 ID 保留 TaskResult 至本局结束，不能重新注册。Payload 使用字节切片。Global 可省略 OwnerID，Player、Character、Tile、Battle、Trade 必须指定归属 ID。
- GetTask 和 GetTasksByOwner 返回副本。CancelTask 和 CancelByOwner 同时清理堆与索引，包括暂停任务。GetProgress 返回 0 至 1。周期任务 UpdateInterval 保留完成比例，剩余时间向上取整至纳秒。BaseInterval 记录初始周期。Pause 冻结进度，暂停中仍可改周期，Resume 从剩余时间继续。Reschedule 传入未来绝对时间，重置当前轮时长 Cycle，下轮恢复 Interval。到期时暂停、改周期或重排返回 ErrDue，等当前轮执行后再修改。
- 默认仅记录次数和最近一次计划时间。需要分发时使用 NewTimedManagerWithHandler，在纯函数中按 Task.Type 处理，返回新的结果数据。回调持有实例锁，必须快速返回，不得回调实例或产生外部副作用。失败会重试，同一回调可能再次运行。
- 每批最多执行 64 次，按原到期时间和 ID 排序。对局截止优先。启用 checkpoint 模式时，队列和结果一起写入原 V1 检查点，失败整批回滚。旧记录按空队列恢复。恢复时已暂停的任务保持冻结，其他任务计入离线时间。完成通知仍沿用原重试流程。

## 阶段二角色、阵容与玩家

GameInstance 的 players 管理网关、坐标与动作序号，gameplay 单独保存局内玩法。房间最多四人，无需等满员才初始化。首次 Join 会使用 loadout.Default()。已有可信预设时，服务端可通过下列调用替换首次加入的默认阵容。当前网络协议没有提交预设的字段。

```go
catalog, err := character.NewCatalog(templates)
if err != nil {
    return err
}
preset, err := loadout.Lock(catalog, draft)
if err != nil {
    return err
}
_, err = match.JoinWithLoadout(gateway, room, user, preset)
return err
```

- draft 指定主角色 HeroID 和 15 个 Slot。军事、生产、探索各有 5 个槽位，同职业可重复费用，不可重复模板，不要求携带一费，模板的职业和费用必须与槽位相符。目录和预设在边界复制模板与 PassiveIDs。重入和 Reconnect 保留已锁定阵容、角色 ID、任务与动作序号。
- 玩家从 Initializing 进入 Active，基地生命值为 10。初始普通角色为零，玩家自行招募。仅 Active 能编辑名册，允许转为 Eliminated 或 Finished，Eliminated 只能转为 Finished。状态转换由后续规则显式触发。
- match.Gameplay(user) 返回内部只读用途的状态副本。Attributes().Population 统计三职人数，Total() 求和。每个普通角色占一人，空闲与工作状态都计入，主角不占人口。Attributes().Power 按职业汇总基础值 Base 和生效值 Effective。每个角色的生效值为基础值加当前修正，SetCharacterModifier 覆盖修正量。负生效值和整数溢出会被拒绝。
- power.One 为 1000，1.8 点存为 1800。示例模板由 character.DefaultTemplates 提供，军事基础值依次为 1、1、2、2、4，生产为 1、1.8、2.8、3.8、5，探索暂用 1、2、3、4、5。费用仅用于定位槽位和后续招募，能力直接读取模板。
- 通过实例的 AddCharacter、RemoveCharacter、SetCharacterStatus 和 SetCharacterModifier 编辑名册。角色 ID 在局内按玩家和递增序号唯一分配，删除后不复用。重复角色独立计数，职业固定。GlobalPassives() 按当前主角及名册中的效果 ID 去重并排序，最后一个来源移除后该效果消失。此阶段只提供数据与内部操作，招募点结算、技能效果、饥荒和战斗规则留待后续阶段。
- 玩法变更与移动共用实例锁。Redis V1 检查点新增 Gameplay，保存完整阵容、玩家状态、角色及序号。恢复时校验归属、模板和 ID，并从名册重算属性。旧 V1 缺少该字段时按已有用户建立默认状态，下一次保存时补齐。写入失败会回滚本次修改。广播仍只发送原移动快照，私有修改不推进移动版本号。

从 game 目录运行 `go test -count=1 ./...` 回归全部测试，运行 `go test -race -count=1 -run '^TestPhase2' ./test/unit ./test/integration` 检查本阶段并发场景。

## 阶段 3A 局内内存与退出

- `GAME_STATE_MODE=memory` 是新局默认配置。在 Game 和 Room 共用 Redis 时，每个 Game 进程生成随机 ID，每 5 秒续期一次 `game_server:<ServerID>`，有效期 15 秒。失去租约时停止处理并退出，过期身份不能重新续期。断网期间只在本地租约有效期内接受输入。未设置 `GAME_REDIS_ADDR` 仅适合单机开发，此时无租约、持久通知或跨服务回收。
- 开局写入 `game_match:<ID>` V2，保存房间、实例、所属进程、创建和截止时间以及状态。限时局的运行记录在截止约 24 小时后过期。无限时局不设记录过期时间，沿用进程租约和房间清理机制。加入、重连、移动、角色修改与任务调度只使用本进程状态。在线重连沿用原实例和动作序号。崩溃后不还原运行中的 V2 对局。Room 在租约消失并经过 `ROOM_ORPHAN_GRACE` 后复核房间、记录和心跳，原子删除元数据并按现有规则恢复房间。
- 结算先比较 Redis 原记录、租约与房间绑定，再写入无过期时间的 pending 记录，沿用同一完成 ID 重试。Gateway 确认后按原值删除。两种模式启动时都重放 pending，无法恢复的内存操作不会写入完成事件。保持单 Game 实例部署，心跳只用于故障判定，不提供分片路由。
- `GAME_STATE_MODE=checkpoint` 要求提供 `GAME_REDIS_ADDR`，沿用 V1 完整存档和回滚。切换模式后已存在的 V1 局仍按 V1 恢复并保存。升级先更新 Room，待旧 Game 排空再启动新版本。
- SIGTERM 或 SIGINT 后拒绝新局，保持既有对局和确认通道，直至全部清理或达到 `GAME_DRAIN_TIMEOUT`（默认 `GAME_MATCH_DURATION` 加 15 秒）。超时退出时未完成的内存局按异常失联处理。Compose 的 `GAME_STOP_GRACE_PERIOD` 默认 22 分钟，调整时为排空后关闭连接和循环另留至少 20 秒。排空期间需保持网关、Room 和 Redis 可用。

在 game 目录运行 `go test -race -count=1 ./...`，以及 `go test -run '^$' -bench BenchmarkMemoryMatches -benchmem ./test/integration`。基准统计各并发工作线程独立对局的移动和快照分配，不包含网络耗时。Redis 命令计数和 32 局四人并发覆盖见 test/integration/memory_test.go。

## 阶段 3B 资源、招募与视野

### 数值与时间

- `GAME_INITIAL_FOOD` 默认 150，`GAME_RECRUITMENT_INTERVAL` 默认 30s，最小 1ms，`GAME_RECRUITMENT_AMOUNT` 默认 1。初始粮食和每次发放量可设为非负 int64。新局按开局配置初始化，V1 恢复沿用存档中的规则。
- `economy.Inventory` 按 ID 1 至 7 存储 Food、OriginOre、CrystalOre、Tier1Core、Tier2Core、Tier3Core、ManaStone。除粮食外初始均为零。Get 查询单项，Add、Spend、AddBatch、SpendBatch 接受正整数，CanAfford 模拟整批扣款。Apply 用带符号的变化量顺序试算，任一中间值越界则整批不生效。Scale(value,n,d) 计算非负整数比例，分母为正，半数向上取整，不收交易费。
- `match.Wallet(user)` 返回库存和独立招募点账户副本。余额等于累计获得减累计花费。可信玩法通过 ApplyResources 修改库存。balance、total_earned、total_spent 只统计自由点，开局自由点 2。dedicated 包含 military、production、exploration 各 1 点，优先扣对应职业点数，之后扣自由点。未用点数不占人口，不耗粮。周期只增加自由点，首次加入补发自开局以来完整周期的点数。玩家各有一个 Scheduler 循环任务，同一时刻先结算到期点数，再处理招募和周期调整。重复加入、重连不会重置账户。
- SetRecruitmentInterval 按已完成比例改变周期，SetRecruitmentAmount 改变后续发放量。PauseRecruitment、ResumeRecruitment 保留进度，暂停期间仍可花存点，GetRecruitmentProgress 读取 0 至 1 的进度。淘汰或结束时停止该玩家发放。保留任务前缀 `game/recruitment/` 与 `game/visibility/`，通用任务编辑不操作这些任务。

### 招募动作

`PlayerAction.action_type` 使用 `recruit`，payload 为至多 256 字节的 JSON。例如下面的动作花费 4 点，从玩家已锁定的生产二费槽位创建两个独立角色。

```json
{"template_id":"production-2","quantity":2}
```

优先用 template_id 选择已锁定的普通角色。旧客户端仅在职业与费用唯一对应一个模板时兼容。职业可选 military、production 或 exploration，费用为 1 至 5，数量为 1 至 100。单批限额用于控制一次请求的工作量。模板、基础能力和被动均由服务端读取。批次一次提交并重算人口与能力，相同被动沿用 GlobalPassives 去重规则。招募和移动共用连续动作序号。成功后公共版本随序号递增，公共 gameStateUpdate 仍仅含原位置快照及元数据。失败不扣点、不消耗序号、不新增角色。无客户端解雇动作。

### 权限与消息

- `visibility.Mask` 以 uint64 低 18 位依次表示上述 7 项库存、招募点、军事/生产/探索人口、军事/生产/探索能力、预设、角色、科技预留和基地生命值（旧位号保留，6C 起仅本人可见）。ResolvePermissions 解析已注册玩家间的权限，CanView 判断所需的全部位。自己全量，其他人默认空。
- Grant 的身份由查看者、目标、来源类型和来源 ID 确定。同一身份再次授予会替换字段和期限，不同来源取并集。来源支持 Hero、Character、Tech、Exploration、Diplomacy、Event、System。Revoke 移除单项授权，RevokeBySource 移除该查看者同一来源对各目标的授权。角色来源 ID 使用完整角色 ID，移除角色同步撤销。玩家淘汰清除双向授权。Expires 为零表示整局，否则在绝对时刻失效。读取时检查有效期，调度器负责回收。
- Game 在成功加入或重连响应之后通过单收件人 Broadcast 发出 privateStateUpdate（自己）与 playerViewUpdate（其他目标）。Gateway 按客户端 `private_updates` 选择是否转发。每条都是完整替换，按实例、viewer_id、target_id 识别，revision 独立于公共版本。未授权字段省略，已知零值保留，最后一项权限消失时发送空对象。异步发送合并待处理变化，跳过内容相同的视图，重连强制全量重发。
- resources 按资源名使用小写蛇形键，population 和 power 按职业分组，power 为千分单位的生效能力。自己可见 recruitment 中的 balance、total_earned、total_spent、amount、interval_ms、paused、next_at_unix_ms，暂停或停止时下次时间为零。其他人获授权时仅见 balance。characters 中 id 是所属玩家的角色 ID 数字后缀字符串，另有 template_id、status 和 modifier。preset 保存已锁定的模板，technology 暂为空数组，base_hp 为基地生命值。

例如，只获授权查看对手源矿的玩家会收到如下替换视图。

```json
{"revision":7,"viewer_id":"a","target_id":"b","view":{"resources":{"origin_ore":0}}}
```

### 持久化和回归

V1 增加 Private，保存规则、钱包、授权和私有版本，周期进度和授权到期任务沿用 Tasks。旧 V1 缺少 Private 时按已有玩家及开局时间补建，缺少开局时间时从恢复时起算。恢复检查账户恒等式、任务归属和到期时间。检查点写入失败会回滚任务、账户、角色、授权和版本。V2 仍仅写入原有对局元数据，局内变更不访问 Redis。

在 game 目录运行 `go test -race -count=1 ./...`。单独复验招募、授权、调度事务及 gRPC 路由可运行 `go test -race -count=5 -run '^TestPhase3B' ./...`。

## 阶段 4A 世界地图和对局时长

- Game 在创建实例时使用独立随机种子，通过 maptheme.Pick 等概率抽取冰河旅梦、汉斯沙漠、喧闹丛林、稻中水乡、极境孤岛、烬火山脉、沉星海渊、暮光王庭、幽邃迷窟、云上天境、永寂陵园或幻彩菌林。AllowsHero 预留主题限制，当前允许所有有效主角。玩家在首次加入前可查询 mapPreview，JoinWithLoadout 首次成功时绑定出生位。移动测试坐标与基地绝对坐标分开。
- world.DefaultConfig 定义 21×21 方格，四方向相邻。四个基地分区随机放置，曼哈顿距离至少 8，保证陆路连通。新图不生成山丘。每座基地保底相邻浆果、附近淡水和两座源矿（出生区、扩张区各一座）。四个交界区各有一座源矿和一座晶矿，中央 7×7 有四座源矿和两座晶矿。默认地图共 60 个资源地块。
- 地形、建筑、作物、矿藏和工作者分别记录。地图层的 Assign 仅接收空闲生产角色。取水绑定后 Recall 和转岗都会失败。玩家实际派遣、取水点发现、名册更新、饥荒和生产结算在后续阶段接入。
- traversal.Permissions 按玩家和授权来源维护渡河能力。水域可以作为搜索终点，只有具备渡河能力的玩家可以从水域向外扩展。撤销最后一个来源后立即失去通行能力。Reachable 仅供服务端使用，个人迷雾规则见阶段 4B。
- V1 的 World 保存生成版本、种子、配置及出生位映射。旧存档缺少 World 时按玩家 ID 排序分配位置，下一次写入时保存。地图变化单独存入 Maps。V2 不写地图。无限时对局的 DeadlineMS 为零，空队列等待唤醒，招募任务照常执行。Room 仍按进程租约检查内存局。
- 可运行 `go test -race -run 'Test(Phase4A|Unlimited|World)' ./...`，以及仓库根目录的 `python3 test/e2e/match_e2e.py --recruitment`，验证地图生成、授权、恢复、双人预览和无限时招募。

## 阶段 4B 战争迷雾与私人地图

- 每个玩家独立保存已知和已侦查两个位集。未记录的格子为 Unknown。Discovered 仅能读取首次发现时的 TileView，重复获得情报不会刷新余额。Scouted 可使用且读取当前值。只有已侦查且允许通行的格子能作为四方向探索起点。
- Fog.Frontier 按需从全部已侦查格重建临时位集，调用时持有对局写锁。单格判定 CanScout 最多检查四邻。水源可侦查、可使用。SetRiverCrossing 以玩家和来源为单位授予或撤销通行权限，不修改已知地图。路径中断不触发降级。失去渡河权限后仍可从已侦查的对岸陆地向外拓展。
- DiscoverTile、DiscoverRegion、ScoutTile、ConcealRegion 都是服务端接口，参数使用世界坐标。ConcealRegion 只清除直接覆盖的格子，保护本方基地。SetMineRemaining 只允许扣减矿量，扣减时只向实际侦查者更新余量，耗尽时清除历史矿区情报。探索计时见阶段 4C，生产人员状态在后续接入。
- 玩家入局时创建以基地为原点的视图。地图推送与私人属性共用订阅和分片传输，单独记录地图版本。快照只含可见格子，增量相对上次推送计算。隐藏操作只发送需删除的相对坐标。客户端协议见 README_ch.md。
- Checkpoint 的 Maps 保存认知位集、发现记录、玩家版本、渡河授权及矿量变化。恢复时校验归属、尺寸、越界位、历史记录和出生位，允许存在与基地不连通的已侦查地块。旧存档没有 Maps 时从基地和相邻作物开始。内存模式没有新增地图 Redis 操作。
- 在 game 和 gateway 目录运行 `go test -race -count=1 ./...`，用 `-run Phase4B` 筛选专项测试。仓库根目录的 `python3 test/e2e/match_e2e.py --recruitment` 同时验证两名玩家的地图隔离、相对坐标和重新连接。

## 阶段 4C 探索计时与自动探索

- 每个活跃玩家首次加入时注册一个保留任务 `game/exploration/<user>`。探索人口 P 大于零时，单格周期为 20 秒除以 (P + 1) 再除以综合倍率。探索点数不参与计时。AddExplorationModifier 按来源设置百分比，同一来源覆盖，不同来源叠乘。RemoveExplorationModifier 撤销指定来源。按整数比例运算，最后截断至纳秒。
- 默认随机模式从全部合法边界格中等概率选一个，已发现和未知格同权。手动模式只处理一格。定向探索按相对坐标与终点的曼哈顿距离选择最近候选，同距随机，允许指定地图以外的方向。目标失效时重新选取，禁止通过操作直接修改迷雾。停止渡河权限不会撤销以前侦查过的对岸地块。
- 切换模式和目标保持原截止时间。人口或倍率变化调用 Scheduler.UpdateInterval，保留完成比例。没有探索人口或候选格时冻结剩余时间，恢复时不补发停顿期间的探索次数。断线期间继续，淘汰时取消。计时到期和操作同时发生时先完成原目标。迟到的唤醒按原截止时间逐格处理。
- Checkpoint 的 Private.Exploration 保存当前目标、定向终点、倍率和随机数状态，Tasks 保留截止时间和暂停进度。地图、序号、角色及探索任务同步提交，失败一起回滚。旧存档的活跃玩家在恢复时初始化随机探索。内存模式不新增局内 Redis 操作。
- Game 和 Gateway 复用私有订阅。explorationUpdate 使用独立去重记录，仅状态改变、首次加入和重连时推送。可用 GetExplorationProgress、GetExplorationInterval 和 GetExplorationEfficiency 查询。阶段 4D 保留 famine 来源，供饥荒状态统一管理。
- 在 game 目录运行 `go test -race -count=10 -run Phase4C ./...`。在 gateway 目录运行 `go test -race -run TestRecruitmentStream ./test/integration_test`。仓库根目录的 `python3 test/e2e/match_e2e.py --recruitment` 验证两名玩家的订阅和实际手动探索。

## 阶段 4D 水源与饥荒

- 地图按 world.Config.SeaPercent 生成海水，默认值为 50。每个出生点的一处可达淡水不参与抽取。旧配置的零值保留原地图水域。水质与渡河权限相互独立。
- 首次实际侦查到的淡水锁定为个人取水点。已发现的情报和海水均不触发。旧存档缺少侦查顺序，按行优先选取当前已侦查的第一处淡水。
- assignWater 复用操作序号，只接收角色本地编号。玩家主动绑定一名空闲生产人员，不能撤回、移除或改派。同一淡水可供不同玩家各自绑定。基地到水源的路径中断不影响供水。
- 从创建对局起 180 秒内必须开始取水。正常供水后，原格被迷雾直接覆盖会使人员被困，重新开始 180 秒倒计时。重复覆盖、重新登录或他人侦查均不重置计时。本人重新侦查原格后自动复工。被困者仍计入人口，周期性粮耗由后续生产系统结算。
- game/water/<user> 为一次性任务。同一时间的生产、粮耗和招募点顺序见 5B。缺水和粮食债务分别记录。任一原因存在时暂停招募点增长、探索速度减半，保留原周期进度和已有点数。Permissions 为后续战斗系统提供进攻、防守、争夺权限。
- Private.Life 与任务、角色、迷雾在同一检查点提交。恢复时重建取水绑定。内存模式无需新增 Redis 读写。订阅者在加入、重连和状态变化时收到个人 survivalUpdate。外部授权 WaterStatus 和 Famine 只允许查看状态及原因，不含位置、人员编号或截止时间。
- 在 game 目录运行 `go test -race -run Phase4D ./...`。在 gateway 目录运行 `go test -race -run 'Phase4D|RecruitmentStream' ./test/integration_test`。在仓库根目录运行 `python3 test/e2e/match_e2e.py --recruitment` 验证跨服务私发及重连。

## 阶段 4E 隐藏奖励与迷雾重置

- 首名玩家加入时启用全局一次性任务 `game/resource`。以对局创建时间计算，晚加入按原时间线补算。旧存档缺少创建时间时以恢复时间为起点。空房间无需周期唤醒。每局只保留下一次生成任务。
- 第 3、6、9、12 分钟各生成一枚一级核心，范围 4×4。第 15、18 分钟各生成一枚二级核心，范围 5×5。第 20 分钟生成一枚三级核心，范围 6×6。第 25 分钟起每隔五分钟生成一枚魔石，范围 7×7。
- Select 从全部基地做一次陆路搜索，用前缀和筛选完整区域。避开所有基地，允许重叠。区域内等概率选取陆路可达的空白平原或山丘。排除水域、建筑、作物、矿区、人员和未领取奖励。找不到合法位置时每隔十秒重试，保留原事件序号。生成位置仅在服务端存储。
- ResetRegion 只清除已知空白平原，已知山丘、淡水、海水、建筑、作物、矿区和人员所在格转为已发现。已发现格保留上次情报，未知保持未知。区域外原有已侦查格即使断路仍可拓展。保留探索进度，失效目标重新选择，定向模式保留目的地。
- AssignProducer 与 RecallProducer 为服务端生产岗位接口。迷雾直接覆盖岗位会困住人员，仍计入人口。本人重新侦查后恢复工作。取水岗位沿用 4D 永久绑定及断水计时。实际生产见 5A，周期粮耗由 5B 处理。
- 同一时刻先结算到期的探索和招募点，再处理区域重置及缺水。第一个实际侦查者自动获得一份整数奖励，同刻完成者按对局种子、地块和事件进度抽取一人。未领取奖励永久保留。情报发现不触发领取。
- Private.Events 及调度任务与库存、岗位、个人地图一起保存和回滚。开启私有订阅的领取者收到 resourceClaimed。不会广播生成事件、位置、区域或领取者。重连以库存为准，不重放通知。
- 在 game 目录运行 `go test -race -count=8 -run Phase4E ./...`，在 gateway 目录运行 `go test -race -run Phase4E ./test/integration_test`。仓库根目录的 `python3 test/e2e/match_e2e.py --resource-events` 用两个客户端观察首个三分钟节点。

## 阶段 5A 资源生产

- 每个玩家首次派工时启动一个 `game/production/<user>` 循环任务，默认每 10 秒结算。最后一人撤回后，完成本轮结算即取消空闲任务。招募点、探索和取水不会创建额外生产任务。
- 作物无限生产，普通浆果丛 20 格、麦田 16 格、奇异果 2 格，默认每格每周期分别产 15、30、60 粮食。源矿每周期 3 单位，晶矿每周期 2 单位。新地图两种矿初始储量均为 30，存档沿用原生成配置和已扣减的数量。
- 每名角色的默认生产效率为 100%，独立于费用和生产点数。SetProductionEfficiency 调整个人效率，SetProductionTileMultiplier 调整该玩家在指定格的倍率，AddProductionModifier 和 RemoveProductionModifier 按来源管理玩家倍率。以整数百分比传入，100 表示无变化。SetProductionRates 设置基础产量。SetProductionInterval 调整生产周期并保留完成比例。
- AssignProducer、RecallProducer、TransferProducer 仅供可信服务端调用。单格全局限一人。作物和两类矿都按地块判断整周期连续工作。中途派工、撤回再派、调离或被困均取消当期产量。ReplaceProducer 允许空闲角色接替，SwapProducers 允许同玩家的两格直接互换，按各人工作时间加权。未记录连续性的旧存档跳过当前未完成周期，保留原截止时间。调岗失败时保留旧岗位和进度。取水不产出库存资源。
- 周期结束按玩家、资源类型合并四舍五入，按最大小数余数分配到各格，同余数按行优先。同一矿区由不同玩家先后接手时，按到期顺序扣减。每格最多发放剩余储量，超出部分不转给其他矿区。
- 耗尽后释放当前工作人员并恢复空白平原，清除所有未结算的该矿工作记录。已侦查者保留该格，已发现者丢失历史情报，未发现者无变化。地块可再次用于隐藏核心或魔石。服务端仅保留恢复地图所需的差量记录。
- 检查点包含个人周期、倍率、工作进度及原截止时间。内存模式无需生产相关的 Redis 读写。可在 game 目录运行 `go test -race -count=10 -run Phase5A ./...`。

## 阶段 5B 人口粮耗和粮食债务

- 首次正式加入对局时，每位玩家注册一个独立的 `game/provisions/<user>` 循环任务。默认每 10 秒每人消耗 10 粮食。统计军事、生产、探索三类实际人口，包括空闲、工作、取水和被困人员。英雄、角色费用、能力点数和未用招募点均不参与计算。重连不重置粮耗，淘汰时停止。
- 人口、单人倍率、来源倍率和周期变化前，按原设置累计已过时间占周期的比例，结算时统一四舍五入。SetBaseFoodConsumption 调整基础值，SetCharacterConsumption 设置个人百分比，AddConsumptionModifier 和 RemoveConsumptionModifier 管理独立倍率。100 表示维持原值。SetConsumptionInterval、GetConsumptionInterval、GetConsumptionProgress 分别修改周期、读取周期和查询进度。
- 同一时刻先完成探索，再生产、扣粮并判断是否欠粮，然后处理招募点、迷雾事件和断水期限。同一玩家的生产与扣粮在一次事务中完成。缺粮发生时，恰好同刻到期的招募点不发放。先前已有的招募点仍可使用。
- 库存不足部分计入 Wallet.FoodDebt，后续周期继续扣粮，不计息。所有粮食收入先还债，只有余额进库存。库存和债务均为非负整数，不能同时为正。还清时立即解除缺粮，库存为零本身不触发饥荒。债务与缺水独立，任一仍存在时继续饥荒。缺水解除需要恢复实际供水，沿用 180 秒宽限期。服务端仅判断正常或饥荒。
- 私有视图提供 food_debt、food_consumption、food_production。后两项为当前配置和岗位的完整周期量及周期毫秒数。查看其他玩家数据分别需要 FoodDebt、FoodConsumption、FoodProduction 授权，不附带库存或岗位明细。
- 检查点保存个人粮耗周期、分段累计值、倍率、截止时间和债务。没有粮耗数据的旧存档从恢复时起计费，不追收历史债务。内存模式无需新增局内 Redis 请求。
- 在 game 目录运行 `go test -race -count=10 -run Phase5B ./...`。根目录运行 `python3 test/e2e/match_e2e.py --food-debt` 检查双人对局中的连续扣粮、债务、隐私和招募暂停。

## 阶段 5C 生产操作和私有同步

- 五种动作的 JSON 见根目录 README。Game 根据认证身份转换本地编号和相对坐标。在实例锁内统一处理岗位、生产进度、玩家序号、地图版本和持久化。失败时恢复事务开始前的状态。
- 只有已侦查地块发送 occupied 标志。换人不改变占用标志。降级为已发现时丢弃实时占用信息。其他玩家的产矿量、岗位和效率分别由 OreProduction、WorkerAssignments、WorkerEfficiency 控制。岗位坐标仅限查看者已侦查的区域，单独授权效率只给出百分比。
- productionUpdate 仅发给订阅者本人。以截止时间和工作状态去重，重连重新发送，倒计时由客户端计算。food_production 和 ore_production 表示按当前配置持续工作完整周期的量，矿产受剩余储量限制。workers 中的 eligible 表示地块当期仍符合连续生产条件。
- 在 game 目录运行 `go test -race -run Phase5C ./...`。单测和集成测试覆盖非法参数、同格竞争、事务失败、授权撤销、重连、内存模式 100 次操作零新增 Redis 命令和虚拟时钟一小时结算。

### 本机负载抽测

在 Unix 系统的 game 目录运行 `DUVERGE_LOAD=1 go test -v -count=1 -run TestPhase5CLoad ./test/integration/instance`。每局四人，每人连续派工和撤回共 20 次。以下为一次运行结果。计时覆盖 Game 进程内动作调用，后台异步生成视图，未等待全部消息送达。未包含网络、Redis、周期调度循环和客户端渲染。

| 局数 | 每人人口 | 操作数 | P95 毫秒 | P99 毫秒 | 结束时进程堆 MiB |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 32 | 3 | 2560 | 4.79 | 9.95 | 4.7 |
| 100 | 3 | 8000 | 2.63 | 35.86 | 17.2 |
| 500 | 3 | 40000 | 1.08 | 129.45 | 96.5 |
| 4 | 100 | 320 | 1.72 | 2.36 | 4.6 |
| 4 | 500 | 320 | 2.30 | 2.90 | 5.7 |

500 局突发请求的 P99 明显上升。此场景另测 2000 个顺序重连请求，处理及排队约 36 毫秒。大人口场景每次操作分配量从 100 人约 65 KB 增至 500 人约 263 KB。线上容量仍需用持续的网络负载验证。

## 阶段 6A 双人战斗与军事消耗

- 可信规则调用 `StartBattle(kind, a, b, window)` 开启争夺（contest）或攻城（siege）。a 为发起方，b 为应战方。window 为零时采用 15 秒。每场战斗只注册一个 Battle 类型的一次性任务。战斗编号在局内单调递增。
- 派兵名单就是独占锁。每次派兵完整替换本方选择，空列表清空选择，确认后冻结。放弃会撤回本方军事角色并确认零投入。双方确认时立即结算，截止时按当时的名单结算，截止瞬间的操作不再接受。战中招募照常使用共享序号，新兵可加入未确认的战斗。
- 战斗力取结算时名单内角色的有效军事点数，1000 对应 1 点。胜方、败方和平局双方均永久消耗全部投入角色，未投入者保留，不退招募点。结算前按原人口计入已过时间的粮耗。角色死亡同步清理粮耗修正和来自该角色的可见性授权。
- 同一时刻先处理粮食与水源，再处理战斗。进入饥荒清除全部在战名单，保留已经确认的状态。饥荒玩家无法发起战斗或派兵，仍可被攻击。解除饥荒不会自动恢复派兵。可信规则可用 CancelBattle 在截止前取消窗口，无人员伤亡。
- 玩家通过 privateStateUpdate 读取自己的 battles 和 battle_results。其他玩家即使有角色查看权限也无法读取派兵名单和确认状态。双方名单、任务、截止时间、战斗编号以及最近 32 场战果随对局检查点保存，内存模式沿用原有策略。恢复时检查名单、锁冲突及任务一致性。BattleResult 供服务端查询双方结果，胜者为空表示平局。
- 本阶段不触发地块转移、保护期、基地扣血、掠夺、淘汰和外交接触。6B 和 6C 将负责从具体玩法开启战斗并消费战果。
- 在 game 目录运行 `go test -race -count=4 -run 'Phase6A|Battle' ./...`，覆盖超时、并发确认、战中招募、同时多场战斗、隐私、饥荒、检查点恢复和冲突回滚。

## 阶段 6B 作物和矿区争夺

- 控制状态包括 unclaimed、controlled、contested、protected。地块版本从 1 开始。岗位换人与双岗交换保持占用关系。仅已侦查的作物和矿区显示实时控制状态、版本、本人控制标记和保护截止时间，历史地块不保存这些数据。
- 已知占用需通过 contestResource 主动挑战，双方都需有生产人员。两个 assignProduction 请求携带相同的空闲版本，且第二名玩家在第一次派工时已侦查该地块，服务器才会在时间窗口内自动发起争夺。以服务器处理时间为准，默认 500 毫秒，SetCollisionWindow 可调整。旧客户端省略版本仍可向空地派工。版本和窗口用于判断并发，无法证明玩家的实际点击时刻。
- 一格一场，严格双人。争夺双方的生产人员锁定到结算或取消，继续计入人口粮耗。生产私有视图显示 contested。战斗私有视图提供本人相对坐标。按 6A 的决策窗口派兵，双方确认立即结算。放弃按零兵确认，双方零兵或战力相等时地块立即无主。迷雾重置取消争夺且不消耗士兵，原工人被覆盖时受困，挑战方工人解除锁定。
- 开战立即使该格当前周期失效，争夺期间跨过的生产周期均不产出。胜者自动工作，中途恢复仍需等一个完整周期。其他地块和玩家周期独立。获胜瞬间开始保护，截止时间为获胜方当时生产任务的下一次到期时刻加固定 60 秒。没有生产任务时在获胜时开启首个周期并保护 60 秒。后续调速、撤回不修改截止时间。每局共用一个最近到期的保护任务。空岗保护到期后恢复无主，矿区耗尽时清除控制记录。
- 检查点恢复时核对控制记录、双人战斗、生产人员、地图状态和到期任务。内存模式无需新增 Redis 命令。可运行 `go test -race -count=8 -run 'Phase6B|Contest' ./...`。根目录的 `python3 test/e2e/match_e2e.py --production` 验证 Gateway 转发带版本的派工及重连。

## 阶段 6C 基地攻防与掠夺

- 沿用 Gateway 的 playerAction，attackBase 只接受相对坐标 x、y。Game 解析真实身份、目标和视野。要求发起者有可用军事角色且没有饥荒。发起攻城不自动派兵。同一基地只允许一场防守，允许双方用不同角色互攻。攻城沿用双人决策窗口、共享序号及全投入消耗。
- 普通基地初始生命和上限均为 10，额外防御为 0。SetBaseStats 供后续科技设置上限和额外防御（千分单位），增加上限不自动回血。RepairBase 仅能修复未被摧毁的基地。两个接口只供可信服务端调用。
- 进攻有效战力减去额外防御与防守投入，正差按 1000 换算为整点，实际伤害最多扣至零。库存按结算时余额计算，粮食、源矿、晶矿分别按每点 10% 向下取整，上限 50%。基地被摧毁时改为转移全部七类库存，不额外重复扣取。人口、科技、招募点、地图和债务不转移。
- 存活基地从实际结算时刻起保护 60 秒，零伤害同样生效。攻击者身份和战果只发给参与者。已侦查玩家可见受攻、保护、保护截止和摧毁状态。基地免疫隐藏和区域迷雾，邻格仍按原规则处理。仅发现的基地没有实时状态。BaseHP 对外禁用，旧授权和 All 均不能读取他人血量。
- 基地归零时将防守者转为 Eliminated，禁止继续操作，撤销其他战斗、岗位、个人定时任务和授权。先完成的致命结算会取消该玩家未结算的反攻。保留重连查看结果的能力。最后一人胜利和对局完成通知由 6D 接入。
- 在 game 目录运行 `go test -race -count=12 -run 'Phase6C|Siege|Phase6A' ./...`。攻城和保护任务使用原有检查点。用例覆盖并发、跨周期结算、掠夺、基地归零、状态恢复、回滚、迷雾免疫和私人同步。Docker 的 --production 覆盖 Gateway 拒绝攻击本方基地、玩家私有血量及重连。

### 6D-1 对局与接触
房主建房时指定 game_mode 为 solo 或 duo，默认 solo。双打按房间确认的队伍分组。Room 锁定名单，Gateway 只转发。Game 在连接前分配基地和时钟，重连不会重新分组。
队友任一方实际侦查到对方基地，或在本人已侦查范围内看到对方在工作的资源点，即双向建立联系。map_shared 生效后，共享视野以 shared 标记并换算到本人的相对坐标。使用、扩展和拾取仍需亲自侦查。队友不能交战，私人经济和血量独立。

### 6D-2 淘汰与观战
基地摧毁后清除角色、取水、生产、争夺、资源和招募余额。私人状态同步 eliminations（含淘汰者、攻击者和时间）与 alive_count。
通过 Gateway 开启 private_updates，沿用 playerAction 与连续 sequence。淘汰后发送 spectate，payload 为 {"target_id":"玩家ID"}。solo 可切换任一存活玩家，duo 仅限存活队友，无需先接触。spectatorUpdate 的 viewer_id 始终为实际收件人，watching_id 标识视角，view、map、production、survival、exploration 均使用被观看者本人的权限和坐标。stopSpectating 传 {}，退出或目标淘汰后 watching_id 为空，客户端清除旧快照。重连恢复当前选择。

### 6D-3 正式结算
solo 或 duo 不设置对局倒计时。只有基地摧毁使存活阵营减少到一个时，Game 冻结比赛并写入待确认的结果。单打以淘汰倒序排名，双打按队伍排名，先淘汰的队员共享队伍名次。结算时通过各 Gateway 向已加入的会话发送 gameSettlement，随后沿用 Room 的确认与重试流程。重试复用 completion_id。断线期间不保证收到终局通知，当前不保存个人历史战绩。
players 和 gameSettlement 的 TargetUserIds 均按开局名单排列，人数与实际参赛人数一致，不包含空位。每人包含 rank、team_id、招募人数、军事损耗、侦查格次、生产、拾取次数、饥荒毫秒数、攻守次数、摧毁基地数、争夺次数与胜场、掠夺资源。production 与 loot 数组均按粮食、源矿、晶矿、一级核心、二级核心、三级核心、魔石排列。结果不包含基地血量。
使用 python3 test/e2e/match_e2e.py --duo 验证四个真实会话逆序入局、队伍归属、接触前的地图权限及存活时禁止观战。

### 6E 房间与匹配

Gateway 的 /room/user 接收 createRoom。room_type 默认 custom，game_mode 默认 solo，双打可传 team_id（1 或 2）。所有玩家在 /room/userPreparation 通过 setPreparation 准备后，由房主在 /room/room 发送 startGame。

| room_type | 单打 | 双打 |
| --- | --- | --- |
| custom | 2–4 人直接开局 | 两队各 2 人直接开局 |
| match | 1–3 人搜索 | 1–3 人搜索，三人按选队组成 2+1 |
| ranked | 1–2 人搜索 | 1–2 人搜索 |
| league | 1 人搜索 | 房主邀请 1 名队友，组满后搜索 |

匹配、排位、联赛按类型和模式单独搜索，凑齐四人开局。排位暂未计算段位分。房内队号代表该小队的分组意愿，合并时可整体对调队号，保留原本的同队和对手关系。结算或开局回滚时还原原房间、队号与房主，移除已断线成员并清空准备状态。

/room/room 的请求均带 roomId。以下为 type 和附加字段。

- setMode 使用 game_mode。仅等待时房主可切换，切换清空准备、申请和邀请，人数超过新容量时拒绝。
- joinRoom 可带 team_id，省略时优先加入人数较少的队。chooseTeam 使用 team_id，换队清除自己的准备状态。
- requestSwap 以 target_id 指定对方。acceptSwap 或 declineSwap 传申请人的 target_id。接受后双方重新准备。
- inviteTeammate 或 revokeInvite 以 target_id 指定联赛队友。被邀请人查询房间后用 joinRoom 入队，邀请只保留一个有效名额。
- startGame 返回 searching=true 表示已入队。等待时通过原房号查询 getRoomInfo。匹配成功后使用 active_room_id 和 game_instance_id 进行 TCP 加入。搜索期间房主可用 cancelSearch 取消，队员断线也会取消排队。
- getRoomInfo 返回 room_type、game_mode、maximum_size、user_ids、host_id、teams、prepared、status 等。swaps 按申请人映射到目标，invites 仅成员和对应受邀者可查询。

联调命令为 python3 test/e2e/match_e2e.py --duo 和 python3 test/e2e/match_e2e.py --queue match。将 match 替换为 ranked 或 league 可验证其他队列。

### 7A-1 科技等级和升级费用

每位玩家独立从 Lv.0 起步，按顺序即时升级，最高 Lv.4。科技不占用人口或招募点。源矿和晶矿沿用现有的 origin_ore、crystal_ore 标识。

| 目标等级 | 源矿 | 晶矿 | 额外材料 |
| --- | ---: | ---: | --- |
| 1 | 30 | 0 | 无 |
| 2 | 30 | 15 | 一级核心或魔石 ×1 |
| 3 | 60 | 30 | 二级核心或魔石 ×1 |
| 4 | 60 | 30 | 三级核心或魔石 ×1 |

升级时玩家明确指定核心或魔石。库存不足时拒绝请求，不自动换料。扣费、等级、升级记录和操作序号同时提交，失败后原序号可重试。

### 7A-2 佐合物、普通等级效果和异变接口

每级可在升级时加入一个佐合物，跳过后不能补充。GrantCatalyst 供受信任的角色、地形、人口或其他系统发放物品实例并登记来源。每名玩家的实例 ID 只能使用一次。来源和效果由服务器判定，升级成功才消耗佐合物。特殊科技绑定该次升级，普通等级效果可独立配置。

RegisterTechnology 接受 LevelProvider、CatalystProvider 与 MutationProvider。接口仅解析效果标识，不执行外部写入。当前未注册具体效果、物品产出或随机异变。达到 Lv.4 后可主动请求异变，每次成功消耗一颗魔石，允许使用之前积攒的魔石。替代核心不会触发异变。未注册或校验失败时不消耗材料。

### 7A-3 科技操作与视野

沿用 Gateway 的 TCP playerAction 和连续 sequence，玩家身份来自当前已认证会话。action_type 与 payload 示例如下。

| action_type | payload | 条件 |
| --- | --- | --- |
| upgradeTechnology | `{"level":1}` | 只需源矿 |
| upgradeTechnology | `{"level":2,"material":"tier1_core"}` | 可将材料改为 mana_stone |
| upgradeTechnology | `{"level":3,"material":"tier2_core","catalyst_id":"item-17"}` | 佐合物可省略，使用时必须已持有且存在对应处理器 |
| upgradeTechnology | `{"level":4,"material":"mana_stone"}` | 也可指定 tier3_core |
| useManaStone | `{}` | 仅 Lv.4，当前未注册异变处理器，请求会被拒绝 |

开启 private_updates 后，privateStateUpdate.view.technology 包含等级 level、升级记录 history，以及存在时的佐合物 catalysts 和异变记录 mutations。合规观战者通过 spectatorUpdate 获得相同视角。单独的 Technology 查看授权只提供等级，队友地图共享不会授予该权限。

checkpoint 模式恢复科技记录并校验玩家、等级、材料、佐合物和异变记录。旧存档无此字段时从 Lv.0 开始。默认 memory 模式延续局内内存策略，支持断线重连，不为科技增加周期性 Redis 读写。

### 7B-1 玩家首次接触
HasContact 表示本局内的双向接触，IsTeammate 表示双打固定队伍。两者独立。实际侦查基地、看到正在工作的作物或矿点、在已侦查区域开始生产、资源争夺均可建立首次接触。EstablishContact 为受信任的特殊能力预留。仅发现地块和队友共享地图不会传递接触关系。首次接触保留发现者、对方、原因、位置和时间，迷雾、撤工或战斗不会清除。没有额外外交状态。

### 7B-2 交互权限
存活且已接触的双方可私聊、定向交易，正在交战也不改变接触关系。队友始终禁止互攻和资源争夺。淘汰保留历史并关闭交互权限。CanTrade、TradeRecipients 和 CanTradeWithRule 为 7C 提供校验，TradeException 只允许受信任规则为特定交易豁免接触，不能开放聊天或越过存活校验。转账规则见 7C。

局内沿用 TCP chat 的 private 消息，data 使用 to、type、content。Gateway 检查登录会话与当前对局，Game 校验双方身份与接触后仅向接收方的 Gateway 投递。聊天不消耗玩法操作序号。进行中关闭房间广播以避免绕过接触，等待房间仍可群聊。

### 7B-3 双向通知与恢复
启用 private_updates 的连接在建立接触和重连后收到 contactUpdate。viewer_id、revision 和 contacts 构成本人的累计快照。以 user_id 去重，首次连接或重连可直接用快照初始化列表。每条记录包含 cause、discovered_by_me、teammate、at_unix_ms 和相对本人基地的 x、y，坐标可以为零。双方获知接触点，不会因此获得额外地块或资源视野。本人 privateStateUpdate 的 view 中有接触时同步 contacts，符合条件的观战者按照被观战者视角读取。

checkpoint 恢复会检查成员、重复关系、位置和原因。旧版双打已共享视野的队友转换为 legacy 记录，省略时间和坐标，双方 discovered_by_me 均为 false，发现者未知。默认内存模式无需新增 Redis 写入。

### 7C-0 经济事件队列
使用统一入队顺序协调每人的等待顺序。运行中的事件不被抢占，等待中的拍卖先于定向交易，同类按入队顺序处理。所有参与者都轮到该事件后才开始计时。互不涉及的玩家可以并行交易。军事实例不进入该队列。

### 7C-1 军事并行
基地攻防和资源争夺默认各自计时 15 秒。每个基地、每个资源点同时最多一场，玩家可参加多场。角色选择互斥，双方确认立即结算，淘汰清理其他战斗。

### 7C-2 定向交易
每对有方向的已接触玩家最多一笔待处理交易。发起时从可用余额扣出托管物品，接受时才检查并扣除接收方的支付物品。允许赠送。执行窗口 10 秒，超时、拒绝、撤销、掠夺及淘汰按规则退还托管，入账粮食先偿债。事务与序号、队列及定时任务一起回滚。

### 7C-3 饥荒拍卖
仅饥荒玩家可发起，每人一场，所有存活玩家参与排队，无需接触。拍品不含粮食。首价最低 1 粮食，每次有效加价重置 5 秒，仅托管最高报价。服务器按对局内接收顺序串行处理，精确同一时刻同价按种子、拍卖 ID、轮次和用户确定可复现顺序。排队中恢复则取消，开始后继续。有人出价后不允许主动撤销。最高出价人被掠夺或淘汰时清除报价，重新开放 5 秒。

### 7C-4 系统回收和军事角色转移
源矿、晶矿、一级至三级核心、魔石分别回收 5、10、100、200、400、500 粮食，军事人口每人 10。系统回收即时执行，不返招募点。锁定期间角色保留在卖方，成交前计算双方已累计粮耗，成交后以买方的新编号加入，保留模板及固有被动，清除原持有人的临时修正。定向交易可按数量请求军事角色，由接受方选择支付的角色。

### 7C-5 交易协议
通过 Gateway 的 game.playerAction 使用已有操作序号，失败不消耗序号。tradeCreate 发送 target、give 和可选 want。资源 resources 为七项非负整数数组，依次为粮食、源矿、晶矿、一级核心、二级核心、三级核心、魔石。give.military 使用本人局内角色序号字符串数组，want.count 表示要求的军事人口数量。tradeAccept 发送 id，需要支付军事角色时附 give.military。tradeReject、tradeCancel、auctionCancel 只传 id。auctionCreate 和 systemSell 只传 give，auctionBid 传 id 和整数 price。

启用 private_updates 后接收 tradeUpdate.offers 与 tradeResult.results（位于 state 中），按 revision 替换各自快照。等待中的事件没有 deadline_unix_ms，拍卖不透露交易双方身份，未出价时最低报价为 1，leading 仅标记本人领先。最近 16 条结果随重连恢复。本人和获准的观战视角还可从私人视图的 offers 与 trade_results 获取快照。

### 7D-1 随机事件定义
internal/event 只提供接口和校验工具。默认注册表为空，不主动抽取。未来由调用方提供条件和相对权重、对局种子与抽取序号。同一组候选按 ID 排序，避免依赖注册顺序。冷却、叠加与时长仅作配置声明。

### 7D-2 触发来源与隐藏资源
预留探索、生产、地图地形、科技、魔石、角色、战斗结束和定时触发来源。探索地块时，佐合物属于隐藏资源（HiddenCatalyst），沿用独立物品 ID，不占用七种库存资源。GameInstance.PreviewDiscovery 是服务端只读入口，仅本人已侦查的地块提供上下文，已发现和队友共享视野不算。没有安装生成规则，也不自动执行查询或发放物品。

### 7D-3 效果与选择接口
Definition.ResolvePlan 校验条件、选择项与效果归属，交由受信任的 EffectProvider 返回效果计划。临时效果按事件实例与效果 ID 区分。仅预留资源、生产、招募、粮耗、探索、军事、地块、情报、角色与佐合物效果类型，未配置任何实际加成或奖励。

### 7D-4 事件状态和通知接口
LifecycleCheckpoint 提供可序列化的抽取序号、待处理实例、冷却时间和领取或结算记录。恢复时先检查 Valid。Project 按私人或全局范围过滤，只返回实例 ID，由调用方校验当前对局成员。TimerScheduler 和 NoticeDelivery 保留调度和推送接口。本阶段未绑定正式对局计时器、存档写入或 Gateway 消息，不会改变迷雾、核心刷新、饥荒或魔石消耗。
