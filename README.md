# batch64-go-game-dev-17

模块路径：`gsb/batch64-go-game-dev-17`
包名：`task`
实现文件：`path_fallback_director.go`
用例目录：`tests/`

## 题面

怪物追击玩家时，完整路径一旦被堵，寻路状态直接跳到原地待命，玩家让开后又迟迟不恢复；局部绕行与直线逼近之间没有分层，重算次数没有上限，同一个单位一帧内被反复重算；待命期间还在持续消耗重算预算，重复失败还会不断追加上报。需要在模块 gsb/batch64-go-game-dev-17 的文件 path_fallback_director.go 中，以包名 task 实现核心类型 PathFallbackDirector，负责四级寻路层级、逐级退化与回升、每级重算预算与待命上报。

公开接口：NewPathFallbackDirector(cfg PathConfig) (*PathFallbackDirector, error)；Config() PathConfig；RegisterUnit(unitID string, frame int) (PathState, error)；UnregisterUnit(unitID string) error；StateOf(unitID string) (PathState, bool)；Evaluate(outcome PathOutcome, frame int) (PathState, []PathTransition, error)；HoldReports() []HoldReport；Stats() PathStats；Frame() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 三个重算间隔都必须为正，三级最大重算次数都必须至少为一；不合法返回 ErrInvalidConfig，合法配置可用 Config 原样取回。
2. RegisterUnit 要求单位标识非空，空标识返回 ErrInvalidRequest，重复登记返回 ErrDuplicateUnit；登记帧不得小于对局最后推进帧，否则返回 ErrFrameOrder。
3. 新登记单位处于完整寻路层级，首次重算帧为登记帧加完整重算间隔；StateOf 对未登记单位返回 false，对已登记单位返回当前层级、下次重算帧与各级尝试次数。
4. Evaluate 要求单位已登记，结果中的单位标识必须与登记一致，未知单位返回 ErrUnknownUnit；推进帧小于该单位下次重算帧返回 ErrNotDue，且层级、尝试次数与下次重算帧都不变。
5. 完整层级寻路成功时保持完整层级，尝试次数清零，下次重算帧为当前帧加完整间隔；失败时尝试次数加一，未达本级上限时仍留在完整层级。
6. 完整层级失败次数达到本级上限时只退化一级到局部绕行，退化次数加一，各级尝试次数保留，下次重算帧改用绕行间隔。
7. 局部绕行成功且完整路径仍不可达时保持绕行层级并清零本级尝试；绕行失败次数达到本级上限时只退化一级到直线逼近，不允许跳级。
8. 直线逼近成功且绕行仍不可达时保持直线层级；绕行重新可达时先回升到局部绕行，不得直接回到完整寻路；完整路径重新可达时从绕行再回升到完整层级。
9. 直线层级失败次数达到本级上限时进入原地待命，并把待命标记与上报记录各写一次；待命期间每次推进只刷新下次检查帧，不扣减任何层级的重算次数。
10. 待命期间直线重新可达时只回升一级到直线逼近；再次进入待命不重复追加上报，上报记录按进入顺序保存。
11. Stats 返回单位总数、各层级单位数、累计重算次数、累计退化次数与待命上报条数；UnregisterUnit 删除单位及其状态，未知单位返回 ErrUnknownUnit。
12. 快照保存每个单位的层级、下次重算帧、各级尝试次数、退化次数与待命上报；恢复后的层级与帧号必须延续，不得回到完整层级或重放上报；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次 Evaluate 同时写入层级、尝试次数与下次重算帧，任一项校验失败则保持原状态（原子性）；层级只能逐级下降与逐级回升，不允许跳级（顺序）；每级重算次数、重算间隔与四级总层级都是硬上限，超出必须失败关闭（上限/预算）；重算结果只由当前层级、尝试次数与帧号决定，同一输入在任何调用顺序下一致（确定性/帧序）。

请交回完整层级耗尽后的下一层级与下次重算帧、绕行失败后的层级归属，以及待命状态在快照往返后的上报条数。

## 运行方式

```bash
go test ./...
```
