# batch64-go-safety-net-14

模块路径：`gsb/batch64-go-safety-net-14`
包名：`task`
实现文件：`dns_stream_frame_guard.go`
用例目录：`tests/`

## 题面

流式会话上，长度前缀声明得比实际消息短，读取方却按整个缓冲区解析；超长消息把内存吃到上限，连接断开时半条消息仍占着预算；标识与未完成请求不匹配的答复被当成正常结果交付。审计记录里，这些连接在关闭前都没有留下消息边界的证据。范围是 gsb/batch64-go-safety-net-14 的 dns_stream_frame_guard.go，包名 task，核心类型 DnsStreamFrameGuard，负责连接读取状态、两字节长度前缀、消息边界累计、答复核对和缓冲预算。

公开接口：NewDnsStreamFrameGuard(cfg FrameConfig) *DnsStreamFrameGuard；Config() FrameConfig；OpenConn(connID string) error；ExpectResponse(connID string, id uint16, questionName string, questionType uint16) error；Feed(connID string, chunk []byte) ([]Frame, error)；State(connID string) (ConnState, error)；PendingBytes(connID string) (int, error)；BufferTotal() int；CloseConn(connID string) error；Stats() FrameStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接标识不能为空，重复打开返回 ErrConnExists；未知连接返回 ErrConnNotFound；已关闭连接上的读取返回 ErrConnClosed；关闭已关闭连接视为成功。
2. 消息体布局固定为标识两字节、问题数两字节、问题名长度一字节、问题名若干字节、问题类型两字节、其余为负载；问题数不是一必须按畸形消息关闭连接。
3. 长度前缀为两字节大端，只表示消息体字节数，不含前缀；声明长度低于协议最小值或配置下限时关闭连接并返回 ErrMessageTooSmall，且不为其保留任何缓冲。
4. 声明长度超过 MaxMessageBytes 时立即关闭连接并返回 ErrMessageTooLarge，不扩容、不读取后续字节，也没有半条消息残留。
5. 读取方只按声明长度累计消息体，累计未达长度时不解析、不交付，只更新连接状态和待处理字节数；达到长度后才完整校验问题段与标识。
6. 同一连接可以连续承载多条消息；一次输入里包含多条完整消息时按到达顺序逐条交付，交付序号从一递增，连接回到空闲状态等待下一个前缀。
7. 每条答复的标识和问题段必须匹配该连接上尚未完成的请求；标识未知、问题名或问题类型不符时丢弃整条消息、关闭连接并返回 ErrResponseMismatch。
8. 每个连接的未完成请求数受 MaxMessagesPerConn 限制，重复登记同一标识返回 ErrInvalidRequest；答复交付后释放一个未完成名额。
9. 缓冲总量受 MaxBufferedBytes 限制；追加数据会超过总量时只关闭当前连接、丢弃其未完成缓冲并返回 ErrBufferBudget，其他连接不受影响。
10. 问题名长度必须与声明长度一致，问题名按小写并去掉末尾点后与登记值比较；长度自相矛盾按畸形消息关闭连接。
11. CloseConn 丢弃该连接的半条消息并释放其缓冲，同时清理未完成请求；之后 State 报告关闭，PendingBytes 返回零。
12. 快照保留连接状态、未完成缓冲、登记请求和交付序号；恢复后可以继续从半条消息处累计并交付，格式不符返回 ErrBadSnapshot 且现有状态不变。

硬约束：长度前缀推进与缓冲归属必须在同一步完成，预算记账不得出现负数；长度校验必须先于缓冲扩容；单条消息字节、连接未完成请求数和缓冲总量都必须封顶并失败关闭；同一连接的消息必须按声明长度和到达顺序交付，不得提前解析。

请交回超长前缀被拒后的缓冲总量、答复不匹配时整条消息的丢弃结果，以及分片到达时待处理字节数的变化。

## 运行方式

```bash
go test ./...
```
