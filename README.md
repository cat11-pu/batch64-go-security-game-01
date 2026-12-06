# batch64-go-safety-vuln-03

模块路径：`gsb/batch64-go-safety-vuln-03`
包名：`task`
实现文件：`glob_expansion_option_guard.go`
用例目录：`tests/`

## 题面

命令行装配把通配符展开结果直接拼进参数串，名为 `-rf` 的文件被解释成选项；名称里带空格的条目被再次分词；含上级段的模式仍然读到了受限根之外；目录快照在展开中途被替换，结果混合了两个版本。这类偏差让受限根内的文件名获得了超出其权限的选项语义，也破坏了参数装配的可重复性。需要在模块 `gsb/batch64-go-safety-vuln-03` 的文件 `glob_expansion_option_guard.go` 中，以包名 `task`、核心类型 `GlobExpansionOptionGuard` 重建通配符展开与选项终止符隔离。

公开接口：NewGlobExpansionOptionGuard(cfg GlobConfig) *GlobExpansionOptionGuard；Config() GlobConfig；AddDirectory(path string, entries []DirEntry) error；Generation() uint64；Freeze() uint64；Expand(pattern string) ([]string, error)；Assemble(binary string, options, patterns []string, generation uint64) (Assembly, error)；Check(a Assembly) error；Args(a Assembly) []string；Stats() GlobStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置要求 Root 非空、不以斜杠开头或结尾、不含空段与点段，各项上限为正；不满足时展开与装配都返回 ErrInvalidConfig。
2. AddDirectory 的路径必须等于 Root 或以 Root 加斜杠开头，不得含空段、点段或上级段，否则返回 ErrInvalidPath；条目名不得为空、不得含斜杠、不得是点或上级段，同一次登记内重名或条目数超过 MaxDirectoryEntries 返回 ErrInvalidEntry。
3. 每次成功登记目录都把代际加一；同一路径再次登记替换条目并继续增加代际；Generation 只增不减，Freeze 返回当前代际供装配绑定。
4. 模式不得为空、不得以斜杠开头、不得含反斜杠、不得含空段、点段或上级段，违反路径规则返回 ErrPatternEscape 且不读取任何目录；长度超过 MaxPatternBytes 返回 ErrPatternBudget。
5. 模式按斜杠分段，每段只能是字面量或包含星号与问号的通配段；星号匹配零个或多个字符但不跨段，问号匹配恰好一个字符；中间段命中的条目必须是目录。
6. 未开启 AllowHidden 时，以点开头的名称只能被同样以点开头的模式段命中；开启后通配段也可以命中这些名称。
7. 每个模式的结果按字典序排序并去重，目录条目与普通条目都作为结果，结果路径带 Root 前缀。
8. 单次展开结果数超过 MaxEntries 返回 ErrEntryBudget，结果总字节超过 MaxArgBytes 返回 ErrArgBudget，两种失败都不返回部分结果。
9. Assemble 按给定代际校验快照，代际不一致返回 ErrSnapshotChanged，即使代际变化后结果名称集合没有变化也必须拒绝；每个展开后的名称都作为独立参数，禁止再次分词，名称里的空格、分号与美元符号都按字面保留。
10. 任何以连字符开头的展开名称都必须放在选项终止符之后，选项终止符只插入一次且位于第一个这类结果之前，其后的所有展开结果同样留在终止符之后；连字符只按名称开头判定，出现在路径中段不触发终止符。
11. 空匹配不传入字面模式；模式与名称的匹配只看目录快照，不访问真实文件系统。
12. 装配结果一经生成就与代际绑定并密封，不得再插入新参数；Check 对过期装配返回 ErrSnapshotChanged；快照保存目录表、条目表、代际与统计，恢复后 Generation 与展开结果必须一致；无法识别的载荷返回 ErrBadSnapshot。

硬约束：展开结果序列与快照代际绑定后必须一次密封，装配中途不得插入新条目（并发/原子）；选项终止符必须先于任何名称以连字符开头的展开结果（顺序）；展开条目数、单次模式长度与总参数字节都有上限，超限必须失败关闭（上限/预算）。

请交回带连字符名称在参数序列中的位置、含空格名称的参数个数，以及快照代际变化前后的装配结论。

## 运行方式

```bash
go test ./...
```
