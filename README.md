# batch64-go-safety-vuln-05

模块路径：`gsb/batch64-go-safety-vuln-05`
包名：`task`
实现文件：`signal_handler_reentry_guard.go`
用例目录：`tests/`

## 题面

一次采集程序的异步信号路径出现了难以复现的故障：处理器还在执行时同一信号连续到达，第二次进入覆盖了第一次尚未保存的待处理计数，退出前少排空了一次；处理器内部顺手取了一把普通锁，主流程随后在同一把锁上停住；另一个处理器提前返回后，先前屏蔽的信号没有恢复，后续投递全部丢失。范围是 gsb/batch64-go-safety-vuln-05 的 signal_handler_reentry_guard.go，包名 task，核心类型 SignalHandlerReentryGuard，负责处理器注册与声明校验、待处理位图与合并计数、进入深度与屏蔽帧的逐层恢复。

公开接口：NewSignalHandlerReentryGuard(cfg SignalConfig) *SignalHandlerReentryGuard；Config() SignalConfig；Register(spec HandlerSpec) error；Deliver(signal string) (Delivery, error)；Complete(signal string) error；Drain(signal string) (int, error)；Invoke(signal string, op HandlerOp) error；PushMask(signal string) error；PopMask(signal string) error；Masked(signal string) bool；State(signal string) (HandlerState, bool)；Stats() SignalStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 注册要求信号标识非空、至少声明一个操作；空标识或空操作返回 ErrInvalidRequest，重复注册返回 ErrHandlerExists。
2. 声明中包含取锁或分配这类不可重入操作时，注册直接返回 ErrUnsafeOperation；登记成功后才允许投递。
3. 投递未知信号返回 ErrHandlerUnknown；处理器正在运行或待处理位仍然置位时，同一信号的再次到达只置待处理位并合并计数，返回延迟结果，不得进入处理器，也不得增加进入深度。
4. 同一信号在处理器执行中的到达只累计待处理计数；待处理位未清除前，即使处理器已经完成，也不得再次进入。
5. 排空只能在没有任何处理器运行时执行；处理器内调用排空返回 ErrInHandler。排空先清待处理位再返回合并计数，之后才允许新的进入。
6. 处理器完成时把完成标记置位、退出深度减一并恢复自己压入的屏蔽帧；没有运行中的处理器时返回 ErrNotInHandler；完成顺序必须与进入顺序相反，否则返回 ErrHandlerOrder；不同信号在处理器内嵌套到达时各占一层，内层必须先完成；即使待处理位仍未清除，提前完成也必须恢复本层屏蔽。
7. 进入深度与屏蔽帧层数都受 MaxNestingDepth 约束，超过返回 ErrNestingBudget，恰好等于上限允许通过。
8. 屏蔽帧按后进先出恢复：压入时记住前一层，弹出时必须与最近一层同名，名字不符返回 ErrMaskOrder，没有任何帧时返回 ErrMaskEmpty。
9. 处理器内只能调用注册时声明的操作；调用取锁或分配一律返回 ErrUnsafeOperation 并计入违规，调用未声明的操作返回 ErrUndeclaredOperation 并计入违规。
10. 声明的安全操作只有置待处理位、合并计数与置完成标记三种；在处理器外调用返回 ErrNotInHandler。
11. State 返回登记、运行、进入深度、待处理、合并计数、完成与屏蔽标记；Stats 统计投递、进入、延迟、违规、排空次数与观察到的最深进入深度，ResetStats 清零全部计数。
12. 待处理计数达到单信号上限后不再增长，并以 ErrPendingBudget 失败关闭，待处理位保持置位。

硬约束：待处理位置位与计数合并在同一步完成，同一信号的并发投递只能进入一次；排空必须先清位再放开新的进入；屏蔽帧只能按后进先出逐层恢复，不得整体清空；进入深度、屏蔽层数、待处理计数与延迟条目全部封顶；快照与恢复必须保留待处理位、合并计数、进入栈、屏蔽帧与计数，恢复对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

请交回同一信号重复投递时的进入与延迟计数、屏蔽帧逆序恢复的逐步结论，以及并发投递下只进入一次的计数。

## 运行方式

```bash
go test ./...
```
