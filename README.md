# batch64-go-game-av-03

模块路径：`gsb/batch64-go-game-av-03`
包名：`task`
实现文件：`vbv_fullness_controller.go`
用例目录：`tests/`

## 题面

编码器在低复杂度画面连续出现时出现了码率失控：缓冲信用一路涨到上限之外，帧记录里的填充比特和画面比特混在一起，回放端无法区分；另一个片段在信用见底后仍按原目标编码，信用变成负值，后续画面长时间发糊。需要在模块 `gsb/batch64-go-game-av-03` 的文件 `vbv_fullness_controller.go` 中实现包名 `task`、核心类型 `VbvFullnessController` 的比特信用缓冲控制，涵盖缓冲初始化、帧补充、目标比特、水位判定、信用扣减、溢出填充与帧封存。

公开接口：NewVbvFullnessController(cfg VbvConfig) (*VbvFullnessController, error)；Config() VbvConfig；BufferMax() int；Credit() int；BeginFrame(frameID int) (FramePlan, error)；CommitFrame(frameID, actualBits int) (FrameRecord, error)；ResizeBuffer(durationMillis int) error；Records() []FrameRecord；PendingFrame() (FramePlan, bool)；Stats() VbvStats。

需要落地的行为：
1. 码率、帧率、缓冲时长、总帧数必须为正，码率不得小于帧率；初始信用必须在零到缓冲上限之间，低水位小于高水位且高水位不超过上限；下调与上调比例必须为正，单帧调整幅度与连续填充上限不得为负；不满足返回 ErrInvalidConfig。
2. 缓冲上限按码率乘缓冲时长再除以一千取整；初始信用取配置值，查询返回当前余量。
3. BeginFrame 的帧号必须大于上一帧号且当前没有待提交帧，否则返回 ErrFrameOrder；超过总帧数返回 ErrFrameBudget。
4. 每帧补充量按码率除以帧率取整；本帧临时余量等于当前余量加补充量，基准目标等于临时余量除以剩余帧数；计划记录帧号、补充量、提交前余量、临时余量、目标与上一帧目标。
5. 临时余量低于低水位时目标按下调比例缩小，高于高水位时按上调比例放大；恰好等于水位按正常目标处理。
6. 目标相对上一帧目标的调整幅度受单帧上限约束，首帧以基准目标为参照；目标不得超过临时余量与缓冲上限中的较小值，也不得为负。
7. CommitFrame 只接受当前待提交的帧号，否则返回 ErrFrameOrder；实际比特为负或超过本帧目标时返回 ErrFrameOverflow，状态与记录都不改变。
8. 提交时先按补充量补入临时余量；超过缓冲上限的部分在本帧记填充比特并把余量压回上限，填充只出现在帧记录里，不计入画面数据，也不改动已给出的目标。
9. 连续填充帧数受上限约束，达到上限后后续溢出帧改按上限收紧余量，记录标记为截短且填充为零；没有溢出的帧把连续填充计数清零。
10. 扣减实际比特后余量不得为负；帧记录包含帧号、补充量、目标、实际比特、填充、提交后余量与两个标记。
11. ResizeBuffer 用新的缓冲时长重算上限，只影响后续帧，已提交记录保持不变；时长非正返回 ErrInvalidConfig。
12. Stats 返回已开始帧数、已提交帧数、填充帧数、收紧帧数、填充比特总数与当前余量。

硬约束：同一码率、同一缓冲时长与同一实际比特序列产生逐帧相同的余量、目标与记录（确定性/顺序）；单帧调整幅度与连续填充帧数各有硬上限，达到上限后收紧余量而不再填充（上限/预算）；信用扣减与填充记录在同一帧边界一次提交，查询方看不到只扣比特未记填充的中间态（原子性）。

请交回低水位与高水位两种输入下的目标比特、连续填充达到上限后的帧记录，以及调整幅度被封顶时的相邻两帧目标。

## 运行方式

```bash
go test ./...
```
