# batch64-go-safety-net-10

模块路径：`gsb/batch64-go-safety-net-10`
包名：`task`
实现文件：`fragment_slot_budget.go`
用例目录：`tests/`

## 题面

重组模块收到非首片时先建了占位槽，真正的首片到达时又把占位槽当成重复首片丢弃，整条流一直无法交付；另一条流在重复片段到达时被后到内容覆盖，交付出的载荷出现重复段；字节预算被打满后，刚有进展的槽被清掉，长期没有进展的槽反而留着。重组槽的来源、区间与推进时刻都没有留下可核对的记录，过期槽也一直占着字节预算。需要在模块 `gsb/batch64-go-safety-net-10` 的文件 `fragment_slot_budget.go` 中实现包名 `task`、核心类型 `FragmentSlotBudget` 的分片重组：首片建槽、区间记录、重叠拒绝、按预算淘汰与一次性交付。

公开接口：NewFragmentSlotBudget(cfg FragmentConfig) *FragmentSlotBudget；Config() FragmentConfig；SetNow(now time.Time)；Accept(source string, flowID uint32, offset int, more bool, payload []byte) (Delivery, error)；Slot(source string, flowID uint32) (SlotInfo, bool)；Drop(source string, flowID uint32) error；ReapExpired() int；Stats() FragmentStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 来源标识必须非空，载荷必须非空，偏移不得为负；单片段与单槽的已收字节受 MaxSlotBytes 限制，超出返回 ErrInvalidFragment 或 ErrFragmentTooLarge，且不建槽、不改变已有区间。
2. 只有偏移为零的片段才能创建重组槽；偏移不为零且没有对应槽时必须按非首片丢弃并返回 ErrFirstFragmentMissing，不能先缓存占位。
3. 同一来源同一标识已有槽时再收到偏移为零的片段返回 ErrSlotExists，不能覆盖已经记录的区间。
4. 槽内按偏移记录已收区间，区间按起点排序并在相邻或相接时合并；已收字节数按实际载荷累计，最后推进时刻只在片段被接受后更新。
5. 与已有区间重叠的片段必须整体拒绝并返回 ErrOverlap，已收区间与最后推进时刻都不变，不能按后到覆盖先到。
6. 带结束标志的片段决定总长度；已经知道总长度后超出总长度的片段必须拒绝；只有从零到总长度连续覆盖时才一次性交付完整载荷，交付后槽立即消失。
7. 同一来源的槽数受 MaxSlotsPerSource 限制，超限时淘汰该来源最久未推进的槽；全局字节数受 MaxTotalBytes 限制，超限时跨来源淘汰最久未推进的槽；推进时刻相同时淘汰来源与标识较小者，不能按到达顺序淘汰。
8. 单个槽的字节需求超过全局预算时直接返回 ErrByteBudget，不淘汰其他槽，也不留半条记录；非正上限表示不限制。
9. 被淘汰的槽计入淘汰计数，正在接受的片段继续写入新槽；淘汰不得改变其他槽的已收区间。
10. 槽在 SlotTTL 内没有推进就过期；Accept 与 ReapExpired 都按当前时刻清理过期槽，过期槽计入过期计数并释放字节预算。
11. 快照保留配置、当前时刻、全部槽的区间与载荷、已完成标识与全部计数；恢复后未完成槽可以继续填充并完成，已完成的标识不得重新建槽。
12. Drop 删除未完成槽并释放预算，未知槽返回 ErrSlotNotFound；空载荷或无法识别的快照返回 ErrBadSnapshot 且现有槽不变。

硬约束：同一来源同一标识的并发首片只能创建一个槽，其余必须失败且不得写入区间（并发/原子）；每来源槽数与全局字节预算必须同时满足，任一超限必须按最久未推进淘汰，单槽超预算必须失败关闭（上限/预算）；重叠与重复片段不得改写区间，重新交付必须被拒绝（幂等/顺序）；未完成区间、载荷、已完成标识与计数必须随快照往返，恢复后不得重新建槽（快照/恢复）。

请交回重叠片段被拒后的区间快照、字节预算淘汰后的占用值，以及并发提交同一标识首片时的建槽计数。

## 运行方式

```bash
go test ./...
```
