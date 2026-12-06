# batch64-go-safety-sys-12

模块路径：`gsb/batch64-go-safety-sys-12`
包名：`task`
实现文件：`locked_mount_inheritance.go`
用例目录：`tests/`

## 题面

克隆用户命名空间之后，父命名空间中已加锁定标记的挂载在子命名空间里仍能被卸载；绑定挂载得到的新挂载没有带上来源的全部锁定标记；把已锁定挂载移走时操作直接生效，锁定标记留在了旧位置。沙箱隔离因此出现缺口，审计记录也无法证明挂载树未被改动。需要在模块 `gsb/batch64-go-safety-sys-12` 的文件 `locked_mount_inheritance.go` 中，以包名 `task`、核心类型 `LockedMountInheritance` 重建挂载锁定与子命名空间继承规则。

公开接口：NewLockedMountInheritance(cfg MountConfig) *LockedMountInheritance；Config() MountConfig；CreateNamespace(nsID, parentID string) error；Mount(nsID, mountID, parentMountID string) error；Lock(nsID, mountID string, flags []string) ([]string, error)；Unlock(nsID, mountID string, flags []string) error；BindMount(nsID, mountID, sourceMountID, parentMountID string, recursive bool) error；MoveMount(nsID, mountID, newParentID string) (int, error)；Unmount(nsID, mountID string) error；Locks(nsID, mountID string) (MountLocks, bool)；Mounts(nsID string) []MountInfo；Stats() MountStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 命名空间标识不能为空；父标识为空表示建立根命名空间；重复标识返回 ErrNamespaceExists；父命名空间不存在返回 ErrNamespaceNotFound；父链成环返回 ErrCycle。
2. 挂载标识与所属命名空间必须同时存在；父挂载为空表示根挂载，深度记为一；父挂载不存在返回 ErrMountNotFound；重复挂载标识返回 ErrMountExists。
3. 挂载树深度由 MaxDepth 封顶，超过上限的挂载请求返回 ErrDepthBudget，且现有挂载树保持原样。
4. Lock 接收若干标记，去重后按字典序返回；重复加同一个标记视为成功；单挂载标记数超过 MaxLocksPerMount 返回 ErrLockBudget；空标记或含空白的标记返回 ErrInvalidRequest。
5. 锁定标记只增不减：Unlock 的标记列表为空或含空白时返回 ErrInvalidRequest；列表合法且目标挂载已有标记时返回 ErrLockIrremovable 且标记集合不变；目标挂载没有标记时返回 ErrNotLocked。
6. 建立子命名空间时一次性复制父命名空间的整棵挂载树与全部锁定标记；克隆完成后子命名空间可以继续加标记，但不能移除任何已继承的标记。
7. BindMount 以已有挂载为来源创建新挂载，新挂载继承来源的全部锁定标记；递归绑定还要复制来源的整棵子树，并保留每个子挂载自己的标记。
8. 绑定层数按来源挂载的绑定层加一计算，超过 MaxBindLayers 返回 ErrBindBudget；来源挂载与目标父挂载必须属于同一命名空间。
9. 卸载或移动带有锁定标记的挂载，以及移动或卸载含有已锁定子挂载的未锁定挂载，一律返回 ErrLockedMount，挂载及其子树保持原位。
10. 移动未锁定挂载会连同整棵子树一起移动并返回新深度；把挂载移到自身子树内返回 ErrCycle；移动或卸载不存在的挂载返回 ErrMountNotFound，任何拒绝都不得改动深度与父指针。
11. 先移动再对挂载加锁定标记是允许的，加锁之后该挂载不能再被移动；根挂载加上锁定标记后，其子挂载仍要出现在 Mounts 的结果里，但任何会带走子挂载的操作都必须按锁定规则拒绝。
12. 快照保存命名空间、父链、整棵挂载树与全部锁定标记，恢复后标记数量不得减少；Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；Stats 报告命名空间数、挂载数、已锁定挂载数、标记总数与最大深度。

硬约束：子命名空间的建立与整棵挂载树、全部锁定标记的复制在同一步完成，并发克隆不得看到半棵树（并发/原子）；锁定标记只能在快照往返后保持或增加，任何路径都不得减少（快照/恢复、单调）；挂载深度、单挂载标记数与绑定层数都有上限，超限必须失败关闭（上限/预算）。

请交回子命名空间继承后的标记清单、锁定挂载被移动或卸载时的拒绝结果，以及一次快照恢复前后的标记数量对比。

## 运行方式

```bash
go test ./...
```
