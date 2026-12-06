# batch64-go-safety-net-07

模块路径：`gsb/batch64-go-safety-net-07`
包名：`task`
实现文件：`timestamp_paws_guard.go`
用例目录：`tests/`

## 题面

长连接运行到一定时长后开始整段丢包：发送侧的时间戳从接近上界回绕到很小的值，接收侧却把刚发出的新报文当成过期报文丢弃；而在另一些时刻，明显落后的旧报文反而被接受，连接的水位被来回拉扯。两端对时间戳的比较口径不一致，回绕之后的水位也无法判断，重启后水位又回到初始值，旧报文重新获得接受机会。需要在模块 `gsb/batch64-go-safety-net-07` 的文件 `timestamp_paws_guard.go` 中实现包名 `task`、核心类型 `TimestampPawsGuard` 的时间戳防护：记录每条连接的水位与回绕基准，按无符号回绕语义核对每个报文的时间戳，并支持快照恢复。

公开接口：NewTimestampPawsGuard(cfg PawsConfig) *TimestampPawsGuard；Config() PawsConfig；OpenPeer(peerID string) error；Negotiate(peerID string, requireTimestamp bool) error；Admit(peerID string, timestamp uint32) (Decision, error)；State(peerID string) (PawsState, bool)；Watermark(peerID string) (uint64, bool)；ClosePeer(peerID string) error；Stats() PawsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 对端标识必须非空，否则返回 ErrInvalidPeer；未知对端的 State、Watermark、Negotiate、Admit、ClosePeer 返回 ErrPeerUnknown。
2. 同时跟踪的对端数量受 MaxPeers 限制，超限的 OpenPeer 返回 ErrPeerBudget 且不建立记录；关闭一个对端后名额立刻释放；非正上限表示不限制。
3. 重复 OpenPeer 视为成功并保留该对端已有的协商状态、水位与计数；关闭后再打开必须从初始状态重新开始。
4. 协商开关每条连接只能设置一次，重复协商返回 ErrAlreadyNegotiated；协商之前的报文一律放行，不建立水位，也不改变计数以外的状态。
5. 协商之后只有非零时间戳参与核对；时间戳为零且协商要求时间戳时必须丢弃，协商未要求时间戳时放行但不推进水位。
6. 首个被接受的非零时间戳成为水位，回绕基准为零；之后按 32 位无符号差值比较，差值非零且小于半个空间才视为更新，接受后把水位推进到该时间戳。
7. 旧值接近上界、新值接近零时属于正常回绕：必须接受，回绕基准加一，水位扩展到高位后继续比较，不能因为新值数值小就丢弃。
8. 差值达到或超过半个空间的报文即使数值看起来很大也必须丢弃，不能一律当作更新接受。
9. 时间戳恰好等于水位时按重复报文处理，丢弃并且不推进水位。
10. 所有被丢弃的报文都不得推进水位或回绕基准，接受计数、丢弃计数与重复计数必须分开统计。
11. 快照必须保留协商开关、时间戳要求、水位、回绕基准、最后时间戳与全部计数；恢复后的下一次判断必须从原水位继续，不能回到初始值。
12. 空载荷或无法识别的快照返回 ErrBadSnapshot 且现有水位与计数不变；相同输入序列在任何调用顺序下都必须得到同一水位。

硬约束：同一连接上的并发核对只能产生一个水位，不能出现两个报文各自推进（并发/原子）；对端数量受上限约束，超限必须失败关闭且不留半条记录（上限/预算）；重复打开、重复协商与重复报文必须按幂等语义处理，接受计数不得重复增加（幂等/顺序）；水位、回绕基准与计数必须随快照往返，恢复后丢弃的报文仍不得推进水位（快照/恢复）。

请交回回绕前后的水位扩展值、过期时间戳被丢弃后水位保持不变的证据，以及对端数量达到上限时的拒绝计数。

## 运行方式

```bash
go test ./...
```
