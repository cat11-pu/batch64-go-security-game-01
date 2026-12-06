# batch64-go-safety-sys-11

模块路径：`gsb/batch64-go-safety-sys-11`
包名：`task`
实现文件：`pidfd_generation_guard.go`
用例目录：`tests/`

## 题面

目标进程退出后，句柄仍把信号发给复用了同一标识的新进程；复制句柄后关闭其中一个副本，另一个副本也被判为失效；快照恢复后旧代际的句柄重新可用。这些现象破坏了进程隔离与代际核对。需要在模块 `gsb/batch64-go-safety-sys-11` 的文件 `pidfd_generation_guard.go` 中实现包名 `task`、核心类型 `PidfdGenerationGuard` 的进程句柄保护：进程登记、启动代际、句柄打开与复制、信号发送、等待回执与快照恢复。

公开接口：NewPidfdGenerationGuard(cfg PidfdConfig) *PidfdGenerationGuard；Config() PidfdConfig；Spawn(pid int) (ProcessInfo, error)；Exit(pid int, exitCode int) error；OpenHandle(pid int) (HandleInfo, error)；DupHandle(handleID uint64) (HandleInfo, error)；CloseHandle(handleID uint64) error；Signal(handleID uint64, signal int) (SignalResult, error)；SignalProcess(pid int, startGeneration uint64, signal int) (SignalResult, error)；Wait(handleID uint64) (WaitReceipt, error)；PollWait(receiptID uint64) (WaitReceipt, bool)；CancelWait(receiptID uint64) error；HandleStatus(handleID uint64) (HandleInfo, bool)；ProcessStatus(pid int) (ProcessInfo, bool)；Stats() PidfdStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 进程标识必须为正；同一标识仍在运行时重复登记返回 ErrProcessExists；每次登记生成单调递增的启动代际，超过 MaxGeneration 返回 ErrGenerationExhausted；标识被复用后必须得到更高的代际，不得沿用旧值。
2. Exit 对未知进程返回 ErrProcessNotFound，对已退出进程返回 ErrAlreadyExited；退出状态写入、退出码记录、该代际全部句柄失效与匹配等待回执的解析必须在一步内完成。
3. OpenHandle 只接受运行中的进程；每个进程的活动句柄数受 MaxHandlesPerProcess 约束，超出返回 ErrHandleBudget；句柄标识与打开代际单调递增，句柄保存进程标识、启动代际与打开代际。
4. DupHandle 对未知句柄返回 ErrHandleNotFound；副本共享同一进程标识、启动代际与失效状态，Copies 反映同一失效组的存活副本数；关闭一个副本不得影响其他副本。
5. CloseHandle 对未知句柄返回 ErrHandleNotFound；关闭一个副本只减少存活副本数，最后一个副本关闭后移除句柄；已退出的句柄允许关闭，用于清理。
6. Signal 要求信号值大于零、句柄存在；目标已退出时返回 ErrProcessExited，结果中 Delivered 为 false、Exited 为 true，并累计拒绝；目标活动时投递成功并累计信号数。
7. SignalProcess 必须同时匹配进程标识与启动代际；进程不存在返回 ErrProcessNotFound，代际不符返回 ErrGenerationMismatch 并累计拒绝，代际相符但已退出返回 ErrProcessExited。
8. Wait 对未知句柄返回 ErrHandleNotFound；目标已退出时直接返回已退出的回执且不占等待预算；目标运行时创建回执，活动回执数受 MaxWaiters 约束，超出返回 ErrWaiterBudget。
9. PollWait 返回回执副本；已解析回执只能取走一次，取走后再次轮询返回 false；未解析回执可重复轮询且保持活动。
10. CancelWait 对未知或已取走的回执返回 ErrReceiptNotFound；撤销活动回执必须释放等待预算，之后可以重新登记等待。
11. HandleStatus 返回进程标识、启动代际、打开代际、活动标记、退出标记与存活副本数；ProcessStatus 返回启动代际、退出标记与退出码；Stats 汇总进程数、运行数、退出数、句柄数、活动句柄数、信号数、拒绝数与等待数，供审计核对。
12. 快照必须保留进程记录、上次登记的启动代际、句柄及其副本关系、打开代际与等待回执，不保留任何可执行引用；恢复后不得复活已退出句柄，也不得让旧代际句柄匹配复用标识的新进程；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：退出状态写入、句柄失效与回执解析必须在一步内完成，并发信号只能看到完整活动或完整退出的句柄（并发/原子）；启动代际全局单调递增，标识复用不得沿用旧代际，旧句柄不得命中新进程（单调/顺序）；每进程句柄数、代际宽度与活动等待回执都封顶，越界必须失败关闭（上限/预算）；快照往返保留代际计数器与副本关系，恢复后旧代际仍被拒绝（快照/恢复）。

请交回目标退出后旧句柄的信号结论、标识复用后新旧代际的匹配结果，以及等待回执在退出时的解析状态。

## 运行方式

```bash
go test ./...
```
