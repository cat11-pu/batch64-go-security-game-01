# batch64-go-safety-auth-15

模块路径：`gsb/batch64-go-safety-auth-15`
包名：`task`
实现文件：`vacm_view_resolver.go`
用例目录：`tests/`

## 题面

同一对象标识在不同访问条目下得到相反裁决：请求落在被排除的子树上却被放行；对象标识多了一段后仍被前缀命中；安全级别不足的请求拿到了视图。需要在 gsb/batch64-go-safety-auth-15 的 vacm_view_resolver.go 中实现包名 task、核心类型 VacmViewResolver，负责登记视图与视图子树、登记访问条目、按上下文与安全模型选择唯一条目、沿对象标识段匹配视图并给出允许或拒绝。

公开接口：NewVacmViewResolver(cfg VacmConfig) *VacmViewResolver；Config() VacmConfig；AddView(view View) error；RemoveView(name string) error；View(name string) (View, bool)；AddAccessEntry(entry AccessEntry) error；RemoveAccessEntry(context, securityModel string, securityLevel int) error；AccessEntryFor(context, securityModel string, securityLevel int) (AccessEntry, bool)；Resolve(req AccessRequest) (Decision, error)；Stats() VacmStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 对象标识按点分十进制段表示，允许一个前导点；每段必须是 0 到 4294967295 的十进制数，段数 1 到 32，空段或非数字返回 ErrInvalidOID；归一化后再比较，不得直接按原始字符串比较。
2. AddView 要求视图名非空且未登记，重复返回 ErrViewExists；视图至少包含一个子树；子树的对象标识与掩码必须合法且段数相同，掩码每段只能是 0 或 1，否则返回 ErrInvalidView。
3. 掩码中为 1 的段要求请求对象标识对应段完全相等，为 0 的段匹配任意值；请求对象标识的段数不得少于子树前缀段数，否则该子树不命中。
4. 视图子树按对象标识段边界匹配，不能按字符串前缀越界：前缀 1.3.6 命中 1.3.6.1，不得命中 1.3.60 或 1.3.60.1。
5. VacmConfig.MaxViews、MaxSubtreesPerView 与 MaxEntries 分别限制视图数、单视图子树数与访问条目数；视图数或单视图子树数超过返回 ErrViewBudget，访问条目数超过返回 ErrEntryBudget，且不写入任何部分状态；非正上限表示不限制。
6. AddAccessEntry 要求上下文、安全模型非空，安全级别在 1 到 3 之间，引用的视图必须已登记，否则分别返回 ErrInvalidEntry 与 ErrViewNotFound；同一上下文、安全模型与安全级别的条目重复返回 ErrEntryExists。
7. 裁决时先在相同上下文与安全模型的条目中选择安全级别不高于请求级别且级别最高的那一条；没有这样的条目时拒绝，原因为 no-entry，不得回退到其他上下文或安全模型。
8. 选中条目后，用条目引用的视图逐个子树匹配请求对象标识；任何一个排除子树命中即拒绝，原因为 excluded，排除优先于包含，即使同一对象标识同时也命中包含子树。
9. 没有任何子树命中时拒绝，原因为 no-view-match；只有包含子树命中才允许，原因为 allowed，并返回命中的第一个包含子树下标与视图名。
10. Resolve 对空上下文、空安全模型、级别不在 1 到 3 之间的请求返回 ErrInvalidRequest，对非法对象标识返回 ErrInvalidOID；被拒绝的裁决不是错误，必须返回 nil 错误和 Allowed 为 false。
11. AccessEntryFor 按第 7 条的选择规则返回条目；View 返回已登记视图的副本；RemoveView 在仍被访问条目引用时返回 ErrViewInUse，RemoveAccessEntry 删除未知条目返回 ErrEntryNotFound。
12. Stats 报告视图数、子树数、条目数、裁决次数、允许次数与拒绝次数；快照必须保留视图、子树顺序、条目与计数，恢复后同一请求的裁决与子树下标必须一致。Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot，现有配置不变。

硬约束：访问条目必须同时匹配上下文、安全模型与安全级别，缺一即拒绝（确定性/顺序）；排除视图优先于包含视图，没有包含命中必须拒绝（失败关闭）；视图、子树与条目数量受配置上限约束，超限必须整体失败（上限/预算）；视图与条目必须随快照往返，恢复后裁决与命中下标不得改变（快照/恢复）。

请交回对象标识段边界两侧的裁决、排除子树与包含子树重叠时的结论，以及安全级别不足时的拒绝原因。

## 运行方式

```bash
go test ./...
```
