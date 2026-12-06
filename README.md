# batch64-go-game-dev-20

模块路径：`gsb/batch64-go-game-dev-20`
包名：`task`
实现文件：`pause_vote_arbiter.go`
用例目录：`tests/`

## 题面

对局暂停由任一对端单方面发起后立刻生效，其余对端并不知情；恢复时只要发起者确认就重新开帧，正在提交输入的对端被丢弃；每局暂停次数没有上限，单次暂停可以无限延长；投票窗口内重复发起会不断重置窗口，暂停请求号也被重复计数。需要在模块 gsb/batch64-go-game-dev-20 的文件 pause_vote_arbiter.go 中，以包名 task 实现核心类型 PauseVoteArbiter，负责暂停投票、帧门开关、输入保留、恢复倒计时与暂停预算。

公开接口：NewPauseVoteArbiter(cfg PauseConfig) (*PauseVoteArbiter, error)；Config() PauseConfig；SetOnline(peerIDs []string) error；BeginRequest(requestID int, initiator string, frame int) (PauseRequest, error)；Vote(requestID int, peerID string, frame int) error；Advance(frame int) (PauseStatus, error)；ConfirmResume(peerID string) error；SubmitInput(peerID string, value int) error；Inputs() []int；Status() PauseStatus；Stats() PauseStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 投票窗口、同意门槛、恢复倒计时、每局暂停次数与单次暂停帧数都必须至少为一；不合法返回 ErrInvalidConfig，合法配置可用 Config 原样取回。
2. SetOnline 要求名单非空、没有空标识与重复标识，且同意门槛不超过在线人数；不合法返回 ErrInvalidRoster，合法名单替换后立即生效。
3. BeginRequest 要求请求号为正、发起者在线、帧号不小于最后推进帧；发起者不在线返回 ErrUnknownPeer，帧号回退返回 ErrFrameOrder，请求号非法返回 ErrInvalidRequest。
4. 对局运行中发起请求后进入投票状态，截止帧为发起帧加投票窗口，帧门保持开放；同一请求号在投票窗口内重复发起合并到现有请求，不新增请求也不重置截止帧。
5. Vote 只接受当前投票请求、在线对端且帧号不晚于截止帧的票；请求号不匹配返回 ErrUnknownRequest，对端不在线返回 ErrUnknownPeer，晚于截止帧返回 ErrVoteClosed。
6. 同一对端对同一请求只计一票，重复投票视为成功但不增加票数；不同请求号的票不得混入当前请求。
7. 在线同意票达到门槛时暂停立即生效：帧门关闭、请求转为已暂停、每局暂停次数加一，暂停剩余帧数设为单次暂停上限。
8. 暂停剩余帧数随推进扣减，扣到零后进入恢复阶段并设置恢复倒计时；暂停次数或单次帧数用尽时，新的暂停请求直接返回 ErrPauseBudget，不进入投票。
9. 恢复阶段再次发起暂停直接返回 ErrResumeInProgress，不进入投票；对端不在线时提交输入返回 ErrUnknownPeer。
10. 已暂停与恢复阶段接受在线对端提交输入并按提交顺序保留，帧门保持关闭；对局运行或投票阶段提交输入返回 ErrNotPaused，倒计时只在恢复阶段扣减，一次推进最多跨越一个阶段，剩余帧数与倒计时都不为负。
11. 恢复阶段每个在线对端各确认一次，重复确认视为成功；全部在线对端确认且倒计时归零后恢复运行、帧门重新开放，保留输入按顺序取回。
12. 快照保存对局状态、在线名单、当前请求、票数、暂停剩余帧、恢复倒计时与确认名单、已用暂停次数、保留输入与累计计数；恢复后状态与倒计时必须延续，不得重新开始投票或恢复；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：暂停生效同时关闭帧门、写入暂停计数与剩余帧数，任一步校验失败则对局保持运行（原子性）；同一请求号的票只计一次，作废请求不再接受投票，帧门只按状态迁移开关（幂等/顺序）；每局暂停次数、单次暂停帧数与恢复倒计时都是硬上限，超出必须失败关闭（上限/预算）；投票只由帧号与请求号决定，同一组票不论到达顺序结果一致（确定性/帧序）。

请交回同意票不足时的作废帧、暂停次数与剩余帧数的扣减对照，以及恢复阶段全部确认前后的帧门结论。

## 运行方式

```bash
go test ./...
```
