# batch64-go-game-render-01

模块路径：`gsb/batch64-go-game-render-01`
包名：`task`
实现文件：`convex_hull_incremental_builder.go`
用例目录：`tests/`

## 题面

凸包构建器在一批扫描点接入后出现三种不一致：同一批点连续构建两次，面表中的顶点环顺序不同；点表规模增加到数百后，部分点既不在面表也不在待处理表；某个点恰好落在已有面上时，构建器把它当成外部点，删掉了原有面却缝不出新面，凸包出现缺口。范围是 gsb/batch64-go-game-render-01 的 convex_hull_incremental_builder.go，包名 task，核心类型 ConvexHullIncrementalBuilder，负责种子四面体选择、冲突表登记、可见面剔除、地平线缝合与预算封存。

公开接口：NewConvexHullIncrementalBuilder(cfg HullConfig) *ConvexHullIncrementalBuilder；Config() HullConfig；AddPoint(p Vec3) (int, error)；Build() (HullStats, error)；Step() (int, error)；Faces() []HullFace；Points() []HullPoint；Pending() []int；ConflictFaces(pointIndex int) ([]int, error)；Stats() HullStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset() error。

需要落地的行为：
1. AddPoint 按调用顺序给点编号并从零开始；坐标含 NaN 或无穷时返回 ErrInvalidInput，不占用编号，也不改变已有点表。
2. 点预算小于四时不建立任何面，Build 返回 ErrNoSeedTetrahedron，已消耗点的数量为零，全部点保持待处理。
3. 种子四面体取编号最小的四个不共面点；四个面都带单位外法线，同一面的顶点环按外法线看过去为逆时针。
4. 不存在任何不共面四点时，Build 返回 ErrNoSeedTetrahedron，不建立面、不消耗点预算，点表保持原样。
5. 每个候选点只登记到编号最小的可见面；可见性按有符号距离严格大于零判断，距离为零的共面点不计为可见，也不进入冲突表。
6. 与已有点重合或恰好落在已提交三角面内的点不产生新面，凸包面数不变，只在编号最小的共面已提交面上留下一条冲突登记。
7. 每轮取冲突表非空且编号最小的点，先剔除它可见的全部面，再在所有被剔除面的边中提取只出现一次的边，组成地平线环。
8. 同一条边两侧的面都被同一候选点剔除时，该边只出现一次，只缝一个新面，不得产生两个重叠面；每条地平线边都与候选点缝成一个新面。
9. 缝合后按编号顺序把仍待处理的点重新登记到各自编号最小的可见面上；没有任何可见面的点直接消耗，不产生面也不进入冲突表。
10. 单点缝合预算统计该点需要剔除的面数与需要新缝的面数之和；超过 MaxFacesPerPoint 时整轮停止，已提交面不变，该点及之后的点保持待处理，Step 返回 ErrWeldBudget。
11. 点预算统计种子点与已处理候选点；达到 MaxPointsPerBuild 时 Build 正常结束，剩余点留在待处理表，已缝合面保持有效。
12. 快照包含点表、面表、冲突表、待处理表、候选游标、下一个面编号与预算；恢复后 Step 从下一个候选继续，不重复缝合已提交面。Restore 空载荷或损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：候选点与冲突面一律按编号排序，同一批点与同一调用顺序必须产生逐面相同的顶点环与面编号（确定性/顺序）；点预算与单点缝合预算耗尽时必须失败关闭，不修改已提交面，也不丢弃待处理点（上限/预算）；点表、面表、冲突表与候选游标必须随快照往返，恢复后继续位置一致（快照/恢复）；Faces、Pending、Points 与 ConflictFaces 返回副本，并发读取不得观察到半更新状态（并发/原子）。

请交回固定点序下的面数变化、一次地平线缝合的新增面数、点预算终止后的待处理编号，以及快照往返后的面表与游标对比。

## 运行方式

```bash
go test ./...
```
