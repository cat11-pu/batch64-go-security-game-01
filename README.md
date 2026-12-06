# batch64-go-safety-net-04

模块路径：`gsb/batch64-go-safety-net-04`
包名：`task`
实现文件：`nat_traversal_binding.go`
核心类型：`NatTraversalBinding`
用例目录：`tests/`

## 题面

<!-- PROMPT:BEGIN -->
隧道在两端的地址转换探测后出现双端口并存：一端检测到地址变化后切到浮动端口，另一端仍从原协商端口发送报文；恶意对端伪造一个不含自身端口的探测哈希，也触发了切换；两端同时检测到转换时各自建立了一份浮动端口绑定，同一隧道标识下出现两个入口。切换之后审计日志里隧道的地址对与协商阶段记录的地址对不一致，也无法判断某个端口到底属于哪条隧道，隔离策略因此把正常隧道和伪装隧道放进同一个信任边界。需要在模块 `gsb/batch64-go-safety-net-04` 的文件 `nat_traversal_binding.go` 中实现包名 `task`、核心类型 `NatTraversalBinding` 的地址转换探测与浮动端口绑定：探测哈希覆盖双方地址对、只有检测到转换才切换、浮动端口只承载同一隧道标识的报文。

公开接口：NewNatTraversalBinding(cfg NatConfig) (*NatTraversalBinding, error)；Config() NatConfig；ProbeDigest(local, remote AddressPair) (string, error)；Establish(tunnelID string, local, remote AddressPair) (TunnelBinding, error)；Binding(tunnelID string) (TunnelBinding, bool)；ApplyProbe(tunnelID string, local, remote AddressPair, digest string) (ProbeResult, error)；BindFloating(tunnelID string, port int) (TunnelBinding, error)；Accept(tunnelID string, port int) error；Stats() NatStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 浮动端口区间要求最小端口大于零、最大端口不小于最小端口，否则构造返回 ErrInvalidConfig。
2. 隧道标识与地址都不得为空白；探测中的端口为零时按未知地址处理并拒绝切换。
3. 同一隧道标识只能建立一次，重复建立返回 ErrTunnelExists；未知隧道返回 ErrUnknownTunnel。
4. 探测哈希必须同时覆盖本端与对端地址对的地址和端口，任一项变化都必须得到不同哈希。
5. 收到探测时按对端给出的地址对重新计算哈希；不一致返回 ErrProbeMismatch，保持原协商端口且不记录探测。
6. 地址对与协商阶段记录完全一致时只更新探测结果，不标记已转换，也不得提前建立浮动绑定。
7. 任一端地址对的地址或端口变化且哈希一致时才标记已转换；没有转换时建立浮动端口返回 ErrNoTranslation。
8. 浮动端口必须落在允许区间内且不同于协商端口；越界返回 ErrPortOutOfRange，被其他隧道占用返回 ErrPortInUse。
9. 同一隧道只能有一份浮动端口绑定；绑定成功后 Switched 为真，绑定记录保留探测阶段观察到的地址对与哈希；Stats 分开报告隧道数、探测次数、转换次数、浮动绑定数与报文接受数。
10. 建立浮动端口前只接受协商端口上的报文；未知端口返回 ErrUnknownPort，未知隧道返回 ErrUnknownTunnel。
11. 浮动端口只承载同一隧道标识的报文，其他隧道标识从该端口进入返回 ErrTunnelMismatch。
12. 双方同时检测到转换时只能建立一份浮动端口绑定，重复绑定必须拒绝；绑定后原协商端口的迟到报文必须丢弃，不能双端口并存。

硬约束：同一隧道同一时刻只能建立一份浮动端口绑定，并发绑定必须失败关闭（并发/原子）；地址对、探测哈希、浮动端口与切换标记必须随快照往返，恢复后归属不变（快照/恢复）；探测哈希对双方地址对敏感，地址对未变化不得切换（确定性/顺序）；浮动端口与隧道标识一一对应，越界或占用必须拒绝（上限/预算）。

请交回伪造哈希被拒后的原端口状态、转换检测前后的地址对与哈希对照，以及浮动端口绑定后其他隧道标识被丢弃的次数。
<!-- PROMPT:END -->

## 运行方式

```bash
go test ./...
```
