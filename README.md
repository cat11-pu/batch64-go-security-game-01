# batch64-go-game-dev-04

模块路径：`gsb/batch64-go-game-dev-04`
包名：`task`
实现文件：`cooldown_group_registry.go`
用例目录：`tests/`

## 题面

技能冷却组的剩余帧在界面与判定之间对不上：施放组内一个技能后，同组其它技能仍显示可用；把固定缩减和百分比缩减一起使用时，剩余帧比预期少；重置道具用过之后，组内其它技能也被意外放开；同一技能被重复登记到两个组时，旧归属仍被沿用，导致界面显示两个组都在冷却。需要在模块 gsb/batch64-go-game-dev-04 的文件 cooldown_group_registry.go 中实现包名 task、核心类型 CooldownGroupRegistry 的冷却组登记与结算，覆盖冷却组登记、技能登记、施放、就绪查询、缩减与状态快照。

公开接口：NewCooldownGroupRegistry(cfg CooldownConfig) *CooldownGroupRegistry；Config() CooldownConfig；RegisterGroup(groupID string, cooldown int) error；RegisterSkill(spec SkillSpec) error；Cast(skillID string, frame, requestSeq int) (CastResult, error)；Remaining(skillID string) (RemainingResult, error)；GroupRemaining(groupID string) (int, error)；Ready(skillID string) (bool, error)；AdvanceFrames(frames int) error；ApplyReduction(skillID string, flat, percent int) (ReductionResult, error)；ResetPersonal(skillID string) error；Stats() CooldownStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 冷却组标识必须非空、组冷却为正；重复登记返回 ErrGroupExists，非法参数返回 ErrInvalidRequest，未知组返回 ErrGroupNotFound。
2. 技能标识非空、所属组必须已登记、个人冷却为正且最短冷却落在零与个人冷却之间；重复技能返回 ErrSkillExists，非法配置返回 ErrInvalidSkill，登记不得隐式创建未知组。
3. 施放前查询就绪，个人冷却与组冷却剩余都为零才允许施放，否则返回 ErrNotReady 且不改变任何冷却。
4. 一次施放同时写入该技能个人冷却与所属组冷却；组冷却对组内所有技能生效，任一技能配置异常时整次施放不生效。
5. 查询剩余取个人冷却与组冷却中的较大值；组内技能自身也持有个人冷却，查询时不能只看组冷却；组冷却只能由施放开启。
6. 缩减先按固定值扣减再按百分比折算并向下取整，结果不得低于该技能的最短冷却；缩减只作用于个人冷却，余数丢弃且不累积。
7. 个人剩余为零时不执行缩减，也不因最短冷却重新产生冷却。
8. 重置只清空个人冷却，组冷却保持不变；重置后组内其它技能是否可用仍由组冷却决定。
9. 施放帧号不得小于上次处理帧号，否则返回 ErrFrameOrder；单帧施放次数受预算约束，超出返回 ErrFrameBudget 且本次不写入冷却，预算只统计真正进入结算的施放。
10. 帧号推进时全部个人冷却与组冷却逐帧递减，最低到零；就绪查询与统计都按当前剩余计算，统计中的就绪与冷却计数必须与逐技能查询一致。
11. 快照保留组冷却、技能个人冷却与最短冷却、帧号与单帧计数；恢复不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变，恢复后的帧号必须从原值继续递增，不得回到旧帧号。

硬约束：一次施放必须同时写入个人冷却与组冷却，任一校验失败则两者都不改变（原子性）；缩减按固定值在前、百分比在后，同帧施放按请求号升序记录，帧号只能前进（顺序与幂等）；最短冷却下限、缩减后剩余不得为负与单帧施放预算都受配置约束（上限与预算）；个人冷却与组冷却的递减按帧统一推进（确定性）。

请交回组内剩余帧的最大值、缩减前后的个人剩余与最短冷却钳制结果。

## 运行方式

```bash
go test ./...
```
