# batch64-go-game-dev-18

模块路径：`gsb/batch64-go-game-dev-18`
包名：`task`
实现文件：`think_budget_stagger.go`
用例目录：`tests/`

## 题面

大量 AI 在同一帧同时思考，单帧耗时忽高忽低；有的单位长时间轮不到思考，有的单位在受击后仍要等到下一个思考点才反应；思考预算耗尽时候选被直接丢弃，单位从此不再思考；紧急事件与普通思考混在一起计数，帧耗时无法预估。需要在模块 gsb/batch64-go-game-dev-18 的文件 think_budget_stagger.go 中，以包名 task 实现核心类型 ThinkBudgetStagger，负责思考相位、单帧普通预算、紧急抢占与相位重置。

公开接口：NewThinkBudgetStagger(cfg ThinkConfig) (*ThinkBudgetStagger, error)；Config() ThinkConfig；RegisterUnit(unitID string, frame int) (int, error)；UnregisterUnit(unitID string) error；PhaseOf(unitID string) int；NextCandidate(unitID string) (int, bool)；Tick(frame int, urgent []UrgentEvent) (ThinkResult, error)；Pending() []DeferredThink；Stats() ThinkStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 相位周期、单帧普通预算与单帧紧急预算都必须至少为一；不合法返回 ErrInvalidConfig，合法配置可用 Config 原样取回。
2. PhaseOf 对同一标识永远返回相同的相位值，相位落在零到周期减一之间；空标识返回负一；不同标识允许相位相同。
3. RegisterUnit 要求标识非空，空标识返回 ErrInvalidRequest，重复登记返回 ErrDuplicateUnit；登记帧不得小于最后推进帧，否则返回 ErrFrameOrder；返回值为严格大于登记帧且满足相位条件的最小帧。
4. NextCandidate 返回单位下一次候选帧，未登记或已注销时返回 false；注销后其相位计算仍可进行，但不再进入候选。
5. 候选帧由帧号对周期取余是否等于相位决定；Tick 推进的帧号必须严格大于上一次推进帧，否则返回 ErrFrameOrder 且不改变任何状态。
6. 每次 Tick 先归集所有候选帧不大于当前帧的单位，按原候选帧、相位、标识的全序排列；已经顺延的候选保留其原始候选帧，不按顺延后的帧重新排序。
7. 普通预算内按上述全序结算候选，决策写入结果并清零该单位的顺延记录，下次候选帧推进到当前帧之后的下一个相位帧。
8. 超出普通预算的候选进入顺延记录，不丢失、不改变原始候选帧；顺延记录在后续帧继续参与预算竞争，直到被结算或单位被注销。
9. 紧急事件必须属于已登记单位，任一事件指向未登记单位时整次推进返回 ErrUnknownUnit，普通候选与紧急候选都不结算。
10. 紧急事件按单位标识升序处理，数量不超过紧急预算的部分立即决策，超出部分进入丢弃列表；紧急决策不占用普通预算，也不改变顺延记录。
11. 紧急决策完成后单位相位重置，下次候选帧推进到当前帧之后的下一个相位帧；未发生紧急事件的单位相位保持不变。
12. 快照保存登记单位、相位、下次候选帧、顺延记录与累计计数；恢复后相位与候选帧必须延续，不得重新起算；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次 Tick 同时写入决策、顺延记录与下次候选帧，任一校验失败则整帧不结算（原子性）；候选按原候选帧与标识全序，顺延不改变既有顺序（顺序/幂等）；相位周期、单帧普通预算、单帧紧急预算都是硬上限，超出必须进入顺延或丢弃列表（上限/预算）；相位只由标识与周期决定，同一帧输入在任何调用顺序下结果一致（确定性/帧序）。

请交回同一帧候选超出普通预算后的结算与顺延名单、紧急事件发生帧与下一次候选帧，以及快照恢复后的顺延条数。

## 运行方式

```bash
go test ./...
```
