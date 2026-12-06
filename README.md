# batch64-go-safety-sys-13

模块路径：`gsb/batch64-go-safety-sys-13`
包名：`task`
实现文件：`audit_backlog_emergency.go`
用例目录：`tests/`

## 题面

审计缓冲在积压升高后仍在接收低严重度事件，紧急阈值被越过也没有切换状态；积压回落后丢失计数被直接清零，既没有摘要也没有序号区间；进程重启后丢失计数归零，高水位与紧急标记一并丢失，审计策略再也说不清哪些事件被丢弃、丢弃发生在哪一段。需要在模块 `gsb/batch64-go-safety-sys-13` 的文件 `audit_backlog_emergency.go` 中，以包名 `task`、核心类型 `AuditBacklogEmergency` 重建积压分级准入与紧急模式。

公开接口：NewAuditBacklogEmergency(cfg AuditConfig) *AuditBacklogEmergency；Config() AuditConfig；Submit(severity int, payload string) (AuditDecision, error)；Drain(n int) ([]AuditEvent, error)；Backlog() int；Dropped() uint64；Summaries() []AuditSummary；Stats() AuditStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置要求 MaxBacklog、HighWatermark、EmergencyThreshold、LowWatermark、MaxEventBytes、MaxSummaries 均为正，且 LowWatermark 小于 HighWatermark、HighWatermark 小于 EmergencyThreshold、EmergencyThreshold 不大于 MaxBacklog；不满足时提交与排空都返回 ErrInvalidConfig。
2. 严重级别只接受一到四；载荷为空或超过 MaxEventBytes 返回 ErrInvalidEvent；所有通过这两项检查的事件都占用一个递增序号，被拒绝的事件也占用序号。
3. 积压低于高水位时所有级别都准入，事件按到达顺序追加，判定结果标记为已准入并带回序号；积压达到 MaxBacklog 时高严重度事件返回 ErrBacklogFull，积压不变。
4. 积压达到高水位但未到紧急阈值时，只有三级及以上事件准入；低严重度事件返回 ErrHighWatermark，不进入缓冲，也不增加丢失计数。
5. 积压达到紧急阈值后进入紧急模式；此时低严重度事件不入缓冲，只把丢失计数加一并返回标记为已丢弃的判定结果与序号，不返回错误。
6. 紧急模式中三级及以上事件仍按准入处理，直到积压达到 MaxBacklog；达到上限后继续提交高严重度事件返回 ErrBacklogFull，丢失计数不变。
7. Drain 按先进先出移除最多 n 条事件并返回它们；n 小于等于零返回 ErrInvalidRequest；积压为零时返回空结果而不是错误。
8. 排空后积压回落到 LowWatermark 及以下时退出紧急模式：先在同一个临界区内写出一条摘要，再把丢失计数清零，摘要包含丢失数量、首个与最后一个被丢弃事件的序号以及退出时的积压。
9. 退出紧急模式后的第一次低严重度提交必须被正常准入，说明摘要已经写入、计数已经转移，不能出现摘要缺失但计数已清零的中间状态。
10. 摘要写入与丢失计数转移不可分割：摘要数量达到 MaxSummaries 时本次排空仍然生效，但紧急状态与丢失计数保留，并返回 ErrSummaryBudget。
11. 恢复快照时积压内容、序号计数、高水位与紧急标记、丢失计数、摘要列表一并还原；低水位判定只使用恢复后的积压，不重新估算。
12. Stats 报告积压、高水位标记、紧急标记、丢失计数、已准入数量与摘要数量；Snapshot 与 Restore 往返后这些数值必须一致，无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：摘要写入与丢失计数转移在同一个临界区内完成，任何观察者都不能看到摘要已存在但计数未清零，或计数已清零但摘要缺失（并发/原子）；丢失计数与积压模式必须随快照完整往返，重启后不得从零开始（快照/恢复）；积压、单事件长度、摘要数量与丢失计数宽度都有上限，超限必须失败关闭（上限/预算）。

请交回紧急模式进入与退出的判定序列、摘要中的丢失区间，以及快照恢复后丢失计数与积压的对照结果。

## 运行方式

```bash
go test ./...
```
