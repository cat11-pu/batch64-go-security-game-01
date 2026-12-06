# batch64-go-safety-net-11

模块路径：`gsb/batch64-go-safety-net-11`
包名：`task`
实现文件：`dns_update_prereq_fence.go`
用例目录：`tests/`

## 题面

区域更新策略在提交时出现两种相反的异常：前置条件明明全部满足，区域序号却一次前进了两次；另一批请求的前置条件有一条不成立，记录却已经被部分改写。更麻烦的是，同一份请求在求值和提交之间区域被别的请求换过一整版，增量被悄悄叠加到新快照上，旧代际的校验结论被当成仍然有效。审计记录显示，这些异常都发生在区域快照、前置条件求值和增量提交之间没有明确边界的时候。范围是 gsb/batch64-go-safety-net-11 的 dns_update_prereq_fence.go，包名 task，核心类型 DnsUpdatePrereqFence，负责区域只读快照、六类前置条件求值、增量暂存和按代际提交。

公开接口：NewDnsUpdatePrereqFence(cfg FenceConfig) *DnsUpdatePrereqFence；Config() FenceConfig；LoadZone(zoneID string, records []Record) (uint32, error)；Serial(zoneID string) (uint32, bool)；Snapshot(zoneID string) (ZoneView, error)；Records(zoneID string) ([]Record, error)；Evaluate(zoneID string, prereqs []Prereq) (EvalResult, error)；Stage(zoneID string, prereqs []Prereq, ops []RecordOp) (Stage, error)；Commit(zoneID string, stage Stage) (CommitResult, error)；Abort(zoneID string, token string) error；PendingDeltas() int；Stats() FenceStats。

需要落地的行为：
1. 区域标识不能为空；重复加载返回 ErrZoneExists，未知区域返回 ErrZoneNotFound；记录名转小写并去掉末尾点，类型转大写，字段缺失返回 ErrInvalidRequest，归一化后完全相同的记录按一条计。
2. LoadZone 成功后序号为一；Snapshot 返回的代号等于序号，记录按名称、类型、值升序排列，调用方修改返回切片不得影响区域。
3. 前置条件共六类：名称存在、名称不存在、记录集存在、记录集不存在、记录值存在、记录值不存在；记录集按名称加类型判定，记录值按完整三元组判定；Evaluate 返回是否通过、检查条数和首条不满足的位置（从零开始），条件不满足本身不报错。
4. Stage 必须先把全部前置条件对着同一份快照逐条求值，任何一条不满足就整单拒绝并返回 ErrPrereqFailed，区域序号和记录都不变，拒绝计数加一。
5. 前置条件数、操作数和实际增量条目数分别受 MaxPrereqs、MaxOps、MaxDeltaEntries 限制，超限返回 ErrLimitExceeded 且不产生暂存。
6. Stage 只在全部前置条件通过后建立增量，返回令牌、代际和条目数；暂存本身不改变序号和记录，PendingDeltas 反映未提交的暂存数。
7. Commit 只接受同一区域且未被消费的令牌，未知或已消费返回 ErrStageNotFound；成功时在同一个临界区替换快照、应用增量并把序号只加一。
8. 提交时先执行删除再执行新增；新增已存在的同一记录不产生条目，删除不存在的记录不报错也不计入条目；同一操作序列在多次求值下结果一致。
9. 暂存后若区域序号已被其他提交推进，本次提交返回 ErrGenerationConflict，不把旧增量叠加到新快照，也不留下部分写入。
10. Abort 丢弃指定令牌的暂存并释放额度，未知令牌返回 ErrStageNotFound；丢弃后该令牌不能再次提交。
11. 同一名称下别名记录与其他类型记录并存时，六类存在性条件只按记录本身判定，不额外推断区域合法性。
12. Stats 返回区域数、记录总数、未提交暂存数和成功提交数；并发提交同一令牌只能有一个成功，其余按令牌已消费拒绝且序号只前进一次。

硬约束：快照替换、序号推进和增量生效必须在一个临界区内完成；前置条件全部通过后才允许写入增量；前置条件数、操作数和增量条目数都必须封顶并失败关闭；同一令牌的并发提交必须保持原子与单次生效。

请交回前置条件失败时的序号与记录对照、代际冲突前后的快照差异，以及并发提交同一令牌的成功次数。

## 运行方式

```bash
go test ./...
```
