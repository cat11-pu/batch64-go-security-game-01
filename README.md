# batch64-go-game-other-02

模块路径：`gsb/batch64-go-game-other-02`
包名：`task`
实现文件：`custom_stage_gate.go`
用例目录：`tests/`

## 题面

一张自制关卡在编辑器里能跑通，发布后却出现出生点被围死、终点不可达；另一个关卡已经发布了两个版本，编辑草稿后旧版本的地形也跟着变了；还有一张关卡下架后，已经引用它的对局直接报快照丢失。发布前也没有明确先查哪一项，预算、必需对象和可达性同时不满足时返回的错误每次都不一样。需要在模块 `gsb/batch64-go-game-other-02` 的文件 `custom_stage_gate.go` 中实现包名 `task`、核心类型 `CustomStageGate` 的自定义关卡门禁：草稿编辑、分类放置预算、发布校验顺序、冻结快照、版本号与下架可见性。

公开接口：NewCustomStageGate(cfg StageGateConfig) *CustomStageGate；Config() StageGateConfig；CreateDraft(stageID string, width, height int) error；Draft(stageID string) (StageDraft, bool)；PlaceObject(stageID string, placement StagePlacement) error；RemoveObject(stageID, placementID string) error；SetSpawn(stageID string, point Point) error；SetGoal(stageID string, point Point) error；Publish(stageID string) (StageSnapshot, error)；Unpublish(stageID string) error；Snapshot(stageID string, version int) (StageSnapshot, bool)；Stats() StageGateStats；Export() ([]byte, error)；Import(data []byte) error。

需要落地的行为：
1. 关卡标识非空、宽高为正，否则返回 ErrInvalidStage；重复关卡标识返回 ErrStageExists；未知关卡返回 ErrStageNotFound。
2. 放置对象标识非空，类别必须出现在配置的分类预算里，坐标必须落在网格内，同一关卡内对象标识不得重复，否则分别返回 ErrInvalidPlacement、ErrUnknownCategory 或 ErrDuplicatePlacement。
3. 每个类别按各自预算计数，超过类别预算立即返回 ErrBudgetExceeded 且不写入；单关卡对象总数在发布时校验，超过 MaxObjectsPerStage 返回 ErrBudgetExceeded。
4. 出生点与终点必须在网格内，越界返回 ErrInvalidPlacement；未设置的出生点或终点按不可达处理。
5. 发布校验顺序固定：先分类预算与对象总数，再必需类别，最后可达性；首个失败立即返回对应错误，不生成快照。
6. 必需类别按配置顺序检查，每个类别至少一个放置，缺失返回 ErrMissingRequired。
7. 可达性以发布瞬间的阻挡集合为准，从出生点到终点按上下左右四方向搜索；出生点或终点越界、被阻挡，或不存在路径时返回 ErrNoPath。
8. 发布成功把草稿整体冻结为快照并分配从 1 开始递增的版本号；快照与草稿不共享底层数据，后续放置、移除或改点都不影响已发布快照。
9. 单关卡快照数达到上限时返回 ErrSnapshotLimit，不生成快照，也不占用版本号。
10. 下架只把该关卡已有快照的可见性置为 false，不删除快照；没有发布过任何版本的关卡下架返回 ErrNoSnapshot。
11. Export 与 Import 保留草稿、全部快照、版本号与可见性；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；Stats 汇总草稿数、已发布关卡数、快照数、可见快照数与拒绝发布数。

硬约束：发布要么生成完整快照并占用一个版本号，要么草稿与已有快照保持原样（原子性）；预算、必需类别与可达性必须按固定顺序校验，首个失败即返回（顺序）；分类预算、单关卡对象总数与快照数量都有硬上限，达到上限必须失败关闭（上限/预算）；快照必须与草稿隔离，发布后编辑草稿不能改变旧版本内容（快照/隔离）。

请交回预算、必需类别与可达性三类失败的返回顺序，发布后编辑草稿时旧版本快照的地形，以及下架后的可见快照计数。

## 运行方式

```bash
go test ./...
```
