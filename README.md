# batch64-go-safety-net-12

模块路径：`gsb/batch64-go-safety-net-12`
包名：`task`
实现文件：`ftp_data_channel_binder.go`
用例目录：`tests/`

## 题面

控制连接进入被动模式后，数据端点被两个传输共用，来源不符的连接仍被接受，传输结束的端口没有回到端点池；主动模式还接受指向第三台主机的目标，实际连出去的方向与控制连接对端不一致。审计事件里，这些连接都被记为认证成功，但端口归属和会话范围对不上。范围是 gsb/batch64-go-safety-net-12 的 ftp_data_channel_binder.go，包名 task，核心类型 FtpDataChannelBinder，负责控制连接认证、被动端点预留、对端地址绑定、数据连接准入和释放。

公开接口：NewFtpDataChannelBinder(cfg BinderConfig) *FtpDataChannelBinder；Config() BinderConfig；Step() uint64；Advance(steps uint64) uint64；OpenControl(controlID, peerHost string) error；Authenticate(controlID string) error；PassiveReserve(controlID string) (Reservation, error)；AcceptData(conn DataConn) (Reservation, error)；ActiveTarget(controlID, targetHost string, targetPort int) (Endpoint, error)；FinishTransfer(controlID, reservationID string) (TransferInfo, error)；CloseControl(controlID string) error；Lookup(reservationID string) (Reservation, bool)；Stats() BinderStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 控制标识与对端地址都必须非空；重复打开返回 ErrControlExists，未知控制返回 ErrControlNotFound；关闭已关闭的控制视为成功，从未打开的控制返回 ErrControlNotFound。
2. 只有通过凭据校验的控制连接才能预留被动端点或设置主动目标，否则返回 ErrNotAuthenticated；认证是会话级状态，关闭控制后失效。
3. 被动预留从端点池分配唯一端口，记录控制连接、对端地址、预留代际和到期步；到期步等于当前步加 ExpireSteps；同一控制每次预留代际加一。
4. 每个控制的活动预留数受 MaxReservationsPerControl 限制，端点池大小受 MaxEndpoints 限制；超限分别返回 ErrReservationLimit 与 ErrPoolExhausted，且不占用端口。
5. 数据连接必须来自控制连接对端地址；来源不符返回 ErrPeerMismatch，预留保持未使用，端口不释放。
6. 每个预留只接受一条数据连接；第二条返回 ErrReservationUsed，预留不被重复占用，也不退回未使用状态。
7. 数据连接的字节数为负返回 ErrInvalidRequest，超过 MaxTransferBytes 返回 ErrTransferLimit；两种拒绝都不消耗预留，端口继续保留。
8. 控制关闭、传输完成或预留到期都会释放端点并让旧预留标识失效；此后 Lookup 返回 false，任何针对旧标识的准入都返回 ErrReservationNotFound。
9. Advance 只推进逻辑步；预留是否到期在每次准入、查询、预留和统计时按当前步判定并即时释放，不能依赖调用方先推进步。
10. FinishTransfer 只接受已建立的传输，返回控制、预留、字节数与结束步；未建立传输的预留返回 ErrReservationNotFound。
11. 主动模式的目标地址必须与控制连接对端一致，端口在一到六五五三五之间；地址不一致返回 ErrPeerMismatch 且不产生目标，端口越界返回 ErrInvalidRequest。
12. 快照保留逻辑步、控制认证与关闭状态、活动预留、代际计数和端点占用；恢复后旧预留标识仍按原代际生效，格式不符返回 ErrBadSnapshot 且现有状态不变。

硬约束：端点占用、对端地址登记与预留激活必须在同一步完成；来源核对必须先于数据读取与字节计数；每个控制的预留数、端点池大小和单次传输字节都必须封顶并失败关闭；关闭、完成与到期对同一预留的释放必须幂等，重复释放不得把端口再次借出。

请交回来源不符时预留仍可用的证据、主动目标被拒后的端点占用情况，以及关闭控制后旧预留标识的准入结果。

## 运行方式

```bash
go test ./...
```
