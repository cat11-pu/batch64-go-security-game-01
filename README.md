# batch64-go-safety-net-08

模块路径：`gsb/batch64-go-safety-net-08`
包名：`task`
实现文件：`port_block_lease.go`
用例目录：`tests/`

## 题面

端口映射服务在订阅方退订后立刻把同一段端口发给了另一个订阅方，旧订阅方残留的连接仍然命中新订阅方的映射；另一次把块长度从 8 调到 16 后，新映射仍落在原块尾部，超出块范围的端口被接受；还有订阅方重复申请时拿到了第二段端口，两个块指向同一外部地址的同一段区间。外部地址上的端口归属因此无法核对，隔离期也形同虚设。需要在模块 `gsb/batch64-go-safety-net-08` 的文件 `port_block_lease.go` 中实现包名 `task`、核心类型 `PortBlockLease` 的端口块租约：连续块配给、块内端口绑定、收回隔离与快照恢复。

公开接口：NewPortBlockLease(cfg LeaseConfig) *PortBlockLease；Config() LeaseConfig；SetNow(now time.Time)；LeaseBlock(subscriberID, externalAddr string) (PortBlock, error)；RenewBlock(subscriberID string) (PortBlock, error)；ResizeBlock(subscriberID string, length int) (PortBlock, error)；ReleaseBlock(subscriberID string) error；MapPort(subscriberID string, externalPort int) (PortMapping, error)；UnmapPort(subscriberID string, externalPort int) error；LookupPort(subscriberID string, externalPort int) (PortMapping, bool)；Owner(externalAddr string, port int) (string, bool)；Block(subscriberID string) (PortBlock, bool)；Stats() LeaseStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 订阅方标识与外部地址必须非空，块长度必须为正且整块不能越过 65535，否则返回 ErrInvalidLease，并且不写入任何块或映射。
2. 同一外部地址上按起点从小到大的顺序，把第一段足够长的空闲连续端口配给订阅方；不同外部地址可以使用相同的端口。
3. 同一订阅方已经持有未收回的块时，再次申请必须返回原块的原起点与原长度，不能配给第二段块。
4. 同时持有的活动块数量受 MaxBlocks 限制，超限返回 ErrBlockBudget 且不写入记录；隔离中的块不占活动块名额。
5. 绑定端口必须落在所属块的区间内，越界返回 ErrPortOutOfBlock；同一外部地址的同一端口在同一时刻只能归属一个订阅方，重复绑定返回 ErrPortInUse。
6. 每个块的活动映射数量受 MaxMappingsPerBlock 限制，超限返回 ErrMappingBudget 且不新增映射；非正上限表示不限制。
7. 解绑只释放该订阅方名下的映射，未绑定或已经解绑的端口返回 ErrPortNotMapped；解绑后端口可以重新绑定。
8. 收回块后该块进入隔离期，隔离截止为收回时刻加 QuarantineTTL；隔离期内不得把该段端口配给任何订阅方，配给时必须跳过该段。
9. 隔离期结束后该段端口恢复为空闲，可以按起点顺序重新配给；租约到期且没有活动映射的块自动进入隔离。
10. 租约到期但仍有活动映射时，块先进入排空状态：不得新增映射，已有映射仍可解绑，最后一条映射解绑后才进入隔离。
11. 块长度变更必须整块重新配给：原块进入隔离，新块重新寻找连续区间，不得在原块尾部局部扩块；仍有活动映射时必须拒绝变更。
12. 快照必须保留配置、当前时刻、活动块、映射与隔离截止；恢复后隔离按原截止时间继续，活动块与映射不得丢失；空载荷或无法识别的快照返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一订阅方对同一端口的并发绑定只能有一个成功，其余必须返回端口占用（并发/原子）；活动块与每块映射数量同时受上限约束，任一超限必须失败关闭且不留半条记录（上限/预算）；重复申请返回原块，块与映射的归属在同一时刻唯一，收回后不得立即复用（幂等/顺序）；活动块、映射与隔离截止必须随快照往返，恢复后隔离期不得重新计时（快照/恢复）。

请交回端口归属的唯一性结论、隔离期内跳过旧段的配给结果，以及并发绑定同一端口时的成功计数。

## 运行方式

```bash
go test ./...
```
