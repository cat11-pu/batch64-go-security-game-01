# batch64-go-safety-sys-07

模块路径：`gsb/batch64-go-safety-sys-07`
包名：`task`
实现文件：`oom_protection_budget.go`
用例目录：`tests/`

## 题面

内存压力上来后，带保护下限的内存组仍被选中终止，而没有保护的大用量组继续存活；子组申请的保护下限超过父组剩余额度时，父组额度却被提前扣减；某个组触及硬上限的申请失败后，全局终止选择又误伤了另一个组。这些现象让内存隔离失效，越界归责也无法落组。需要在模块 `gsb/batch64-go-safety-sys-07` 的文件 `oom_protection_budget.go` 中实现包名 `task`、核心类型 `OomProtectionBudget` 的层级保护预算：组登记、保护授予与撤销、用量记账、压力下的终止选择，以及快照恢复。

公开接口：NewOomProtectionBudget(cfg OomConfig) *OomProtectionBudget；Config() OomConfig；CreateGroup(groupID, parentID string, hardLimitBytes int64) error；GrantProtection(groupID string, floorBytes int64, privileged bool) error；RevokeProtection(groupID string) error；ChargeUsage(groupID string, bytes int64) error；ReleaseUsage(groupID string, bytes int64) error；RecordSwap(groupID string, swapBytes int64) error；SetPressure(pressure int64) error；SelectVictim() (Victim, error)；GroupStatus(groupID string) (GroupStatus, bool)；Stats() OomStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 组标识必须非空且不得重复，硬上限必须为正；父组必须存在且未终止；同一父组下直接子组硬上限之和不得超过父组硬上限，超出返回 ErrQuotaExceeded；MaxGroups 为正时组数封顶。
2. 保护下限只能由持有特权凭据的请求设置，非特权请求返回 ErrNotPrivileged；下限必须为正且不超过本组硬上限，违反返回 ErrProtectionQuota。
3. 父组有保护下限时，子组下限之和不得超过该下限，否则不得超过父组硬上限；父组下限下调到低于现有子组之和时返回 ErrProtectionQuota 且额度不变。
4. 撤销保护把下限归零并释放父组额度；对未保护的组撤销视为成功；撤销后该组的评分基准立即恢复为全部用量。
5. 申请用量必须为正；超出本组硬上限时返回 ErrHardLimit，用量不变，只在该组累计一次申请失败，不得改变压力值或触发全局终止选择；已终止组拒绝后续申请、释放与保护操作。
6. 释放用量不得为负且不得超过当前用量，否则返回 ErrInvalidRequest；释放成功后用量减少。
7. 交换空间用量按组单独记录，负值拒绝；是否计入终止评分由构造配置决定。
8. 压力值小于零拒绝；压力值为零表示正常，此时终止选择返回 ErrNoPressure；没有超出保护下限的组时返回 ErrNoVictim。
9. 终止评分按“用量减去保护下限”计算，结果不大于零的组不参与；评分相同时选择组标识字典序最小者。
10. 选中的组在同一步内转为终止态并清零用量，返回终止前的评分；终止组不再参与后续选择，Stats 的终止数与终止次数同步增加。
11. GroupStatus 返回父组、硬上限、用量、交换用量、保护下限、保护标记、终止标记与申请失败次数；Stats 汇总组数、受保护组数、终止组数、总用量、失败总数与终止次数。
12. 快照必须保留组层级、硬上限、保护下限、用量、交换用量、终止标记、失败计数与压力值；恢复后继续选择时不得复活已终止组，也不得回到旧评分基准；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变，Config 返回构造时的上限。

硬约束：保护下限的扣减与评分基准更新必须在一步内完成，并发授予与撤销只能看到完整额度（并发/原子）；终止选择必须先扣除保护下限再比较评分，同一状态下的选择结果与调用顺序无关（顺序/确定性）；组数、层级硬上限与保护额度都封顶，越界必须失败关闭（上限/预算）；撤销保护与终止选择并发时，选择过程只能使用同一份评分基准，不得混用撤销前后的下限（并发/原子）。

请交回子组超额申请被拒后的父组剩余额度、触及硬上限的组失败计数，以及压力下被终止组的评分与标识。

## 运行方式

```bash
go test ./...
```
