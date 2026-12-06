# batch64-go-game-dev-16

模块路径：`gsb/batch64-go-game-dev-16`
包名：`task`
实现文件：`surround_point_allocator.go`
用例目录：`tests/`

## 题面

追击小队的单位围住目标后经常挤在同一点位：两个单位叠在一起，另一个空闲点位却无人使用；目标横向移动后，部分单位又被重新分配到远处点位，原先的包围节奏被打乱；单位离位或阵亡后，点位要么长时间被空占，要么立刻被后来者抢走。这些现象让包围圈既不稳定也无法复现。需要在模块 gsb/batch64-go-game-dev-16 的文件 surround_point_allocator.go 中，以包名 task 实现核心类型 SurroundPointAllocator，负责点环生成、占位申请、宽限释放、等待补位与状态快照。

公开接口：NewSurroundPointAllocator(cfg SurroundConfig) (*SurroundPointAllocator, error)；Config() SurroundConfig；SetTarget(x, y int64, frame int) (TargetPose, error)；Target() TargetPose；PointPosition(index int) (int64, int64, bool)；ClaimFrame(frame int, reqs []ClaimRequest) ([]RingPoint, error)；Keep(unitID string, frame int) error；Leave(unitID string, frame int) error；ReleaseExpired(frame int) ([]int, []RingPoint, error)；Kill(unitID string) (int, error)；Occupant(unitID string) (RingPoint, bool)；PointAt(index int) (RingPoint, bool)；Stats() SurroundStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置校验：点位数在四到三百六十之间，半径为正，离位宽限帧非负，单帧请求上限至少为一，旋转步进非负；不合法返回 ErrInvalidConfig，合法配置可用 Config 原样取回。
2. 未设置目标时申请返回 ErrTargetMissing；SetTarget 记录圆心、帧号与旋转角，首次旋转角为零，之后每次移动都在上一角度上累加旋转步进，帧号回退返回 ErrFrameOrder。
3. 点位世界坐标只由目标圆心、半径、点序号与旋转角决定；序号越界或尚未设置目标时 PointPosition 返回 false。
4. 同一帧的申请按单位到目标的距离升序处理，距离相同按单位标识升序；每个单位优先占用指定点位，指定点位已被占用时改选离自己最近的空闲点位，距离相同取序号较小者。
5. 一个单位同一时刻只能占一个点位，已占位单位再次申请返回 ErrUnitBusy；单位标识为空、同帧重复、指定序号越界都返回 ErrInvalidRequest，且整次申请不写入占用。
6. 单帧申请总数超过上限返回 ErrFrameBudget，该帧全部申请都不生效且不推进帧号；帧号推进后申请计数重新开始。
7. 已占位点位在离位宽限期内仍属于原单位，其他单位不得选中；没有空闲点位的单位进入等待序列并获得成功回执，等待不改变占位。
8. Keep 把离位单位恢复为占位并清除释放帧，对仍在占位的单位重复调用视为成功；Leave 把占位单位置为离位并记录释放帧；对没有点位的单位调用这两者都返回 ErrUnitMissing。
9. 单位在帧 F 离位、宽限 G 时，帧号不大于 F 加 G 的检查不回收点位，首次大于 F 加 G 的检查才释放；释放后等待序列按申请先后补位，补位仍选择离申请单位最近的空闲点位。
10. 目标移动只改变点位坐标与旋转角，不重新分配已占位单位的点位序号；单位与点位的对应关系不变。
11. Kill 立即释放阵亡单位的点位并返回序号，未占位单位返回 ErrUnitMissing；阵亡释放不经过宽限，其点位由等待序列在下一次释放检查中补位。
12. 快照保存目标位姿与旋转角、全部点位归属与状态、等待序列、帧号与累计计数；恢复后旋转角、释放帧与等待顺序必须延续，不得回退；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次占位同时写入点位归属与占用记录，失败时点位与归属都不得变化（原子性）；同帧申请与等待补位都必须有全序，距离相同再按标识或申请先后（顺序）；点位数、宽限帧数、单帧申请数与旋转步进都是硬上限，超出必须失败关闭（上限/预算）；点位坐标只由目标与序号决定，同一帧输入结果一致（确定性）。

请交回两个单位争抢同一点位时的归属、宽限前后的释放帧，以及目标移动后的点位归属对照。

## 运行方式

```bash
go test ./...
```
