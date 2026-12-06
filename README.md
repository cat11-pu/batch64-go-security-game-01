# batch64-go-game-render-04

模块路径：`gsb/batch64-go-game-render-04`
包名：`task`
实现文件：`light_importance_cdf_sampler.go`
用例目录：`tests/`

## 题面

直接光采样在光源功率调整后出现两类问题：采样结果仍按旧权重分布，新增光源拿不到任何样本；重建中途被读取时，前缀表的总权重与最后一段前缀对不上，二分定位落到空档。范围是 gsb/batch64-go-game-render-04 的 light_importance_cdf_sampler.go，包名 task，核心类型 LightImportanceCdfSampler，负责整数权重、前缀累积、分层采样、整表替换与预算控制。

公开接口：NewLightImportanceCdfSampler(cfg CdfConfig) *LightImportanceCdfSampler；Config() CdfConfig；UpsertLight(id string, power float64) error；RemoveLight(id string) error；Lights() []CdfEntry；TotalWeight() int64；Generation() int；Rebuild() error；Sample(seq int64) (CdfSample, error)；BeginFrame()；Stats() CdfStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset() error。

需要落地的行为：
1. 光源标识非空且唯一；功率必须是有限非负数，否则返回 ErrInvalidRequest；新登记与功率改变都先把功率换算成非负整数权重。
2. 权重取整后为零的光源不进入前缀表，也不占分层份额；前缀表只包含正权重光源，并按光源标识升序排列。
3. 前缀严格递增，总权重等于最后一段前缀；总权重为零时所有采样返回空光源，不除零，也不回退到首个光源。
4. 光源新增、移除或功率改变使已提交前缀表与已发出的分层序号整体失效；失效后到重建成功之前，任何采样都返回空光源且不推进序号。
5. 功率改变但取整后权重不变时不使前缀表失效，也不重置已发出的序号。
6. Rebuild 先在临时结构上完整构建新表，再整表替换；重建期间采样方要么看到旧表要么看到新表，不出现前缀与总权重不一致的中间态。
7. 单次重建的正权重光源数超过 MaxLightsPerRebuild 时返回 ErrRebuildBudget，旧表保留但标记失效，采样返回空光源；移除光源后再次重建可以恢复。
8. Sample 的请求序号必须从零开始逐次加一；跳号或回退返回 ErrSequence，且不改变任何计数。
9. 层号等于请求序号对 Layers 取余；层内偏移由请求序号派生，落在零到总权重之间，并二分定位到前缀区间覆盖该偏移的光源。
10. 单帧请求数受 MaxRequestsPerFrame 限制；超预算请求返回空光源、计入拒绝数且不推进已发出序号，BeginFrame 重置帧计数。
11. 成功重建后代数加一、已发出序号归零、失效标记清除；快照包含光源表、前缀表、代数、已发出序号、帧计数与失效标记，恢复后下一请求接着原序号继续。
12. Restore 空载荷或损坏载荷返回 ErrBadSnapshot 且当前状态不变；Reset 清空光源、前缀表与统计并把代数归零。

硬约束：同一光源表与同一请求序号必须产生逐请求相同的光源归属，不依赖调用顺序（确定性/顺序）；单次重建的光源数与单帧请求数各有硬上限，超预算请求返回空光源且不推进分层序号（上限/预算）；新前缀表整表替换，采样方要么看到旧表要么看到新表，不出现前缀与总权重不一致的中间态（原子性）；光源表、前缀表、代数、已发出序号与失效标记必须随快照往返，恢复后序列从原值继续（快照/恢复）。

请交回两个光源在固定请求数下的命中分布、失效与重建前后的采样序列、超预算请求的拒绝计数，以及一次快照往返后下一请求的光源归属。

## 运行方式

```bash
go test ./...
```
