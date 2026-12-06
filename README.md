# batch64-go-game-render-07

模块路径：`gsb/batch64-go-game-render-07`
包名：`task`
实现文件：`occluder_coverage_selector.go`
用例目录：`tests/`

## 题面

遮挡体选择在两张地图上出现了可见跳变：同一组候选遮挡体每帧栅格化出不同的组合，栅格预算耗尽时屏幕上留下半遮挡的空洞，相机只是轻微转动后已选集合却被整组重建。需要在模块 `gsb/batch64-go-game-render-07` 的文件 `occluder_coverage_selector.go` 中实现包名 task、核心类型 OccluderCoverageSelector 的遮挡覆盖选择：登记候选遮挡体的屏幕格位与栅格化代价，维护已占用格位掩码，按收益密度选出本帧要栅格化的遮挡体。

公开接口：NewOccluderCoverageSelector(cfg CoverageConfig) *OccluderCoverageSelector；Config() CoverageConfig；SetProjection(signature float64) (bool, error)；RegisterOccluder(id int, cells []int, cost int) error；MoveOccluder(id int, cells []int) error；RemoveOccluder(id int) error；Select() (CoverageSelection, error)；Selected() []int；Occupied() []int；IsSelected(id int) bool；Stats() CoverageStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 遮挡体编号必须为正且唯一；格位编号必须落在屏幕格位范围内；栅格代价必须为正；同一候选内的重复格位在登记时去重，不影响新增占用计数。
2. 候选的格位集合可以整体更新，更新只替换该候选自己的格位；编号不存在时更新必须失败且不改动已占用掩码与其他候选。
3. 每轮在尚未选中的候选里取新增格位数除以栅格代价最大的一个；新增格位数相同时取栅格代价小的，代价也相同再按编号升序。
4. 新增格位数为零的候选不参与比较，也不消耗栅格预算；全部候选都被已占用格位覆盖时选择结果为空。
5. 新增格位数低于阈值时立即停止选择，已选集合与已占用掩码保持已提交的内容，不再尝试更小的候选。
6. 剩余栅格预算不足以容纳当前最优候选时停止选择；选中遮挡体数与栅格代价总额各有硬上限。
7. 一次选择的已占用掩码与选中集合必须同时提交；任何一步失败都不得留下掩码已并入而选中集合未更新的中间状态。
8. 选中序列只由候选集、相机投影与预算决定，同一输入在任意登记顺序下都得到相同的选中序列。
9. 相机投影变化超过阈值时必须重建整组掩码与选择；未超过阈值时沿用上一帧的选择结果，单个遮挡体移动只改它自己的格位集合，不为它重算整组收益。
10. Selected 返回按选中顺序排列的编号；Occupied 返回升序格位编号；IsSelected 只反映最近一次已提交的选择。
11. 统计必须给出候选数、已选数、已占用格位数、已用栅格代价、跳过数与重建次数。
12. 快照必须包含候选格位与代价、已占用掩码、选中顺序与投影签名；恢复后再次选择必须得到与快照前相同的结论。Restore 拒绝空载荷或无法识别的载荷，现有选择与掩码保持不变。

硬约束：同一候选集、同一相机投影与同一预算必须产生相同的选中序列，平局按新增占用、代价与编号全序（确定性/顺序）；单帧栅格化代价与选中遮挡体数各有硬上限，超预算候选不进入选中集且不改变已占用掩码（上限/预算）；一次选择的已占用掩码与选中集同时提交，不出现掩码已并入而选中集未更新的中间态（原子性）。

请交回预算受限时的选中序列、已占用格位数、新增占用低于阈值的停止位置，以及投影超过阈值后的重建次数。

## 运行方式

```bash
go test ./...
```
