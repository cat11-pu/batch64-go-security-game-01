# batch64-go-game-dev-07

模块路径：`gsb/batch64-go-game-dev-07`
包名：`task`
实现文件：`rumor_diffusion_tracker.go`
用例目录：`tests/`

## 题面

世界里的传闻在不该停的时候停了、在该断的时候还在传：某条消息经过两跳后可信度已经低于下限，却仍被第三个 NPC 继续转述；同一个 NPC 先后从两条关系边听到同一条传闻，展示的来源却停留在更早的一条；玩家从末位听闻者往回追溯时，链条在中间断开，跳数与实际转述次数对不上。需要在模块 gsb/batch64-go-game-dev-07 的文件 rumor_diffusion_tracker.go 中实现包名 task、核心类型 RumorDiffusionTracker 的传闻扩散追踪：关系边登记、逐跳折减、可信度阈值、覆盖规则、源头追溯与辟谣清除。

公开接口：NewRumorDiffusionTracker(cfg RumorConfig) *RumorDiffusionTracker；Config() RumorConfig；AddNpc(npc string) error；AddRelation(from, to string) error；Originate(rumorID, source string, credibility int) error；Retell(retelling Retelling) (Hearer, error)；ApplyFrame(retellings []Retelling) (FrameReport, error)；Hearer(rumorID, npc string) (Hearer, bool)；Hearers(rumorID string) []Hearer；Trace(rumorID, npc string) (TraceResult, error)；Debunk(rumorID string) error；Stats() DiffusionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. NPC 标识必须非空且不可重复，重复登记返回 ErrNpcExists；关系边要求两端都已登记且不能自指，重复边返回 ErrRelationExists。
2. 传闻标识与源头标识必须非空，源头必须已登记，重复传闻返回 ErrRumorExists；初始可信度低于 MinCredibility 返回 ErrCredibilityLow 且不创建传闻。
3. 创建成功后源头成为听闻者，跳数为 0、转述序号为 0、来源标记为空。
4. 一次转述要求发送方已持有该传闻（否则 ErrNotHeard）、接收方已登记（否则 ErrNpcNotFound）、关系边从发送方指向接收方（否则 ErrRelationNotFound）。
5. 接收方可信度等于发送方可信度乘以 DecayPercent 再整除 100；跳数等于发送方跳数加一；超过 MaxHops 返回 ErrHopBudget，整次转述不生效。
6. 折减后的可信度低于 MinCredibility 时不再产生新听闻者，返回 ErrCredibilityLow，已有听闻者不受影响。
7. 同一帧的多条转述按转述序号升序处理，序号相同按发送方、接收方标识升序；同一传闻在同一帧内对同一接收者只保留序号最大的一条，其余整次不生效。
8. 跨帧时，接收者已持有该传闻且新序号不大于旧序号返回 ErrStaleRetelling；新序号更大则整条覆盖可信度、跳数与来源标记。
9. 每个 NPC 同时保留的传闻条数受 MaxRumorsPerNpc 限制，新增一条会超限时返回 ErrNpcRumorBudget 且不写入。
10. Trace 从指定听闻者出发沿来源标记逐跳回走，返回从源头到该听闻者的路径；跳数等于路径长度减一，路径首项必须是传闻源头。
11. 辟谣清除该传闻除源头外的全部听闻者并标记传闻已辟谣；此后新的转述返回 ErrRumorDebunked，被清除的非源头听闻者再追溯返回 ErrNotHeard；重复辟谣视为成功，未知传闻返回 ErrRumorNotFound。
12. 快照保留 NPC、关系边、传闻、听闻者与辟谣标记；Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot 且状态不变。

硬约束：一次转述必须把接收者条目与可信度作为一次写入，接收者在本帧已接收则整次转述不生效（原子性）；同一帧按转述序号升序、同一接收者保留序号最大的一条，跨帧的旧序号不得覆盖新序号（顺序与幂等）；传播跳数、可信度下限与每个 NPC 的传闻条数都受预算限制（上限）。

请交回一条三跳传闻的逐跳可信度与跳数、同帧两条转述落到同一接收者后的最终条目，以及从末位听闻者追溯得到的源头与路径。

## 运行方式

```bash
go test ./...
```
