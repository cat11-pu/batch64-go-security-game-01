# batch64-go-game-dev-06

模块路径：`gsb/batch64-go-game-dev-06`
包名：`task`
实现文件：`escort_checkpoint_warden.go`
用例目录：`tests/`

## 题面

护送任务在运行中出现了进度错乱：玩家被障碍物隔开后，护送对象没有停在当前检查点，而是继续把后续检查点全部点亮；对象在脱队期间受到攻击后生命值又自行回满；对象被击败后进度没有退回上一处已经激活的检查点，下一次推进直接从未激活的检查点开始。需要在模块 gsb/batch64-go-game-dev-06 的文件 escort_checkpoint_warden.go 中实现包名 task、核心类型 EscortCheckpointWarden 的护送检查点看护：检查点顺序推进、脱队等待、生命结算、失败回退与状态快照。

公开接口：NewEscortCheckpointWarden(cfg EscortConfig) *EscortCheckpointWarden；Config() EscortConfig；StartEscort(escortID string, start Position, checkpoints []Checkpoint) error；PlaceObject(pos Position) error；AdvanceFrame(in FrameInput) (EscortStatus, error)；PendingCheckpoint() (Checkpoint, bool)；Status() EscortStatus；Frame() int；Stats() EscortStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. StartEscort 要求护送标识、起始坐标与检查点序列齐备：序列为空、标识为空或重复、检查点数量超过 MaxCheckpoints 都返回 ErrInvalidSetup；已有进行中的护送返回 ErrEscortActive。
2. 开始后状态为 Following，进度为 0，对象生命等于 ObjectMaxHP，对象位于起始坐标，下一个检查点为序列第一个，帧号为 0；已完成或失败后可以重新开始并清空旧进度。
3. 检查点只能按声明顺序激活；请求的标识不是下一个检查点（包括未知标识）返回 ErrCheckpointOutOfOrder，进度与对象坐标都不改变。
4. 激活要求对象与目标检查点的曼哈顿距离不超过 CheckpointRadius，否则返回 ErrOutsideCheckpoint，进度与对象坐标同时不变。
5. 玩家与对象的曼哈顿距离超过 StrayRadius 时进入 Waiting，对象停在当时坐标且进度不推进；Waiting 期间 PlaceObject 返回 ErrEscortStrayed，对象坐标保持不变。
6. 每进入一个 Waiting 帧等待帧数加一；玩家回到半径内时等待帧数归零并回到 Following；等待帧数超过 WaitFrameBudget 时护送失败，失败原因为 strayed，进度保持。
7. 伤害在 Following 与 Waiting 下都照常扣减生命，生命不会超过 ObjectMaxHP；伤害为负数返回 ErrInvalidDamage，该帧不生效。
8. 生命降到 0 时对象被击败：护送失败，进度回退到上一个已激活检查点，对象坐标回到该检查点坐标；尚无已激活检查点时回到起始坐标。
9. 一帧内的结算顺序固定为：先结算伤害与击败，再结算脱队与等待，最后处理该帧的激活请求；该帧已经击败时激活请求不再生效。
10. 激活最后一个检查点后状态为 Completed，下一个检查点为空；此后任何帧请求或激活请求返回 ErrEscortFinished。
11. 快照保留护送标识、检查点序列、帧号、进度、生命、对象与玩家坐标、等待帧数、状态与失败原因；恢复后从原帧号与进度继续，下一帧必须接续原帧号加一。
12. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot，当前状态不变。

硬约束：激活检查点必须把进度与对象坐标作为一次写入，任一条件不满足则两者都不变（原子性）；检查点只按声明顺序推进，跳点请求直接拒绝且不改变进度（顺序）；脱队等待帧数、单次护送的检查点数量与对象生命都受预算限制（上限）；每帧按伤害、脱队、激活的固定次序结算，同一输入在不同调用顺序下结果一致（帧序与确定性）。

请交回一份护送过程记录：两次检查点激活前后的进度与对象坐标、一次脱队等待的帧数结论，以及对象被击败后的回退结果；快照往返后还需给出状态对照。

## 运行方式

```bash
go test ./...
```
