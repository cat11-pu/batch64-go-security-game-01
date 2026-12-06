# batch64-go-game-dev-02

模块路径：`gsb/batch64-go-game-dev-02`
包名：`task`
实现文件：`link_burst_pool.go`
用例目录：`tests/`

## 题面

队伍连携的共享能量在对局回放里出现异常：只有一方能量达标时，另一方的个人能量也被扣掉；冷却期继续输出时，超出个人上限的能量被算进了共享池，导致战斗结束后共享池比实际注入多；同一次连携在不同终端算出的可触发结论也不一致。需要在模块 gsb/batch64-go-game-dev-02 的文件 link_burst_pool.go 中实现包名 task、核心类型 LinkBurstPool 的连携能量管理，覆盖搭档登记、逐帧注入、触发判定、冷却推进与状态快照。

公开接口：NewLinkBurstPool(cfg LinkConfig) *LinkBurstPool；Config() LinkConfig；RegisterPair(pairID, firstPlayer, secondPlayer string) error；InjectFrame(pairID string, frame int, inputs []InjectInput) (InjectFrameReport, error)；Trigger(pairID string, frame int, requestID int) (TriggerResult, error)；LeavePartner(pairID, playerID string) error；RejoinPartner(pairID, playerID string) error；AdvanceFrames(pairID string, frames int) (LinkState, error)；Query(pairID string) (LinkState, bool)；Stats() LinkStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 搭档编号、两名玩家标识都必须非空且两名玩家不能相同；同一搭档编号重复登记返回 ErrPairExists，同一玩家被登记到另一个搭档返回 ErrPlayerBound。
2. 注入按帧提交，帧号不得小于该搭档上次处理的帧号，否则返回 ErrFrameOrder 且状态不变；未知搭档返回 ErrPairNotFound，未知玩家返回 ErrPlayerNotInPair。
3. 每个注入段按伤害乘以固定折算率得到能量，单段注入受单次上限截断，超出部分丢弃。
4. 每帧注入总量受帧预算限制，预算按帧重置；同一帧内注入段按序号升序结算，序号重复的段只结算第一段。
5. 接收的能量写入该玩家个人能量与搭档共享池；个人能量达到个人上限后超出部分丢弃，不转入共享池。
6. 触发要求搭档双方都在场且各自个人能量都达到触发门槛、并且连携冷却为零；任一方不足时返回 ErrLinkNotReady，双方个人能量都不改变。
7. 触发成功在同一步扣减双方个人能量并开启连携冷却，冷却期间再次触发返回 ErrCooldownActive；搭档离场后个人能量保留，但不再参与可触发判定。
8. 同一触发编号只结算一次，重复编号返回首次结果且不再次扣减；同一帧内若既有触发请求又有注入，先结算触发再结算注入。
9. 单帧触发请求按编号升序逐次判定，超过单帧触发预算返回 ErrFrameBudget 且本次不生效。
10. 冷却期内注入仍按个人上限累积，冷却结束后按当时余额判断是否可立即触发，不会自动清空能量也不会自动触发。
11. 快照保留搭档双方、个人能量、共享池、冷却剩余与触发编号记录；恢复不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变，恢复后的冷却剩余与触发编号不得回退。

硬约束：一次触发必须同时扣减双方个人能量并开启冷却，任一方不足或冷却未结束时双方能量与冷却都不改变（原子性）；注入段按序号升序、重复序号只结算一次，触发编号幂等，帧号只能前进（顺序与幂等）；单次注入上限、每帧注入预算、个人上限与单帧触发预算都受配置约束（上限与预算）；冷却推进与帧预算只由帧号驱动（确定性）。

请交回双方能量余额、共享池累计值与冷却结束后可触发判定的结果。

## 运行方式

```bash
go test ./...
```
