# batch64-go-safety-sys-06

模块路径：`gsb/batch64-go-safety-sys-06`
包名：`task`
实现文件：`cpuset_migration_fence.go`
用例目录：`tests/`

## 题面

任务迁入控制组后仍运行在祖先集合之外的处理器上，控制组的隔离边界没有生效，内存页落在目标集合未包含的节点却未被告警；目标组的内存节点集合已经为空，迁移却仍然成功并留下部分更新的亲和。问题集中在模块 gsb/batch64-go-safety-sys-06 的文件 cpuset_migration_fence.go 中，包名 task，核心类型 CpusetMigrationFence，负责有效集合计算、任务挂载、内存页节点核对与一步提交的迁移。

公开接口：NewCpusetMigrationFence(cfg CpusetConfig) *CpusetMigrationFence；Config() CpusetConfig；CreateGroup(groupID, parentID string) error；SetCPUs(groupID string, cpus []int) error；SetMemoryNodes(groupID string, nodes []int) error；Effective(groupID string) ([]int, []int, error)；AttachTask(taskID, groupID string, pages []PageRef) error；Migrate(taskID, targetGroupID string) (MigrationResult, error)；Task(taskID string) (TaskStatus, bool)；Group(groupID string) (GroupStatus, bool)；SetCPUOnline(cpu int, online bool) error；Stats() CpusetStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 构造时建立标识为 root 的控制组，允许集合为 0 到 MaxCPUs-1 的处理器与 0 到 MaxNodes-1 的内存节点；组标识为空返回 ErrInvalidRequest，重复返回 ErrGroupExists，父组不存在返回 ErrGroupNotFound。
2. 控制组数量受 MaxGroups 限制，超限返回 ErrGroupBudget；新建组的初始允许集合与根组相同。
3. SetCPUs 与 SetMemoryNodes 接受任意组内集合，元素越界返回 ErrInvalidCPU 或 ErrInvalidNode，重复元素按一次计；输入空集合是合法的。
4. 有效处理器集合是自身使用权限与所有祖先使用权限的交集，有效内存节点集合同理；结果按升序去重。
5. 迁入前必须先计算目标组的有效集合，再判断两个集合是否非空；任一为空整次迁移拒绝，分别返回 ErrEmptyCPUSet 与 ErrEmptyNodeSet。
6. 任务已固定的内存页所在节点必须全部包含于目标有效内存节点集合；任一页越界返回 ErrPageNodeFence，任务保持原组与原亲和；任务内存页跨多个节点时，每个节点都必须落在目标集合内。
7. 迁移把处理器亲和、内存节点亲和与组归属在同一步提交；任一步失败都不留下部分更新。
8. 迁移到当前组按重新核对处理，条件满足时按目标有效集合重写亲和。
9. 目标组任务数受 MaxTasksPerGroup 限制，超限返回 ErrGroupTaskBudget，任务保持原位。
10. 挂载任务时同样要求目标有效集合非空，页数与单任务内存页数受 MaxPagesPerTask 限制，全局任务数受 MaxTasks 限制。
11. SetCPUOnline 把处理器从在线集合移除或加回；有效集合只包含在线处理器，已有的组允许集合不被改写；在线处理器被移除到使某组有效集合为空时，该组不再接受迁移。
12. 祖先集合收紧后，已迁入任务保留原亲和，直到下一次迁移重新裁决；Stats 返回组数、任务数、成功迁移次数与拒绝次数；快照保留组允许集合、在线集合、任务页、归属、迁移与拒绝计数，恢复后有效集合按恢复后的层级重新计算；Restore 拒绝空或损坏载荷返回 ErrBadSnapshot，现有状态不变；Config 返回上限。

硬约束：有效集合计算必须先于非空判断，处理器亲和、内存节点亲和与组归属必须在同一步提交，不能出现组已切换而亲和未改的中间态；任一条件不满足时整次迁移拒绝且不留下部分更新；单组处理器数、内存节点数、组数、任务数与单任务内存页数都封顶；快照恢复后有效集合必须按恢复后的层级重新计算。

材料需列出目标集合为空与页节点越界两次拒绝后任务的组归属与亲和、处理器下线后的有效集合，以及快照恢复后的层级交集结果。

## 运行方式

```bash
go test ./...
```
