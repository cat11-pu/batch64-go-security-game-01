# batch64-go-safety-vuln-04

模块路径：`gsb/batch64-go-safety-vuln-04`
包名：`task`
实现文件：`reserved_name_path_guard.go`
用例目录：`tests/`

## 题面

一批从外部清单导入的路径在写入共享目录后出现了两类相反的事故：有的条目把 aux.txt 当成普通文件成功建立，占据了本应属于设备名的位置；另一些条目只是末尾多了一个点或空格，就被当成新名字重复建立，覆盖了先前的内容。目录边界的判定也不可靠，/srv/appendix 被当成 /srv/app 之内的路径放行，越界的条目因此没有在下发前被拦住。范围是 gsb/batch64-go-safety-vuln-04 的 reserved_name_path_guard.go，包名 task，核心类型 ReservedNamePathGuard，负责按段解码、折叠大小写与尾部空格和点、判定保留设备名、按词法消解相对段，并按段比较根边界。

公开接口：NewReservedNamePathGuard(cfg PathGuardConfig) *ReservedNamePathGuard；Config() PathGuardConfig；Check(raw string) (PathDecision, error)；Register(raw string, kind PathKind) (PathDecision, error)；Normalize(raw string) (string, error)；IsReservedSegment(segment string) (bool, string)；WithinRoot(root, candidate string) (bool, error)；ResolveRelative(base, target string) (string, error)；Lookup(raw string) (PathRecord, bool)；Stats() PathGuardStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 空输入、只有分隔符或折叠后没有任何有效段时返回 ErrInvalidRequest；分隔符同时接受斜杠与反斜杠，规范化输出一律使用斜杠。
2. 每一段先做百分号解码；出现单独的百分号、非十六进制转义、解码出分隔符，或解码结果不是合法 UTF-8 时返回 ErrInvalidEncoding。
3. 解码后含有小于 0x20 或等于 0x7F 的字符返回 ErrControlCharacter；段内出现冒号返回 ErrAlternateDataStream，冒号无论来自字面还是转义都必须拦住。
4. 折叠按 Unicode 小写进行；尾部的空格与点要在保留名匹配之前反复去除，直到不再变化；段内部的点必须保留。
5. 折叠后的基名（第一个点之前的部分）属于 CON、PRN、AUX、NUL、COM1 到 COM9、LPT1 到 LPT9 时判定为保留设备名；带扩展名的写法同样拒绝，返回的规范设备名用大写。
6. 保留名判定对每一段生效，不只看最后一段；命中时返回 ErrReservedName，且不产生任何登记。
7. 相对段按词法消解，空段与点段丢弃，双点回退一级；绝对路径在根处不能再回退，相对路径回退超过起点时返回 ErrEscapesRoot。
8. 根边界比较先把根与候选都规范化，再逐段比较；候选与根相等或根的段序列是候选的前缀才算在界内，不得退化为字符串前缀比较。
9. 登记时区分文件与目录，但同一规范化路径只允许登记一次，第二次返回 ErrNameConflict 且不覆盖已有记录；成功登记分配从 1 开始递增的序号。
10. 段长度、路径深度与规范化后的总长度分别受配置约束，深度按段数计，超过时返回 ErrSegmentBudget、ErrDepthBudget、ErrPathBudget；恰好等于上限允许通过。
11. 判定结果要给出原始段、解码段、规范化段与保留名标记的逐段对应关系；路径被拒绝时仍返回已经处理完的段映射，并把接受标记置为假。
12. Check 只判定不登记；Register 判定通过后写入名字表；Lookup 先按同一规则规范化再查；Stats 把 Check 与 Register 都计入判定次数，并分别统计登记成功、拒绝、保留名命中与名称冲突；IsReservedSegment 等辅助方法不计入统计。

硬约束：名字表检查与写入必须在同一步完成，并发登记同一名称只能有一个成功；折叠、去尾与保留名匹配必须按固定顺序执行，不得先用原始字节比较再补做折叠；段长度、深度与总长度全部封顶；快照与恢复必须保留名字表、序号与计数，恢复对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

请交回保留设备名的判定结果与对应段映射、边界比较在相邻前缀上的结论，以及并发登记同名路径时的成功与冲突计数。

## 运行方式

```bash
go test ./...
```
