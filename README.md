# batch64-go-safety-vuln-08

模块路径：`gsb/batch64-go-safety-vuln-08`
包名：`task`
实现文件：`avro_schema_resolution_guard.go`
用例目录：`tests/`

## 题面

同一份对象先用旧模式写入，再用新模式读取，结果出现了两种偏差：读取方新增了带默认值的字段，解码结果里却是空串；另一个字段只改了别名，整条记录却被拒绝。联合字段的分支序号超出写入方实际分支数时，解码没有立刻失败，而是把记录当成了别的分支；还有一次，两个命名定义互相引用，展开过程没有停下来。范围是 gsb/batch64-go-safety-vuln-08 的 avro_schema_resolution_guard.go，包名 task，核心类型 AvroSchemaResolutionGuard，负责读写模式字段匹配、联合分支选择、命名引用展开与固定解析计划。

公开接口：NewAvroSchemaResolutionGuard(cfg SchemaConfig) *AvroSchemaResolutionGuard；Config() SchemaConfig；RegisterNamed(name string, schema Schema) error；Resolve(writer, reader Schema) (ResolutionPlan, error)；Compatible(writer, reader Schema) (bool, error)；SelectBranch(union Schema, index int) (Schema, error)；Decode(plan ResolutionPlan, values map[string]string) (map[string]string, error)；Stats() SchemaStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 写入模式与读取模式的类别必须合法；记录名必须等于读取方名称或出现在读取方别名中，否则返回 ErrNameMismatch。
2. 字段先按名字精确匹配，再按读取方字段的别名匹配；别名匹配区分大小写，计划按读取方字段顺序排列，与写入方声明顺序无关。
3. 找不到对应写入方字段时，读取方字段必须声明默认值，否则返回 ErrMissingDefault；声明了默认值的字段在计划里标记为填充，解码时写入该默认值。
4. 写入方多出来的字段不进入计划，解码输出只包含读取方字段名。
5. 基本类型同类别可读，整型可以提升为长整型；缩小方向以及其他跨类别组合返回 ErrTypeMismatch，Compatible 对不兼容组合返回假且不报错。
6. 联合字段要求写入方与读取方都是联合，写入方每个分支都必须能在读取方找到兼容分支，否则返回 ErrUnionBranch；空联合返回 ErrInvalidRequest；任一侧分支数超过 MaxBranches 返回 ErrBranchBudget。
7. 联合分支按写入方索引选择，索引为负或达到分支数返回 ErrUnionIndex；索引范围有效之后，选定分支还必须与写入方该位置的分支兼容。
8. 命名引用按登记表展开，未登记的引用返回 ErrNamedUnknown；纯引用链在到达记录定义之前形成环返回 ErrNamedCycle；记录通过字段自引用时按深度预算截断并标记为递归叶子，不按错误处理。
9. 展开深度受 MaxDepth 约束，顶层模式算第一层，每进入一个记录或命名引用加一层，超过返回 ErrDepthBudget；计划字段总数受 MaxFields 约束，超过返回 ErrFieldBudget；恰好等于上限允许通过。
10. 计划必须在解码前定型：解码只读取计划里的映射与默认值，之后再修改模式对象不得改变本次解码结果。
11. 解码要求每个非填充字段都有写入方取值，缺值返回 ErrMissingValue；解码值总字节数受 MaxDecodedBytes 约束，超过返回 ErrValueBudget；输出只含读取方字段名。
12. Stats 统计解析成功、解析拒绝与解码次数，注册不计入计数；快照与恢复保留命名登记表、配置与计数，恢复对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：字段映射与默认值必须在 Resolve 内一次性定型，解码阶段不得重新查表或改映射；联合分支必须先按写入方索引选定再解码，顺序不得颠倒；展开深度、字段总数、分支数与解码字节数全部封顶；同一组写入与读取模式无论解析多少次都必须得到同一计划与同一字段顺序。

请交回别名匹配与默认值填充后的计划内容、联合索引越界时的拒绝结论，以及纯引用成环与递归自引用两种情形的差别。

## 运行方式

```bash
go test ./...
```
