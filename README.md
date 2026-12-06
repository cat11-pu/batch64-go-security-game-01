# batch64-go-game-av-04

模块路径：`gsb/batch64-go-game-av-04`
包名：`task`
实现文件：`timebase_rescale_guard.go`
用例目录：`tests/`

## 题面

同一段素材在两条轨道上的时间戳对不齐：29.97 帧率换算到千分之一秒刻度后，相邻帧间隔在 33 与 34 个刻度之间来回跳，长序列末尾累计漂移超过三百个刻度；另有一次源时间戳重复，输出直接写成与上一帧相同的时间戳，播放器把它当成坏帧丢弃。需要在模块 `gsb/batch64-go-game-av-04` 的文件 `timebase_rescale_guard.go` 中实现包名 `task`、核心类型 `TimebaseRescaleGuard` 的逐帧时间基换算，涵盖时间基登记、有理换算、余数结转、单调校验、不连续检测、修复记录与封存。

公开接口：NewTimebaseRescaleGuard(cfg GuardConfig) (*TimebaseRescaleGuard, error)；Config() GuardConfig；RegisterTrack(trackID string, src, dst Timebase) error；Tracks() []string；Rescale(trackID string, srcTS int64) (FrameStamp, error)；RescaleFrames(trackID string, srcTSs []int64) ([]FrameStamp, error)；TrackState(trackID string) (TrackState, bool)；ResetTrack(trackID string) error；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 单次换算的帧数上限必须为正，单次修复次数上限不得为负，不连续阈值与最小刻度必须为正；不满足返回 ErrInvalidConfig。
2. 轨道标识去空白后不得为空，否则返回 ErrInvalidTrack；重复登记返回 ErrTrackExists；时间基的分子分母都必须为正，否则返回 ErrInvalidTimebase。
3. 源与目标时间基先化成最简有理比；每帧按源时间戳增量乘以比值得到整数刻度与余数，余数结转到下一帧。
4. 首帧以零点为起点换算；后续帧的输出等于上一帧输出加当前增量换算出的整数刻度。
5. 输出时间戳必须严格大于上一帧：换算结果相等或回退时加一个最小刻度并标记修复；被拒绝的帧不推进余数，也不改变上一帧输出。
6. 源时间戳回退但差值在阈值内按单调修复处理，余数保持不变；回退差值超过阈值按不连续处理并重新起算余数。
7. 正向相邻源时间戳之差超过不连续阈值时，重新起算余数，但输出仍必须保持单调。
8. 单次换算只处理一帧；一次多帧换算按传入顺序逐帧处理，遇到预算不足的帧立即停止并返回已完成部分与对应错误。
9. 一次换算的帧数达到上限时后续帧返回 ErrRunBudget；需要修复但修复次数达到上限时返回 ErrRepairBudget；两种拒绝都计入拒绝计数。
10. 余数只在同一轨道内结转，不同轨道互不影响；Tracks 返回按标识升序的轨道清单。
11. 快照保留各轨道的时间基、余数、上一帧源与输出时间戳及计数；恢复后从下一帧继续，ResetTrack 清零该轨道状态但保留登记，对未登记轨道返回 ErrTrackNotFound。
12. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有状态不变；Stats 返回轨道数、已换算帧数、修复数、不连续数与拒绝数。

硬约束：同一源时间基、同一目标时间基与同一源时间戳序列产生逐帧相同的输出时间戳（确定性/顺序）；单次换算帧数与修复次数各有硬上限，超出预算的帧被拒绝且不推进余数（上限/预算）；时间基、余数与上一帧输出进入快照，恢复后不得从头重算或跳帧（快照/恢复）。

请交回长序列末帧的输出时间戳与理论刻度差、同一次换算中被拒绝帧之后的下一帧输出，以及跨快照恢复前后同一源时间戳的输出对比。

## 运行方式

```bash
go test ./...
```
