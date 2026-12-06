# batch64-go-safety-other-03

模块路径：`gsb/batch64-go-safety-other-03`
包名：`task`
实现文件：`secure_aggregation_mask_registry.go`
用例目录：`tests/`

## 题面

安全聚合轮次在参与者集合变化后留下掩码残差：第一名参与者上传掩码后又有新人登记，汇总结果带着无法相消的掩码；掉线者未交出成对种子，服务端仍返回部分聚合；重复上传让提交计数与掩码对不上，关闭后迟到的上传还被接收。需要在模块 gsb/batch64-go-safety-other-03 的文件 secure_aggregation_mask_registry.go 中实现包名 task、核心类型 SecureAggregationMaskRegistry 的掩码登记组件，把参与者集合、成对种子、掩码上传与掉线剔除收进同一条轮次状态机。

公开接口：NewSecureAggregationMaskRegistry(cfg AggregationConfig) *SecureAggregationMaskRegistry；Config() AggregationConfig；OpenRound(roundID string, dimension int) error；Register(roundID, participantID string) error；PairSeed(roundID, participantA, participantB string) ([]byte, error)；MaskVector(roundID, participantID string, local []int64) ([]int64, error)；Submit(roundID, participantID string, masked []int64) error；MarkDropout(roundID, participantID string) error；SubmitDropoutSeed(roundID, survivorID, droppedID string, seed []byte) error；Aggregate(roundID string) ([]int64, error)；RoundInfo(roundID string) (AggregationRound, bool)；Stats() AggregationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 轮次标识非空，维度为正且不超过 MaxDimension；重复开启 ErrRoundExists，未知轮次操作 ErrRoundNotFound。
2. 参与者标识非空且轮次内唯一；重复 ErrParticipantExists，超过 MaxParticipants ErrParticipantLimit。
3. 参与者集合在首次生成掩码或首次上传时冻结；冻结之后的新登记返回 ErrRoundClosed，冻结之前登记的所有参与者都必须进入成对掩码计算。
4. 任意两名参与者按轮次与双方标识确定性派生成对种子；交换顺序得到同一种子；不得与自己配对；未登记参与者 ErrParticipantNotFound。
5. 本地向量长度必须与轮次维度一致，否则 ErrInvalidVector，且不改变轮次状态；拒绝的请求不得冻结参与者集合。
6. 每名参与者对每个对端只叠加一次，按标识顺序决定加入还是减去；全员上传时成对掩码必须精确相消，聚合结果等于各本地向量之和。
7. 上传的掩码向量长度必须与轮次维度一致；同一参与者重复上传不得改变已存储内容或提交计数，轮次也不得因此提前关闭。
8. 掉线只能在聚合前标记，只作用于尚未上传的参与者；已上传者不得标记掉线，重复标记返回 ErrInvalidRequest，掉线数超过 MaxDropouts 返回 ErrDropoutLimit。
9. 聚合前必须确认每名参与者都已上传或已标记掉线，否则返回 ErrRoundIncomplete 且不返回部分聚合。
10. 每名掉线者必须由每一名存活者交出其成对种子，服务端按种子剔除两侧掩码；种子不符返回 ErrSeedMismatch；任一存活者缺种子返回 ErrDropoutUnrecoverable，整轮中止。
11. 掉线者与存活者合谋时，种子只能用于剔除成对掩码，不得还原单个本地向量；聚合成功后轮次关闭，结果只按轮次保存，关闭后的上传与登记返回 ErrRoundClosed。
12. 中止的轮次不得再次聚合，违规聚合返回 ErrRoundClosed；参与者数、维度与掉线数都必须封顶；统计与审计口径给出轮次数、开启中、掩码中、已聚合、已中止与累计提交数；快照保留配置、轮次、参与者、掩码、种子、结果与计数，恢复拒绝空载荷或损坏载荷并保持原状态。

硬约束：参与者集合的快照与成对种子必须在同一步绑定，冻结后不得再加入（原子性）；掉线剔除策略必须先于聚合执行，缺少种子时整轮中止而不是返回部分结果（顺序）；参与者数、向量维度与掉线数都必须封顶，超出时失败关闭（上限/预算）；轮次状态、掩码、种子与结果必须随快照往返，恢复后不得复活已中止轮次（快照/恢复）。

验收：交回全员上传后的聚合向量与本地向量之和、掉线者可恢复与不可恢复两种结论、冻结参与者集合后的登记拒绝结果，以及快照往返后的轮次状态与聚合结果；随附检查要全绿，不许改检查，也不许按固定输入写死；实现只允许使用标准库，并发登记与快照往返请自行回归。

## 运行方式

```bash
go test ./...
```
