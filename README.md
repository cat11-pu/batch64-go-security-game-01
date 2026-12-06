# batch64-go-safety-other-01

模块路径：`gsb/batch64-go-safety-other-01`
包名：`task`
实现文件：`audit_chain_anchor.go`
用例目录：`tests/`

## 题面

审计日志在并发追加时出现分叉：两个写入者同时读到同一段尾，第二条记录带着相同前驱落位，链上出现并列尾巴；未封段的段被推进锚点，离线验证也按未封段接受；交回的窗口只比对末尾哈希，中间记录被改写也未发现；快照恢复不重算整链就替换，截断日志被当成完整链。需要在模块 gsb/batch64-go-safety-other-01 的文件 audit_chain_anchor.go 中实现包名 task、核心类型 AuditChainAnchor 的分段哈希链与锚点组件，把记录落位、封段、锚点推进、离线验证与快照恢复收进同一条只追加路径。

公开接口：NewAuditChainAnchor(cfg ChainConfig) *AuditChainAnchor；Config() ChainConfig；Append(entry LogEntry) (RecordRef, error)；Seal(segment int) (SegmentInfo, error)；AdvanceAnchor(pos ChainPosition) (Anchor, error)；CurrentAnchor() (Anchor, bool)；SegmentAt(index int) (SegmentInfo, bool)；RecordAt(segment, offset int) (RecordRef, bool)；ExportWindow(from, to ChainPosition) ([]StoredRecord, error)；VerifyRecords(records []StoredRecord, start, end Anchor) (VerifyReport, error)；Stats() ChainStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置的段内记录数、单条负载字节、段数与验证窗口跨度必须为正，哈希域键必须非空；不合法时写入与验证返回 ErrInvalidRequest。
2. 追加要求类别非空、负载非空且不超过单条上限，为空返回 ErrInvalidRequest，超限返回 ErrRecordTooLarge；段数达到上限返回 ErrSegmentLimit；被拒绝的追加不落位并计入拒绝计数。
3. 记录按段定长收纳，段内偏移从零连续递增；开放段写满后再次追加返回 ErrSegmentFull，必须先封段才能写入下一段。
4. 每条记录的哈希以哈希域键、段号、偏移、前驱哈希、类别与负载重算，首条前驱为全零哈希；RecordRef 返回段号、偏移与哈希。
5. 封段只作用于末尾开放段且至少有一条记录；空段返回 ErrInvalidRequest，未知段返回 ErrSegmentNotFound，已封段返回 ErrSegmentSealed；封段返回记录数、段尾哈希与段摘要。
6. 锚点只能推进到已封段末条；落在未封段或非末条返回 ErrAnchorUnsealed，越过链尾返回 ErrTruncated，与当前锚点相同或更早返回 ErrAnchorRegress。
7. 锚点推进成功时世代加一，链值取该位置记录的哈希；没有锚点时 CurrentAnchor 返回零值与 false。
8. 导出窗口起止位置必须落在已落位记录上，起点晚于终点、跨段超过窗口上限或越过链尾分别返回 ErrInvalidRequest、ErrWindowTooWide、ErrTruncated；导出只读并返回副本。
9. 离线验证接受导出记录与起止锚点：起点为零时首条前驱必须是全零哈希，非零时窗口必须紧接锚点之后且首条前驱等于锚点链值；终点必须给出世代与链值；缺失返回 ErrInvalidRequest。
10. 验证逐条重算哈希与前驱链接，任一条不符返回 ErrChainMismatch；末条位置与终点锚点不符或记录不足返回 ErrTruncated；验证只读。
11. 快照保留配置、全部段及封存状态、当前锚点与计数；恢复先整体重算链链接并核对锚点，空载荷、损坏载荷或链不一致返回 ErrBadSnapshot，失败时保持原状态。
12. 并发追加必须原子分配位置并更新链尾，同一位置只能有一条记录；成功与拒绝分别计数，统计含段数、记录数、已封段数、锚点世代与累计追加数。

硬约束：记录落位与链尾哈希更新必须在同一步完成，并发下同一位置只能被一条记录占据（原子性）；封段先于锚定，锚点世代只增不减且只落在已封段末条（顺序/单调）；段内记录数、负载字节、段数与验证窗口跨度必须封顶，超出时失败关闭（上限）；快照恢复必须先重算整链再替换状态，失败不得留下半份状态（快照/恢复）。

验收：交回并发追加后的位置分配与记录数、未封段推进锚点的拒绝结果、导出窗口被改写与截断两种结论，以及一次快照往返后的锚点世代与段摘要；随附检查要全绿，不许改检查，也不许按固定输入写死；实现只允许使用标准库。

## 运行方式

```bash
go test ./...
```
