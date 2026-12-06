# batch64-go-safety-vuln-02

模块路径：`gsb/batch64-go-safety-vuln-02`
包名：`task`
实现文件：`protobuf_wire_depth_guard.go`
用例目录：`tests/`

## 题面

协议消息在字段边界上出现偏差：字段号为零的消息没有被拒绝；线类型为三或四的字段被当成变长字段继续读取；变长字段声明的长度大于剩余字节时仍按声明长度取走数据；嵌套消息一层层进入，没有深度上限，字段预算与解码字节预算也没有随层级累计。解析器因此可能读到消息之外的内容，破坏解码隔离，攻击者可以用一条短消息触发大量解析工作。需要在模块 `gsb/batch64-go-safety-vuln-02` 的文件 `protobuf_wire_depth_guard.go` 中，以包名 `task`、核心类型 `ProtobufWireDepthGuard` 重建字段键解析与嵌套深度核对。

公开接口：NewProtobufWireDepthGuard(cfg WireConfig, schema map[int]WireKind) *ProtobufWireDepthGuard；Config() WireConfig；Schema() map[int]WireKind；Decode(data []byte) (WireReport, error)；Fields() []DecodedField；Field(number int) (DecodedField, bool)；Stats() WireStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置中的 MaxDepth、MaxFields、MaxDecodedBytes、MaxVarintBytes 必须为正且 MaxVarintBytes 不超过十，声明表中的字段号必须为正且类型在五种之内，否则返回 ErrInvalidConfig 或 ErrInvalidSchema；键按变长整数读取，字段号为零返回 ErrZeroField，字段号超过 2^29-1 返回 ErrFieldNumber；线类型只接受零、一、二、五，其余返回 ErrWireType。
2. 已知字段的线类型必须与声明类型一致，数值字段的打包形式除外；不一致返回 ErrWireTypeMismatch；未知字段按线类型跳过并计入字段预算，不得按已知类型解释。
3. 变长整数最多十字节且不超过 MaxVarintBytes，超过返回 ErrVarintTooLong；数据提前结束返回 ErrTruncated；多字节且末字节为零的非最短编码返回 ErrVarintNotMinimal。
4. 定宽六十四位与三十二位字段分别要求八个与四个字节，不足返回 ErrTruncated；值按小端序读入 DecodedField 的 Value。
5. 变长字段的长度必须不大于剩余字节，否则返回 ErrLengthTooLong；长度恰好等于剩余字节时合法。
6. 已知嵌套消息字段只接受线类型二，进入前扣减深度；超过 MaxDepth 返回 ErrDepthBudget；嵌套内部的字段同样受字段数约束，嵌套载荷整体计入解码字节预算。
7. 解码字节按每个字段值占用的字节累加；嵌套消息按声明长度计一次，内部字段不再重复累加；超过 MaxDecodedBytes 返回 ErrDecodeBudget。
8. 字段总数在整条消息的所有层级上累计，超过 MaxFields 返回 ErrFieldBudget；任何拒绝都让整条消息无效，不返回部分字段。
9. 同一单值字段重复出现时以最后一次出现的值为准，但每次出现都要计入字段预算；Field 按字段号返回最后一次记录。
10. 已知重复数值字段同时出现打包与非打包两种形式时，两种形式都接受并按字段号合并记录，不因为形式混用而拒绝整条消息。
11. 未知的变长字段长度正好耗尽剩余字节时按跳过处理，不再期待后续字段。
12. 快照保存字段列表、报告与统计，恢复后 Fields 与 Stats 必须一致；Reset 清空；无法识别的载荷返回 ErrBadSnapshot 且现有状态不变；Config 与 Schema 返回构造时的配置与声明表副本。

硬约束：长度扣减与嵌套进入必须原子完成，不能先进入再判断预算（并发/原子）；线类型核对必须先于读取值，字段号与变长整数的最短编码判断必须先于取值（顺序）；嵌套深度、字段数、解码字节与变长整数长度全部封顶，超限必须失败关闭（上限/预算）。

请交回一条嵌套消息的字段层级、深度超限与长度越界各自的拒绝位置，以及快照恢复前后的字段计数。

## 运行方式

```bash
go test ./...
```
