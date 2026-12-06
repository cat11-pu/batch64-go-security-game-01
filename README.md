# batch64-go-game-av-01

模块路径：`gsb/batch64-go-game-av-01`
包名：`task`
实现文件：`bus_latency_compensator.go`
用例目录：`tests/`

## 题面

混音支路在块边界出现错位：延迟为零的直通支路与带处理延迟的支路叠加后，同一段素材在混音输出里相差上百个样本；某条支路在块中途改了处理延迟，当前块立刻换了历史回读位置，输出出现明显爆音；另有支路在本块被停用后，下一块的对齐目标仍把它算进去，其余支路因此多读了一段旧样本。需要在模块 `gsb/batch64-go-game-av-01` 的文件 `bus_latency_compensator.go` 中实现包名 `task`、核心类型 `BusLatencyCompensator` 的混音支路延迟补偿，涵盖支路登记、延迟汇总、对齐目标取最大、补偿量推导、块边界切换、历史回读与混音封存。

公开接口：NewBusLatencyCompensator(cfg CompensatorConfig) (*BusLatencyCompensator, error)；Config() CompensatorConfig；RegisterBus(busID string, latency int) error；SetLatency(busID string, latency int) error；SetActive(busID string, active bool) error；Push(busID string, samples []int) error；BeginBlock(blockID int) (BlockPlan, error)；MixBlock(blockID int) ([]int, error)；CurrentPlan() (BlockPlan, bool)；Target() int；Stats() CompensatorStats。

需要落地的行为：
1. 块帧数与历史缓冲长度必须为正，单块补偿预算不得为负；不满足时构造失败并返回 ErrInvalidConfig。
2. 支路标识去空白后不得为空，否则返回 ErrInvalidBus；延迟必须在零到历史缓冲长度之间，否则返回 ErrInvalidLatency；重复登记返回 ErrBusExists。
3. SetLatency 与 SetActive 对未登记支路返回 ErrBusNotFound；延迟变更先记入待生效值，不立即改动当前块的回读偏移。
4. Push 对未登记支路返回 ErrBusNotFound；空样本视为成功；超出历史缓冲长度的旧样本被丢弃，只保留最近的样本。
5. BeginBlock 的块号必须严格大于上一块号，否则返回 ErrBlockOrder；成功后一次性提交本块计划，计划包含块号、块帧数、对齐目标、全部支路偏移与未对齐清单，不出现部分支路已换偏移的中间态。
6. 对齐目标取所有活跃支路处理延迟的最大值；没有活跃支路时目标为零，本块输出全静音。
7. 每条活跃支路的补偿样本数等于对齐目标减去自身延迟，按支路标识升序写入本块偏移表；延迟为零的支路补偿等于对齐目标，也要按目标回读；两条支路延迟相同时两者补偿都为零。
8. 本块补偿样本数之和超过单块预算时，按支路标识升序逐条尝试；放不下的支路本块按零补偿直通并记入未对齐清单，对齐目标保持不变。
9. 本块的输出窗口覆盖块边界前最近一段块帧数的已写入样本，历史回读在此基础上再按补偿样本数回退；历史不足的帧输出零，块内不再改变回读偏移。
10. MixBlock 只接受当前已开始且尚未混音的块号，否则返回 ErrBlockOrder；输出长度固定为块帧数，逐帧为各活跃支路回读样本之和。
11. 支路在本块中途被停用不参与下一块的目标最大值计算；块边界切换是原子的，已回读的样本不因停用而撤回。
12. Stats 返回支路数、活跃支路数、已开始块数、已完成混音块数、已输出帧数与累计未对齐支路块数。

硬约束：同一支路延迟表与同一块号必须产生逐样本相同的偏移与混音输出（确定性）；单块补偿总样本数与历史缓冲长度各有硬上限，超预算支路直通且不改变对齐目标（上限/预算）；对齐目标与全部偏移在块边界一次提交，查询方看不到部分提交（原子性）。

请交回两条延迟不同支路在块边界前后的补偿样本数与对齐目标，以及预算不足时被标记未对齐的支路清单。

## 运行方式

```bash
go test ./...
```
