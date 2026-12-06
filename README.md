# batch64-go-safety-auth-06

模块路径：gsb/batch64-go-safety-auth-06
包名：task
实现文件：relationship_tuple_snapshot.go
用例目录：tests/

## 题面

权限判定的读取结果在两次请求之间不一致：同一份关系元组在发布新快照后，较早发出的读取仍能看到后来写入的关系，另一些读取却停留在旧视图；把同一组元组重复写入后，快照号莫名向前推进；关系展开遇到互相引用的分组时直接返回了允许，而不是失败。这些现象让下游无法判断一次判定究竟基于哪一份关系集合，也无法确认拒绝是否可信。问题集中在关系元组的写入、快照发布与一致性读取上。

需要在模块 gsb/batch64-go-safety-auth-06 的文件 relationship_tuple_snapshot.go 中实现包名 task、核心类型 RelationshipTupleSnapshot。它持有关系元组表（对象、关系、主体、快照号）与一致性令牌，负责写入与删除发布新快照、签发令牌、按令牌读取并展开关系，供权限服务给出可审计的判定。

公开接口：NewRelationshipTupleSnapshot(cfg SnapshotConfig) *RelationshipTupleSnapshot；Config() SnapshotConfig；CurrentSnapshot() int64；Write(tuples []Tuple) (int64, error)；Delete(tuples []Tuple) (int64, error)；IssueToken(scope string) (Token, error)；Check(req CheckRequest) (Decision, error)；Expand(req ExpandRequest) ([]string, error)；TuplesAt(snapshot int64) ([]Tuple, error)；Stats() TupleSnapshotStats；ExportState() ([]byte, error)；RestoreState(data []byte) error。

需要落地的行为：
1. 元组的对象、关系、主体都必须非空；空字段返回 ErrInvalidRequest，整批不写入、快照号不变，空的写入或删除同样拒绝。
2. 一次写入包含多条新元组时只发布一个快照，CurrentSnapshot 前进一；同一批里的重复元组只保留一份。
3. 写入与删除都发布全新的完整视图：旧快照号对应的关系集合永远不变，TuplesAt 按快照号返回当时集合；未知快照号返回 ErrSnapshotNotFound。
4. 删除要求每个元组都存在于当前视图，缺任何一条返回 ErrTupleNotFound，整批不生效；删除成功后快照号前进一。
5. IssueToken 以当前快照号签发令牌，令牌携带主体范围标识；范围为空返回 ErrInvalidRequest。
6. Check 只读取令牌快照号对应的视图；所要求的最低快照号高于令牌快照号时返回 ErrTokenStale，不允许退回到更旧的视图作答；令牌快照号高于当前或小于零返回 ErrTokenUnknown。
7. Check 的对象、关系、主体、范围任一为空返回 ErrInvalidRequest；主体不存在时返回 Allowed 为 false 的判定而不是错误。
8. 主体写成 group:名称#成员 时按用户组展开：先在该对象与关系下找到用户组元组，再在组内递归匹配成员；只有普通主体时视为直接命中，深度为零。
9. 展开深度超过 MaxDepth 返回 ErrDepthBudget；访问的元组数超过 MaxTuples 返回 ErrTupleBudget；两者都是整次判定失败，不得截断后返回部分结果。非正预算表示不限制。
10. 展开路径上再次进入同一个对象与关系节点视为成环，返回 ErrCycle 并拒绝；不同分支重复到达同一节点不算成环。
11. Expand 返回该对象与关系在令牌快照下的全部末端主体，按字典序排序；预算与成环规则与 Check 相同，没有可返回主体时给空切片而不是错误。
12. 判定结果携带实际使用的快照号、访问元组数与展开深度；Stats 返回当前快照号、元组数、写入次数、读取次数与拒绝次数，读取次数按完成判定的 Check 计，拒绝次数按返回错误的 Check 计。

硬约束：快照号只能单调递增，任何读取都固定在令牌快照上，一次判定里不得混读两个快照（快照/恢复）；展开的深度与访问元组数受预算约束，超限必须整次失败而不是截断（上限/预算）；同一元组重复写入不得推进快照号，删除后再写入必须产生新的快照号（幂等/顺序）；令牌只在签发时的主体范围内有效，跨范围复用必须拒绝（并发/原子）。

请交回旧快照与新快照下同一关系的读取差异、深度与元组预算各自的失败计数，以及互相引用分组的成环结论。

## 运行方式

```bash
go test ./...
```
