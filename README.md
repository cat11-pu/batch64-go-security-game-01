# batch64-go-safety-auth-10

模块路径：gsb/batch64-go-safety-auth-10
包名：task
实现文件：radius_realm_route.go
用例目录：tests/

## 题面

漫游请求在认证域路由上出现了三类拒绝不彻底：从一个未登记目标返回的应答被当成了有效结果，还把请求状态改成了已完成；中转状态被中间设备改写后仍按原请求继续；同一个认证域登记了两次后，旧目标和新目标被合并成两个可用出口。结果是一次跨域认证无法说明请求走了哪个目标，也无法在应答异常时把请求停在可核查的状态。

需要在模块 gsb/batch64-go-safety-auth-10 的文件 radius_realm_route.go 中实现包名 task、核心类型 RadiusRealmRoute 的域路由与中转状态保持。它持有域路由表（认证域、目标服务器、跳数上限、路由代际）与中转状态映射，负责按认证域选目标、记录中转状态、核对应答来源与状态，并在跳数超限时整次拒绝。

公开接口：NewRadiusRealmRoute(cfg RouteTableConfig) *RadiusRealmRoute；Config() RouteTableConfig；AddRoute(route RealmRoute) (int, error)；ReplaceTable(routes []RealmRoute) (int, error)；Routes() []RealmRoute；Lookup(realm string) (RealmRoute, bool)；Generation() int；Submit(req SubmitRequest) (TransitState, error)；AcceptReply(rep Reply) (PendingRequest, error)；Pending(id string) (PendingRequest, bool)；Cancel(id string) error；Stats() RouteStats；ExportState() ([]byte, error)；RestoreState(data []byte) error。

需要落地的行为：
1. 认证域必须非空、无空白、不含路径；目标必须是非空 host:port；跳数上限必须为正；不满足返回 ErrInvalidRequest，路由表与代际不变。
2. AddRoute 成功时把代际加一，并把该代际写入路由；同一认证域再次登记按最新代际替换，不合并成两条。
3. 认证域只做逐字匹配：sub.corp.example 不得命中 corp.example，corp.example 也不得命中 corp.example.evil、带末尾点的写法或大小写不同的写法；未命中返回 ErrNoRoute。
4. ReplaceTable 整表替换，任一条目非法或整表为空返回 ErrInvalidRequest，整表不生效、代际不变；成功时代际只加一。
5. Submit 要求请求标识、认证域与中转状态非空；ID 与仍在处理中的请求重复返回 ErrDuplicateRequest；域未命中返回 ErrNoRoute。
6. Submit 把目标、代际、跳数加一后的值与原始中转状态写入待处理记录，状态为 forwarded，并返回同样的中转状态快照。
7. 请求跳数达到或超过该路由的跳数上限返回 ErrHopLimit，不记录待处理；非正跳数上限在登记时就被拒绝。
8. 待处理数量达到 MaxPending 返回 ErrPendingBudget；认证域长度超过 MaxRealmLen 或中转状态超过 MaxStateLen 返回 ErrOversized，长度预算先于路由查找核对；非正预算表示不限制。
9. AcceptReply 只接受请求标识已知且仍为 forwarded 的记录；未知返回 ErrUnknownRequest，已接受返回 ErrReplyNotExpected。
10. 应答来源必须与记录中的目标逐字相等，否则返回 ErrReplySource，记录保持 forwarded，任何字段都不改。
11. 应答携带的中转状态必须与记录逐字相等，否则返回 ErrStateMismatch，记录保持 forwarded，任何字段都不改。
12. 接受成功后记录状态改为 accepted 并返回记录副本；Cancel 取消仍在处理的记录并释放名额，重复取消返回 ErrUnknownRequest；快照保留代际、路由、待处理记录与计数，坏载荷返回 ErrBadState 且状态不变，计数供审计核对。

硬约束：认证域逐字匹配，应答来源与中转状态逐字核对，任何不确定都丢弃（顺序/确定性）；待处理数量与两个长度都有上限，超限必须整次拒绝（上限/预算）；路由代际单调递增，已记录的待处理按记录中的代际核对，不中途换表（快照/恢复）；同一请求的并发应答只能有一个被接受（并发/原子）。

请交回非登记来源与改写状态各自的拒绝结果、跳数超限时的待处理计数，以及快照恢复后完成应答的结论。

## 运行方式

```bash
go test ./...
```
