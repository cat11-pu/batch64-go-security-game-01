# batch64-go-game-dev-08

模块路径：`gsb/batch64-go-game-dev-08`
包名：`task`
实现文件：`nested_container_router.go`
用例目录：`tests/`

## 题面

背包里的容器可以互相嵌套，最近出现了重量对不上：从三层嵌套的容器里取出一件物品后，只有最内层重量减了，外两层仍按旧重量计算；某一层被锁定后，它下面的路径仍能被取出物品；把一个容器移动到自己的子容器里，操作先断开原位置再报错，整棵树的结构被破坏。需要在模块 gsb/batch64-go-game-dev-08 的文件 nested_container_router.go 中实现包名 task、核心类型 NestedContainerRouter 的嵌套容器路由：容器树建立、物品装载、路径取物、子树重量回写、锁定传播与子树移动拒绝。

公开接口：NewNestedContainerRouter(cfg ContainerConfig) *NestedContainerRouter；Config() ContainerConfig；AddContainer(parentID, containerID string) error；AddItem(containerID string, item Item) error；TakeItem(path []string, itemID string) (TakeResult, error)；MoveContainer(containerID, targetParentID string) error；SetLocked(containerID string, locked bool) error；Node(containerID string) (ContainerNode, bool)；PathWeight(path []string) (int, error)；Stats() ContainerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 根容器只能有一个：父标识为空时创建根，再次创建根返回 ErrRootExists；父容器不存在返回 ErrContainerNotFound；容器标识为空或重复分别返回 ErrInvalidInput、ErrContainerExists。
2. 嵌套深度受 MaxDepth 限制，根深度为 0，超过上限返回 ErrDepthBudget 且不创建。
3. AddItem 要求容器存在、未锁定、物品标识非空、重量为正；重量非正返回 ErrInvalidWeight，锁定返回 ErrLocked，同一容器内重复物品返回 ErrItemExists。
4. 每个容器的直接物品重量不得超过 MaxDirectWeight；该容器及其所有祖先的子树重量不得超过 MaxSubtreeWeight；任一超限返回 ErrWeightBudget，所有层级的重量与内容都不变。
5. 装载成功后，物品重量计入所在容器的自身重量与子树重量，并逐层计入全部祖先的子树重量。
6. TakeItem 的路径必须从根开始、逐层为父子关系，否则返回 ErrPathInvalid；路径上任一层锁定返回 ErrLocked；叶层没有该物品返回 ErrItemNotFound；PathWeight 只按路径汇总末层子树重量，不改变树，也不因锁定拒绝。
7. 路径校验按根到叶进行，遇到第一个锁定层即停止且不再向下检查。
8. 取出成功后只在返回路径上逐层扣减：叶层扣自身重量与子树重量，祖先扣子树重量；返回结果包含被取物品与路径各层取出后的子树重量。
9. MoveContainer 拒绝把容器移动到自身或自身子树内，返回 ErrMoveCycle，源位置与目标位置都保持原样。
10. 移动前校验目标父容器存在且双方及其祖先均未锁定；移动后的深度不得超过 MaxDepth，任一不满足返回对应错误且不改变层级。
11. 移动成功后，原父链逐层扣减被移动子树的重量，目标父链逐层加上该子树的重量；根容器不可移动。
12. 快照保留容器树、各层物品、锁定标记与重量；Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot 且当前树不变。

硬约束：一次路径取物要么整条路径全部完成，要么所有层级的重量与内容都不变（原子性）；路径按根到叶逐层校验，移动前先做祖先环检测再写入（顺序）；嵌套深度、单层直接重量与子树重量都受预算限制（上限）；移动与取物都以整棵子树为单位，不能出现部分层级已改而其余未改的中间状态。

请交回一条三层路径取物前后各层的子树重量、一次锁定层拒绝的结论，以及把容器移入自身子树时的拒绝结果与移动前后的分支重量。

## 运行方式

```bash
go test ./...
```
