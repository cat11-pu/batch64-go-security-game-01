# batch64-go-safety-vuln-07

模块路径：`gsb/batch64-go-safety-vuln-07`
包名：`task`
实现文件：`json_duplicate_key_guard.go`
用例目录：`tests/`

## 题面

一份配置对象里同一个成员键写了两遍，读取方按后出现的值生效，权限字段因此被悄悄替换成了更宽松的一项；另一份对象用转义写法和字面写法各写了一次同一个键，按原始字节比较的实现没有认出它们是同一个名字；还有一份对象的键里带着不完整的代理对，解码后成了乱码，后续的值解析才报错，已经太晚。范围是 gsb/batch64-go-safety-vuln-07 的 json_duplicate_key_guard.go，包名 task，核心类型 JsonDuplicateKeyGuard，负责对象成员键的解码与归一、重复判定、嵌套对象的独立键表以及解析预算。

公开接口：NewJsonDuplicateKeyGuard(cfg JsonConfig) *JsonDuplicateKeyGuard；Config() JsonConfig；Parse(data []byte) (JsonDocument, error)；Validate(data []byte) error；DecodeKey(literal string) (KeyRecord, error)；CanonicalKey(literal string) (string, error)；KeysAt(data []byte, path string) ([]KeyRecord, error)；Stats() JsonStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 空输入返回 ErrInvalidRequest；顶层可以是对象、数组或标量，只有对象成员键参与重复判定。
2. 结构校验覆盖括号配对、冒号与逗号的顺序、字符串闭合和尾随内容，违反返回 ErrMalformedJson。
3. 键解码支持引号、反斜杠、斜杠、退格、换页、换行、回车、制表与四位数十六进制转义；其他转义或长度不足的十六进制转义返回 ErrInvalidEscape。
4. 高位代理必须后接低位代理才能拼成一个字符，孤立的低位代理、缺少低位的高位代理都返回 ErrInvalidSurrogate；完整的代理对在键解码阶段拼成一个字符，不保留两段转义。
5. 原始字节必须是合法 UTF-8，过长编码与其他非法序列返回 ErrInvalidEncoding；字符串内不允许出现未转义的控制字符，违反返回 ErrControlCharacter。
6. 每个成员键先解码再归一到规范形式，重复判定按归一结果进行，不按原始字节比较；同一对象内字面写法与转义写法归一后相同即判重复。
7. 重复键整条对象拒绝并返回 ErrDuplicateKey，不得让后出现的值覆盖先出现的值；错误要带上对象路径、键与字节偏移。
8. 每个对象各自维护键表，键表的顺序与源文档一致；只有同一对象内重复才算重复。
9. 嵌套深度受 MaxDepth 约束，超过返回 ErrDepthBudget；深度按容器层数计，顶层对象为第一层。
10. 单个对象的键数受 MaxKeysPerObject 约束，超过返回 ErrKeyBudget；整份文档解码后的键字节总数受 MaxDecodedBytes 约束，超过返回 ErrByteBudget。
11. KeysAt 按路径返回目标对象的键记录，根对象路径为 $，成员为 $.名字，数组元素为 $[下标]；路径指向非对象或不存在返回 ErrPathNotFound，路径语法不合法返回 ErrInvalidRequest。
12. Stats 统计解析次数、接受次数、拒绝次数、重复键次数与观察到的最深深度；快照与恢复保留配置与计数，恢复对空载荷或无法识别的载荷返回 ErrBadSnapshot。

硬约束：键归一、重复判定与键表写入必须在同一步完成，失败的对象不得留下半个键表；键必须先解码归一再去重，不得按原始字节比较；嵌套深度、单对象键数与解码字节数全部封顶；同一输入无论解析多少次都必须得到同一对象表与同一最深深度。同一键以不同转义大小写形式出现时按归一结果处理；重复键位于不同嵌套层级时各自独立，不算冲突。

请交回转义键与字面键归一后的重复判定结论、不完整代理对被拒绝时所在的阶段，以及嵌套对象各自的键表内容。

## 运行方式

```bash
go test ./...
```
