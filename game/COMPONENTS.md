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
| 2 | character、loadout、player、population | 定义角色模板和独立角色实例，校验并锁定阵容，初始化四人。验证相同角色可以独立工作，同类全局被动只生效一次。 |
| 3 | economy、recruitment | 建立库存及独立的招募点余额。正常状态下推进 30 秒增加 1 点，招募一名 1 费角色后余额归零、人口加一。余额不足时两者都不变。 |
| 4 | tile、world、fog、exploration | 用固定种子生成地块和出生点，按玩家构建视图。验证甲探索完成后能看到资源，未探索的乙收到的数据中没有资源详情。 |
| 5 | production、survival | 按周期结算产粮和人口消耗。用普通农田与三人口验证每 10 秒产 15、耗 15。断粮后验证暂停招募点增长，恢复后正常增长。 |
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
- 每批最多执行 64 次，按原到期时间和 ID 排序。对局截止优先。启用 Redis 时，队列和结果一起写入原 V1 检查点，失败整批回滚。旧记录按空队列恢复。恢复时已暂停的任务保持冻结，其他任务计入离线时间。完成通知仍沿用原重试流程。
