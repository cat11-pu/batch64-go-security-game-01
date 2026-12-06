# batch64-go-safety-vuln-01

模块路径：`gsb/batch64-go-safety-vuln-01`
包名：`task`
实现文件：`tiff_ifd_chain_guard.go`
用例目录：`tests/`

## 题面

图像文件在目录链上出现两类越界：某个目录声明的条目数乘以条目宽度后得到超出文件长度的值，解析器却继续按声明值读取；条目值偏移加上类型宽度与声明数量的乘积越过文件末尾；下一个目录偏移又指回已经读过的目录，递归没有终点。这样的读取会让沙箱中的解码服务失去隔离保证，也可能把相邻内容当成图像数据。需要在模块 `gsb/batch64-go-safety-vuln-01` 的文件 `tiff_ifd_chain_guard.go` 中，以包名 `task`、核心类型 `TiffIfdChainGuard` 重建目录链的偏移边界核对。

公开接口：NewTiffIfdChainGuard(cfg TiffConfig) *TiffIfdChainGuard；Config() TiffConfig；Parse(data []byte) (TiffSummary, error)；Reset()；Directories() []IfdInfo；Tags() []TagEntry；Strips() []StripRange；Stats() TiffStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置中的 MaxDirectories、MaxEntries、MaxDepth、MaxDecodedBytes、MaxStrips 必须为正，否则返回 ErrInvalidConfig；文件头不足八字节、魔数不是 42 时返回 ErrInvalidHeader；字节序不是 II 或 MM 时返回 ErrBadByteOrder；首个目录偏移为零表示没有目录，返回空摘要且不报错。
2. 目录偏移必须落在文件内，目录头两字节的条目数乘十二再加四字节下一目录偏移后不得越过文件末尾，否则返回 ErrOffsetOutOfBounds。
3. 条目值占用的字节数为类型宽度乘声明数量；乘积超过整个文件长度时返回 ErrEntryOverflow，不得先截短再取偏移；条目类型只接受 1、2、3、4、5 五种宽度，其他类型返回 ErrUnknownType。
4. 乘积不超过四字节时值内联在条目里；超过四字节时值偏移加乘积必须落在文件内，恰好等于文件末尾视为合法，越过末尾返回 ErrValueOutOfBounds。
5. 目录链的下一目录偏移为零表示结束；非零时必须先登记到已访问集合，重复登记返回 ErrCycle；任何回指都不得继续解析。
6. 子目录条目只接受长整型，其值按声明数量解析为偏移数组；每个子目录在进入前扣减深度，超过 MaxDepth 返回 ErrDepthBudget。
7. 子目录偏移同样进入已访问集合，同一目录被两个子目录条目重复指向时按成环处理并拒绝，不得重复解析。
8. 条带偏移与条带字节数按目录配对，两边的数量必须相等，否则返回 ErrStripMismatch；每一对范围必须落在文件内，且与已经登记的任何条带范围不重叠，重叠返回 ErrStripOverlap。
9. 解码字节数按条带字节数累加，超过 MaxDecodedBytes 返回 ErrDecodeBudget；条带数量超过 MaxStrips 返回 ErrStripBudget；目录总数与条目总数分别受 MaxDirectories 与 MaxEntries 约束。
10. 偏移登记与预算扣减在同一步完成，任何拒绝都不得留下只登记了一半的目录，也不得重复扣减同一段预算。
11. 条目计数为零时仍要读取并校验下一目录偏移，不能因为目录为空就跳过链尾检查。
12. 快照保存目录列表、条目列表、条带列表与统计计数，恢复后这三个列表必须与快照一致；Reset 清空报告；任何解析失败都不得留下部分报告，且失败次数要计入 Stats。

硬约束：偏移登记与边界预算扣减必须原子完成，失败时整次解析不留下部分报告（并发/原子）；目录数、条目数、递归深度、条带数与解码字节数全部封顶，超限必须失败关闭（上限/预算）；条目计数与宽度的乘法必须先做溢出判断再取偏移，校验顺序不得颠倒（顺序）。

请交回目录链的访问顺序、成环与越界各自的拒绝位置，以及一次成功解析后的目录、条目与条带计数。

## 运行方式

```bash
go test ./...
```
