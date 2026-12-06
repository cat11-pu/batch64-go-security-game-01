# batch64-go-game-dev-10

模块路径：`gsb/batch64-go-game-dev-10`
包名：`task`
实现文件：`backfill_bot_arbiter.go`
用例目录：`tests/`

## 题面

对局席位缺员后补位机器人的行为与预期不一致：席位刚空出一帧就生成了机器人；真人候选在凭据分段中途到达后凭据被立刻终止，顶替者没有接管机器人当前的站位与比分；续期次数用尽后机器人没有回收，席位也没有重新进入缺员判定；对局结束时未顶替的机器人仍被计入结算。需要在模块 gsb/batch64-go-game-dev-10 的文件 backfill_bot_arbiter.go 中实现包名 task、核心类型 BackfillBotArbiter 的补位机器人仲裁：缺员判定、机器人创建、分段凭据、段边界续期检查、真人顶替、回收与对局结束终止。

公开接口：NewBackfillBotArbiter(cfg BackfillConfig) *BackfillBotArbiter；Config() BackfillConfig；Vacate(seat int, faction string, frame, position, score int) error；JoinCandidate(playerID, faction string, frame int) error；AdvanceFrame(frame int) (FrameReport, error)；Seat(seat int) (SeatInfo, bool)；Bot(botID string) (BotCredential, bool)；EndMatch(frame int) (EndReport, error)；Stats() BackfillStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Vacate 要求席位号为正、阵营标识非空、帧号非负；同一席位已有机器人返回 ErrSeatOccupied，已处于缺员返回 ErrSeatVacant；缺员记录保存离场时的站位与比分。
2. 缺员持续帧数达到 VacancyFrames 后创建一台机器人；机器人继承该席位的阵营、站位与比分，席位占用者变为机器人。
3. 单局创建的机器人总数受 MaxBotsPerMatch 限制；多个席位同帧满足判定时按席位号升序补位，达到上限后其余缺员席位保持空置，已有机器人不受影响。
4. 每台机器人持有一份分段凭据，首段到期帧为创建帧加 SegmentFrames，段号从 1 开始，续期次数从 0 开始。
5. 每帧按帧号严格递增处理，首次结算帧号为 0，不是上一帧加一返回 ErrFrameOrder；段边界在到期帧当帧结算。
6. JoinCandidate 要求玩家标识与阵营标识非空、加入帧非负，重复玩家返回 ErrCandidateExists；段边界先检查同阵营、加入帧不晚于当前帧且尚未上场的真人候选，按加入帧升序、加入帧相同按玩家标识升序选取第一个。
7. 有候选时在段边界顶替：席位占用者变为该玩家、机器人凭据立即终止、席位号保留给顶替者，顶替者接管机器人当前站位与比分。
8. 没有候选时凭据续期一段：续期次数加一、段号加一、到期帧改为当前帧加 SegmentFrames。
9. 续期次数达到 MaxRenewals 后，下一个段边界不再续期并回收机器人，席位重新进入缺员判定，缺员帧数从回收帧重新累计。
10. 段内到达的真人候选只登记，不改变机器人与席位，等到下一段边界再参与检查。
11. 对局结束时终止全部活动机器人凭据并让出对应席位，未顶替的机器人不进入结算；结束请求的帧号不得早于最后结算帧；结束后再请求帧结算或再次结束返回 ErrMatchEnded。
12. 快照保留席位、机器人凭据、候选与当前帧号；Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot 且状态不变。

硬约束：一次顶替必须把真人席位、接管站位与终止凭据作为一次写入，任一步失败则席位保持机器人状态（原子性）；多个真人候选按加入帧与玩家标识全序，同一机器人只被顶替一次且只在段边界发生（顺序）；单局机器人数量、凭据分段帧数与续期次数都受预算限制（上限）。

请交回一次缺员到机器人创建的帧数记录、段边界续期与续期耗尽回收的结论，以及真人候选顶替后的席位占用者与接管站位和比分。

## 运行方式

```bash
go test ./...
```
