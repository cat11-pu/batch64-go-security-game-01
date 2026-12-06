# batch64-go-safety-sys-04

模块路径：`gsb/batch64-go-safety-sys-04`
包名：`task`
实现文件：`time_ns_offset_guard.go`
用例目录：`tests/`

## 题面

时间命名空间未能隔离启动时钟偏移，加入首个进程后偏移仍被改写，导致同一命名空间内的进程读到的启动时钟整体跳动；另一个进程从一个命名空间切换到另一个后，单调读数反而变小却未被拒绝；快照恢复后原本已固化的命名空间又允许设置偏移。问题集中在模块 gsb/batch64-go-safety-sys-04 的文件 time_ns_offset_guard.go 中，包名 task，核心类型 TimeNsOffsetGuard，负责命名空间偏移固化、成员集合、进程单调读数核对与时钟换算。

公开接口：NewTimeNsOffsetGuard(cfg TimeNsConfig) *TimeNsOffsetGuard；Config() TimeNsConfig；CreateNamespace(parentID, namespaceID string) error；SetOffset(namespaceID string, offset int64) error；Join(namespaceID, processID string, monotonic int64) (ClockReading, error)；Leave(processID string) error；Spawn(parentProcessID, childProcessID string) error；Tick(namespaceID string, delta int64) (ClockReading, error)；Read(namespaceID string) (ClockReading, error)；Namespace(namespaceID string) (NamespaceStatus, bool)；Process(processID string) (ProcessStatus, bool)；Stats() TimeNsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 命名空间标识为空返回 ErrInvalidRequest，重复返回 ErrNamespaceExists，父命名空间不存在返回 ErrNamespaceNotFound；命名空间数受 MaxNamespaces 限制，嵌套深度受 MaxDepth 限制，超限分别返回 ErrNamespaceBudget 与 ErrDepthBudget。
2. 新建命名空间偏移为 0、单调时钟为 0、成员为空、未固化；只有成员为空的命名空间可以设置偏移。
3. 偏移绝对值不得超过 MaxOffset，超限返回 ErrOffsetOutOfRange 且偏移不变；设置成功不改变固化状态与固化代际。
4. 首个成员加入时命名空间立即固化，固化代际加一；固化后即使成员全部离开，偏移也不可再改，再设置返回 ErrNamespaceFrozen；并发加入与设置偏移时，固化必须先于偏移写入生效，不得出现已固化却仍写入新偏移的结果。
5. 加入前要求进程与命名空间都存在、单调读数非负；进程加入后的读数不得小于其加入前的读数，否则返回 ErrMonotonicRegress 并保持原命名空间；进程从一个命名空间切换到另一个时同样按加入前读数核对。
6. 同一进程重复加入同一命名空间按成功处理，只更新读数，不重复增加成员计数。
7. 每个命名空间的成员数受 MaxMembers 限制，超限返回 ErrMemberBudget，进程不加入。
8. 派生进程继承父进程的命名空间与读数，不改变固化状态；父进程不存在返回 ErrProcessNotFound，子标识重复返回 ErrProcessExists。
9. 离开命名空间减少成员计数；离开后再次加入同一命名空间仍受固化状态约束。
10. Tick 按 delta 推进命名空间单调时钟，delta 为负返回 ErrInvalidRequest；Read 返回单调读数与按偏移换算的启动时钟读数，审计只能看到换算后的读数，结果不包含原始偏移字段。
11. Stats 返回命名空间数、已固化数、成员总数、进程数与最大深度。
12. 快照保留偏移、固化标记、固化代际、成员集合与进程读数；恢复时已固化状态与固化代际不得回退，成员集合与固化代际不一致的载荷按损坏拒绝；Restore 拒绝空或损坏载荷返回 ErrBadSnapshot，现有状态不变；Config 返回上限。

硬约束：偏移写入、固化标记与成员集合更新必须在同一步完成，不能出现成员已加入而偏移仍可写的中间态；进程加入后的单调读数不得小于加入前；偏移范围、成员数、命名空间数与嵌套深度都封顶；快照恢复不得让已固化的命名空间回到可配置状态。

结论需要覆盖首个成员加入前后的偏移与固化代际、一次单调读数回退被拒后进程仍留在原命名空间的证据，以及快照恢复后的成员集合。

## 运行方式

```bash
go test ./...
```
