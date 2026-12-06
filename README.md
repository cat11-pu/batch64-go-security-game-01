# batch64-go-safety-net-01

模块路径：`gsb/batch64-go-safety-net-01`
包名：`task`
实现文件：`wpa_fourway_guard.go`
核心类型：`WpaFourwayGuard`
用例目录：`tests/`

## 题面

<!-- PROMPT:BEGIN -->
某无线接入点的四步握手在弱信号下反复出现同一现象：第三步的成对密钥被安装两次，第二次安装把已经解密的会话流量打回未加密状态；重复的第三步消息还能让已完成的握手回到半开状态；成对密钥安装失败时，组密钥的安装又把成对密钥一并清掉。设备在重连风暴里还会接受重放计数回退的旧消息，导致认证方随机数与请求方随机数对应不上。这些问题叠加后，完成标记与密钥安装标记不再可信，排查时无法判断某条消息究竟被接受还是被丢弃。需要在模块 `gsb/batch64-go-safety-net-01` 的文件 `wpa_fourway_guard.go` 中实现包名 `task`、核心类型 `WpaFourwayGuard` 的握手防护：按消息顺序推进状态、校验双方随机数、严格递增重放计数、只安装一次成对密钥，并把组密钥作为独立步骤安装。

公开接口：NewWpaFourwayGuard() *WpaFourwayGuard；Start(authenticatorNonce string, replay uint64) error；AcceptSupplicantNonce(supplicantNonce string, replay uint64) error；InstallPairwise(keyMaterial string, replay uint64) (InstallOutcome, error)；Complete(replay uint64) error；InstallGroupKey(keyMaterial string) error；State() FourwayState；PairwiseInstalled() bool；GroupKeyInstalled() bool；InstallCount() int；LastReplay() uint64；Dropped() int；Stats() FourwayStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

行为与边界：
1. 认证方随机数与请求方随机数都不得为空白；空白消息返回 ErrInvalidMessage，不推进状态。
2. 第一条消息的重放计数必须大于零，之后每条被接受的消息都必须严格大于上一条；相等或回退返回 ErrReplayCounter。
3. 消息必须按第一步、第二步、第三步、第四步推进；跳过或倒序返回 ErrUnexpectedStep，且不改变状态与最后计数。
4. 第三步要求先收到双方随机数；缺少任一方随机数时返回 ErrUnexpectedStep，不得安装任何密钥。
5. 成对密钥材料不得为空白；空白材料返回 ErrInvalidMessage，安装计数保持为零。
6. 第三步成功后返回应回给对端的第四步，成对密钥安装计数为一，状态转入成对密钥已安装。
7. 第四步只能在本端已安装成对密钥后接受；成功后转入完成状态，并记录该步的重放计数。
8. 组密钥只能在成对密钥安装后安装；提前安装返回 ErrUnexpectedStep，空白组密钥返回 ErrGroupKeyRejected。
9. 每次被拒绝的消息都计入丢弃计数；已接受的消息计入接受计数；Stats 分开报告接受数、丢弃数、成对安装数与组密钥安装数，两个计数都随快照往返；Reset 清空随机数、重放计数、安装标记与全部计数，回到未开始。
10. 第一步消息重放不得重置已推进的状态，只能按重放计数丢弃。
11. 第三步消息再次到达时若已安装密钥必须只回第四步，不能重新安装。
12. 组密钥与成对密钥必须分开安装，组密钥失败不得回滚成对密钥。

硬约束：同一时刻到达的多个第三步消息只能完成一次安装，其余按重放计数丢弃（并发/原子）；随机数、重放计数、安装标记与两个计数器必须随快照往返，恢复后的下一次安装不得回到零（快照/恢复）；重放计数只增不减，乱序消息不得推进状态（幂等/顺序）；安装次数与组密钥安装次数分离计数，成对密钥安装上限为一（上限/预算）。

请交回第三步重复到达前后的安装计数、完成状态，以及重放计数回退时被丢弃的消息数量。
<!-- PROMPT:END -->

## 运行方式

```bash
go test ./...
```
