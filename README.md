# batch64-go-game-dev-05

模块路径：`gsb/batch64-go-game-dev-05`
包名：`task`
实现文件：`testimony_contradiction_judge.go`
用例目录：`tests/`

## 题面

质询过程中出现两类错误：出示矛盾键不匹配的证据后，该证据从可用列表里消失，后续正确条目反而无法指认；连续失误达到上限后，之前已经改写过的条目没有回到进入时的状态；作废后重新开始质询时，已用证据与改写状态仍然残留。需要在模块 gsb/batch64-go-game-dev-05 的文件 testimony_contradiction_judge.go 中实现包名 task、核心类型 TestimonyContradictionJudge 的证词与证据判定，覆盖证词装载、证据登记、质询开始、逐帧指认、失误预算与状态快照。

公开接口：NewTestimonyContradictionJudge(cfg TestimonyConfig) *TestimonyContradictionJudge；Config() TestimonyConfig；LoadTestimony(entries []EntrySpec) error；RegisterEvidence(evidenceID, contradictionKey string) error；BeginSession() error；Submit(frame int, requests []PresentRequest) (FrameReport, error)；Entry(entryID string) (EntryState, bool)；Entries() []EntryState；Mistakes() int；EvidenceAvailable(evidenceID string) (bool, error)；Status() SessionStatus；Stats() JudgeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 证词条目按登记顺序组成，条目标识与断言键非空且不可重复；空证词、条目数量超过预算或重复条目返回 ErrInvalidRequest，条目顺序即解锁顺序，装载后不可重排。
2. 证据标识与矛盾键非空且不可重复；重复登记返回 ErrEvidenceExists，未登记证据返回 ErrEvidenceNotFound。
3. 质询开始前必须已装载证词；未开始时提交返回 ErrNoSession，已开始再次开始返回 ErrSessionActive。
4. 只有已解锁条目可以被指认，首条在开始时解锁，后续条目在前一条改写后解锁；未解锁条目提交视为未成立且不累计失误。
5. 指认成立要求证据矛盾键与条目断言键相同；成立时同一步消耗证据、把条目替换为改写版本并解锁其后继条目。
6. 指认不成立只累计一次失误，不消耗证据也不改写条目，该证据仍可在后续条目继续使用；失误未达上限时质询继续。
7. 失误达到上限时本次质询作废，条目、证据使用记录与失误计数一起恢复到进入时快照，之后任何提交返回 ErrSessionVoided。
8. 同一证据在一次质询中只能成立一次，再次出示返回未成立并标记证据已用；已改写条目不能再次指认。
9. 提交按帧组织，帧号不得小于上次帧号，否则返回 ErrFrameOrder；同一帧内请求按编号升序结算，编号重复的请求只结算一次，同一帧对同一条目提交多次时只按编号较小者结算。
10. 全部条目改写完成后质询结束并保留全部改写，之后提交返回 ErrSessionCompleted；报告返回每次请求的匹配、失误、改写、解锁与作废结论，结果顺序与编号升序一致，被忽略的请求也要保留计数。
11. 快照保留证词条目、改写与解锁状态、证据登记、已消耗证据、失误计数与质询状态；恢复不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次成立的指认必须同时消耗证据、改写条目并解锁后继条目，任一步失败则整次指认不生效（原子性）；同一指认编号只结算一次，条目只能按顺序质询，未解锁条目不可指认（幂等与顺序）；单场失误上限、单证据使用次数与证词条目数量都受配置约束（上限与预算）；质询状态迁移只由开始、指认与作废驱动（确定性）。

请交回每次指认的匹配结论、失误累计与作废后恢复的条目状态。

## 运行方式

```bash
go test ./...
```
