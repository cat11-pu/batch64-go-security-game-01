# batch64-go-safety-net-02

模块路径：`gsb/batch64-go-safety-net-02`
包名：`task`
实现文件：`quic_version_negotiation.go`
核心类型：`QuicVersionNegotiation`
用例目录：`tests/`

## 题面

<!-- PROMPT:BEGIN -->
版本协商在连接迁移后出现异常：连接已经选定一个版本，迟到的另一版本报文却被当成新的协商入口，导致同一连接上先后出现两个版本；发起方列表里没有任何共同版本时，服务端默认回退到最新的支持版本，而不是返回版本协商报文；保留版本被当作普通版本承载了应用数据；连接迁移后旧版本报文还能穿过绑定检查，版本计数与实际报文数量对不上，排障时只能看到两个互相矛盾的已选版本。这些问题让审计时无法确认某条报文究竟属于哪个版本，也让认证与策略检查落在错误的版本语义上。需要在模块 `gsb/batch64-go-safety-net-02` 的文件 `quic_version_negotiation.go` 中实现包名 `task`、核心类型 `QuicVersionNegotiation` 的版本协商表：按服务端偏好求交、把版本绑定到连接、拒绝保留版本承载数据，并让版本协商报文在任何绑定下都能解析。

公开接口：NewQuicVersionNegotiation(cfg VersionConfig) (*QuicVersionNegotiation, error)；Config() VersionConfig；SupportedVersions() []uint32；ReservedVersions() []uint32；IsReserved(version uint32) bool；Negotiate(connID string, offered []uint32) (VersionDecision, error)；Selected(connID string) (uint32, bool)；AcceptPacket(connID string, version uint32, kind PacketKind) error；AcceptApplication(connID string, version uint32) error；Stats() VersionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 支持版本集合不得为空；支持集合与保留集合都不得含重复项或零版本；两者不得相交，否则构造返回 ErrInvalidConfig。
2. 配置与版本列表在返回时必须复制，调用方修改返回值不得改变内部偏好顺序。
3. 连接标识与发起方版本列表都不得为空白；空白返回 ErrInvalidRequest，不建立绑定。
4. 只能从双方共同支持的版本中选择；交集为空时返回版本协商报文，列出服务端支持版本，不得回退到默认版本，也不得建立绑定。
5. 选择结果按服务端支持列表的顺序决定，发起方列表的顺序不参与偏好。
6. 一个连接一旦绑定版本，后续协商请求返回 ErrConnectionBound；切换版本必须使用新的连接标识。
7. 绑定后只接受与绑定版本相同的应用或握手报文；版本不同返回 ErrVersionMismatch 并计入丢弃计数。
8. 保留版本不得承载应用或握手数据，收到即按版本不符丢弃。
9. 版本协商报文本身不受绑定规则限制，可在任何版本下解析。
10. 发起方重复列出同一版本时只计一次，不得影响偏好顺序。
11. 连接绑定后收到旧版本的迟到报文必须丢弃，不能触发第二次协商。
12. Stats 中 Connections 为已绑定连接数，Negotiations 为成功协商次数，Rejected 为返回版本协商报文或丢弃报文的次数，Accepted 为按绑定版本接受的报文数。

硬约束：同一连接上的并发协商只能成功绑定一次，其余请求必须失败关闭（并发/原子）；支持集合、保留集合、绑定关系与计数必须随快照往返，恢复后已选版本不得改变（快照/恢复）；绑定版本只增不改，切换必须新建连接（幂等/顺序）；协商报文与数据报文分开计数，被丢弃的报文不得计入已接受。

请交回交集为空时的应答版本列表、同一连接再次协商的错误分类，以及快照恢复后各连接的已选版本。
<!-- PROMPT:END -->

## 运行方式

```bash
go test ./...
```
