# batch64-go-safety-sys-03

模块路径：`gsb/batch64-go-safety-sys-03`
包名：`task`
实现文件：`inode_time_monotonic_guard.go`
用例目录：`tests/`

## 题面

索引节点在系统时钟调整后出现时间线错乱：修改时间从未被用户请求回拨，审计却把调整后的新时间判为早于调整前的旧时间；用户直接设置变更时间的请求也被接受，权限边界也不清楚，导致元数据操作的来源无法区分；审计时间线也读不出一致的先后，只剩下一串互不可比的裸值。问题集中在模块 gsb/batch64-go-safety-sys-03 的文件 inode_time_monotonic_guard.go 中，包名 task，核心类型 InodeTimeMonotonicGuard，负责访问、修改、变更三种时间戳的推进、时钟代际、回拨拒绝与审计时间线。

公开接口：NewInodeTimeMonotonicGuard(cfg InodeTimeConfig) *InodeTimeMonotonicGuard；Config() InodeTimeConfig；SetClock(tick int64) error；AdjustClock(delta int64) (int, error)；Create(path string, tick int64) error；Read(path string, tick int64) (InodeTimes, error)；SetMtime(path string, tick int64) (InodeTimes, error)；Chmod(path string) (InodeTimes, error)；Times(path string) (InodeTimes, bool)；Order(a, b TimePoint) int；Timeline(path string) []AuditEntry；Stats() InodeTimeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 路径为空或 tick 为负返回 ErrInvalidRequest；重复建立返回 ErrInodeExists；未知路径返回 ErrInodeNotFound；inode 数受 MaxInodes 限制，超限返回 ErrInodeBudget。
2. 建立 inode 时访问、修改、变更时间都取给定 tick，代际取当前时钟代际；时钟代际从 1 开始。
3. Read 只在 tick 大于当前访问时间时把访问时间向前推进，不改变修改时间与变更时间；tick 不大于当前访问时间时视为无变化；访问时间与修改时间各自独立推进，更新的先后不改变另一项。
4. SetMtime 只接受不早于当前修改时间的时间点，判定先比代际再比 tick，同代际才比较数值；相等时间戳不视为回拨；回拨返回 ErrTimeRollback，三项时间与代际都不变。
5. 修改时间被接受时把 inode 代际记为当前时钟代际；同一代际内修改时间只增不减。
6. Chmod 代表元数据操作，把变更时间推进到当前时钟 tick，并记录当前代际；不提供直接设置变更时间的入口，用户无法绕过该入口写入变更时间。
7. AdjustClock 推进时钟代际并按时钟值加 delta 更新时钟，delta 可为负；旧 inode 保留原时间值，Times 在 inode 代际早于当前时钟代际时返回调整前标记。
8. inode 时间写入与代际记录在同一步完成，不能出现值已更新而代际仍为旧值的中间态。
9. Order 先比代际再比 tick，返回 -1、0、1；代际不同时不得用裸 tick 判断先后，即使新代际的 tick 数值更小，也必须判为新时间更晚。
10. Timeline 按操作顺序返回带代际的审计条目；条目总数受 MaxAuditEntries 限制，达到上限返回 ErrAuditBudget 且不写入新条目。
11. Stats 返回 inode 数、当前时钟代际、调整次数与审计条目数。
12. 快照保留 inode 三项时间、inode 代际、时钟值、时钟代际、审计条目与调整次数；恢复后时钟代际取恢复前与快照的较大值，不得回退；Restore 拒绝空或损坏载荷并返回 ErrBadSnapshot，现有状态不变；Config 返回上限。

硬约束：时间戳写入与代际记录必须在同一步完成，不能出现三项时间已改而代际未推进的中间态；同一代际内修改时间只增不减，相等时间戳按允许处理；inode 数、审计条目数与时钟代际数都封顶；快照往返后时钟代际不得回退。

核对材料包括一次回拨被拒前后的三项时间、时钟调整后的代际标记，以及并发修改落定后的最终修改时间。

## 运行方式

```bash
go test ./...
```
