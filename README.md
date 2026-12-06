# batch64-go-game-dev-01

模块路径：`gsb/batch64-go-game-dev-01`
包名：`task`
实现文件：`posture_stagger_warden.go`
用例目录：`tests/`

## 题面

目标的架势值在实战录制里出现两种对不上的结果：同一段连击有时只进入一次失衡窗口，有时刚抬升阈值又立刻再次失衡；脱离交战后架势值长期停在高位，迟迟不回落。需要在模块 gsb/batch64-go-game-dev-01 的文件 posture_stagger_warden.go 中实现包名 task、核心类型 PostureStaggerWarden 的架势与失衡管理，覆盖目标注册、逐帧命中结算、闲置衰减、处决命中与状态快照。

公开接口：NewPostureStaggerWarden(cfg PostureConfig) *PostureStaggerWarden；Config() PostureConfig；RegisterTarget(targetID string, health int) error；ApplyFrame(targetID string, hits []HitInput) (FrameReport, error)；AdvanceIdle(targetID string, frames int) (IdleReport, error)；TriggerExecute(targetID string, damage int) (ExecuteReport, error)；State(targetID string) (WardenState, bool)；TargetIDs() []string；Stats() WardenStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目标标识必须非空且初始生命为正，重复注册返回 ErrTargetExists；未注册目标结算返回 ErrTargetNotFound。
2. 每次有效命中先扣减生命，再按伤害类别权重累积架势；同帧多段命中按命中序号升序结算，序号重复的段只结算第一段。
3. 架势达到或超过当前阈值的那一段立即把架势固定在阈值并进入失衡窗口，本次结算只允许进入一次，失衡次数加一。
4. 失衡窗口内后续命中不再累积架势，但生命照常扣减；窗口按帧倒计时，窗口结束把阈值按固定增量抬升并在上限处封顶，同时清空架势并附带一段免疫积累期；阈值抬升只在窗口结束时结算一次，连续多个窗口按次累加。
5. 免疫积累期内新的命中只扣减生命，架势不变，免疫剩余帧逐帧递减；免疫期内被丢弃的累积请求不重置自然衰减计时。
6. 连续若干帧没有有效累积后按固定步长自然衰减，只向下、最低到零，失衡窗口内不执行自然衰减；同帧同时存在命中与衰减时先结算命中再结算衰减，衰减不跨过当前阈值。
7. 处决命中把架势清零、阈值复位到初始值并结束失衡窗口，窗口内处决的伤害按加成结算；即使未处于失衡窗口，处决也直接清空架势并复位阈值。
8. 单帧结算段数有预算，超出预算的命中整段丢弃，不扣生命也不累积架势。
9. 任一段命中带有负伤害或空伤害类别时整帧拒绝并返回 ErrInvalidHit，生命与架势都不改变。
10. 每帧结算后统一推进窗口倒计时、免疫倒计时与闲置计数，报告返回本帧各段结果、结算后的架势、阈值、生命与失衡次数；报告中的段结果与输入段一一对应，被丢弃的段也要保留在报告里。
11. 快照必须保留目标生命、架势、阈值、失衡次数、窗口与免疫剩余帧、闲置计数；恢复不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次命中的生命扣减与架势累积必须同时生效或同时不生效，整帧校验失败时全部回退（原子性），处决清理与窗口结束的写入也在同一帧内完成；同帧多段按序号升序、重复序号只结算一次（顺序与幂等）；单帧结算段数、阈值抬升上限、免疫帧数与衰减步长都受配置约束（上限与预算）；窗口倒计时、免疫与衰减只由帧推进驱动（确定性）。

请交回失衡次数变化、抬升后的阈值与免疫剩余帧的取值记录。

## 运行方式

```bash
go test ./...
```
