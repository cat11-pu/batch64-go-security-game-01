# batch64-go-safety-sys-02

模块路径：`gsb/batch64-go-safety-sys-02`
包名：`task`
实现文件：`aslr_disable_guard.go`
用例目录：`tests/`

## 题面

执行上下文在关闭地址空间随机化后派生新进程，子进程继承了关闭状态，随后执行的带 setuid 位置位的程序仍在关闭随机化的情况下运行；另一个上下文以普通权限请求关闭随机化却直接成功，事后审计无法区分哪些执行发生在关闭状态。问题集中在模块 gsb/batch64-go-safety-sys-02 的文件 aslr_disable_guard.go 中，包名 task，核心类型 AslrDisableGuard，负责执行上下文的随机化标志、置位代际、派生继承与执行前的强制恢复。

公开接口：NewAslrDisableGuard(cfg AslrConfig) *AslrDisableGuard；Config() AslrConfig；Spawn(parentID, childID string) error；RequestDisable(contextID string, privileged bool) error；Enable(contextID string) error；Execute(contextID string, spec ProgramSpec) (ExecResult, error)；Status(contextID string) (ContextStatus, bool)；Contexts() []ContextStatus；Stats() AslrStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 构造时建立标识为 root 的执行上下文，随机化开启、置位代际为 1；上下文标识为空返回 ErrInvalidRequest，标识重复返回 ErrContextExists，父上下文不存在返回 ErrContextNotFound。
2. 上下文数量受 MaxContexts 限制，达到上限后派生返回 ErrContextBudget，且不建立新上下文、不改变现有代际。
3. 只有特权调用可以请求关闭随机化；普通调用返回 ErrNotPrivileged，随机化保持开启且代际不变。
4. 已关闭时再次请求关闭返回 ErrAlreadyDisabled；对已开启上下文执行开启操作是幂等的，不推进代际；关闭或重新开启成功时置位代际加一。
5. 派生上下文继承父上下文的随机化标志与置位代际，继承结果只取决于派生时的标志，派生之前是否执行过普通程序都不影响；父上下文不存在返回 ErrContextNotFound。
6. 执行普通程序保留当前标志与代际；执行带 setuid 或 setgid 位置位的程序，或带文件能力的程序时，必须先恢复随机化为开启并推进代际，再记录执行结果。
7. 同一次执行只推进一次代际，程序同时带 setuid 位与文件能力时也只按一次强制恢复计入；执行结果包含上下文、程序名、执行后的标志与代际，以及本次是否发生强制恢复。
8. 每个上下文的执行记录受 MaxExecutions 限制，达到上限返回 ErrExecBudget，且不写入记录、不改变标志与代际。
9. Stats 返回上下文数、已关闭上下文数、执行记录数、强制恢复次数与当前最大置位代际。
10. 快照保留全部上下文的标志、代际、执行记录与强制恢复次数；恢复时已关闭标志取恢复前与快照的与，代际取两者较大值，恢复只能收紧、不能放宽随机化。
11. Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有状态不变。
12. Config 返回构造时的上限。

硬约束：标志写入与执行判定必须在同一临界区完成，不能出现标志已关但执行仍按开启判定的中间态；特权程序执行必须先恢复随机化再切换映像；置位代际、上下文数与每个上下文的执行记录都封顶；快照往返后代际不得回退，也不能借恢复放宽标志。

结果应包含关闭随机化后执行特权程序前后的标志与代际变化、并发关闭与执行时强制恢复的次数，以及快照往返后的上下文清单。

## 运行方式

```bash
go test ./...
```
