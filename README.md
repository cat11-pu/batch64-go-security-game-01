# batch64-go-safety-net-03

模块路径：`gsb/batch64-go-safety-net-03`
包名：`task`
实现文件：`route_flap_damper.go`
核心类型：`RouteFlapDamper`
用例目录：`tests/`

## 题面

<!-- PROMPT:BEGIN -->
某边界路由器的路由抑制在链路抖动时失效：同一前缀在同一秒内被撤销两次，惩罚只累计了一次却被当成两次抑制；惩罚越过抑制线后还在继续累加，超过上限后溢出成负值，路由被错误地重新公告；对端会话重置后惩罚记录被清空，抖动立刻回到稳定状态。运维看到的抑制状态与惩罚值对不上，公告计数也在短时间内反复跳变，审计记录里同一条路由的惩罚与是否公告互相矛盾；同一前缀下不同对端的记录还会互相污染，一个对端的抖动把另一个对端也压进抑制，恢复时又一起解除，公告顺序完全不可预测。需要在模块 `gsb/batch64-go-safety-net-03` 的文件 `route_flap_damper.go` 中实现包名 `task`、核心类型 `RouteFlapDamper` 的路由惩罚抑制：按经过时间连续衰减、越过抑制线才停止公告、衰减到复用线以下才恢复公告。

公开接口：NewRouteFlapDamper(cfg DamperConfig) (*RouteFlapDamper, error)；Config() DamperConfig；SetNow(now time.Time)；Observe(prefix, peer string, event FlapEvent) (RouteState, error)；Penalty(prefix, peer string) float64；Suppressed(prefix, peer string) bool；ShouldAnnounce(prefix, peer string) bool；Routes() []RouteStatus；MarkPeerReset(peer string) error；Stats() DamperStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 配置要求 MaxPenalty 大于零、ReuseBelow 大于零且小于 SuppressAbove、SuppressAbove 不超过 MaxPenalty、DecayPerSecond 与 PenaltyPerFlap 都大于零，否则构造返回 ErrInvalidConfig。
2. 前缀、对端标识不得为空白，事件类别必须是撤销、属性变化或公告之一，否则返回 ErrInvalidRequest 且不建立记录。
3. 首次出现的公告事件建立记录但不累加惩罚；撤销与属性变化各累加一个 PenaltyPerFlap。
4. 惩罚按经过时间线性衰减，每秒扣减 DecayPerSecond，最低为零，不得为负。
5. 惩罚达到或越过抑制线时进入抑制，抑制期间 ShouldAnnounce 返回 false；只有衰减到复用线以下才解除抑制。
6. 惩罚落在复用线与抑制线之间时保持当前抑制状态，不得因为低于抑制线就提前恢复公告。
7. 同一前缀同一对端在同一时刻到达的同类事件只累计一次，其余计入合并计数。
8. 不同对端、不同前缀各自维护独立记录，一条路由被抑制不影响另一条。
9. 惩罚值超过上限时必须截断在上限，不能无限累加。
10. 抑制期间收到该路由的更新只能延长或维持抑制，不得提前解除。
11. 对端会话重置不得清空惩罚记录，必须按时间继续衰减。
12. Routes 按前缀、对端排序返回，Stats 与 Routes 在读取前先按当前时钟推进衰减；Stats 分开报告路由数、抑制数、计罚次数、合并次数与对端重置次数。

硬约束：同一前缀同一对端的并发事件只能累计一次惩罚，其余必须计入合并而不是重复计罚（并发/原子）；惩罚值、最后更新时刻、抑制标记与计数必须随快照往返，恢复后按新时钟继续衰减（快照/恢复）；抑制只能由越过抑制线触发、只能由衰减到复用线以下解除（幂等/顺序）；惩罚值上限必须截断而不是回绕（上限/预算）。

请交回连续撤销后的惩罚值与抑制状态、复用线以下的恢复时刻，以及同一时刻并发事件的实际计罚次数。
<!-- PROMPT:END -->

## 运行方式

```bash
go test ./...
```
