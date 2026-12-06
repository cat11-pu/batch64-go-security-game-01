# batch64-go-safety-vuln-10

模块路径：`gsb/batch64-go-safety-vuln-10`
包名：`task`
实现文件：`ldap_filter_escape_guard.go`
用例目录：`tests/`

## 题面

目录查询过滤器由多个片段拼成时出现了谓词结构错乱：值里同时带有右括号与通配符，片段先拼接后转义，重解析时原来的一个等值谓词变成了两个条件；属性描述符带了未允许的选项仍然被放行；空字节和非法编码进入了组装缓冲，直到查询端才暴露；过滤器长度与嵌套深度没有封顶，超长输入把整个查询拖垮。需要在模块 gsb/batch64-go-safety-vuln-10 的文件 ldap_filter_escape_guard.go 中实现包名 task、核心类型 LdapFilterEscapeGuard 的过滤器守卫，把编码校验、转义、组装、重解析与预算检查收进同一条防护路径，并形成准入策略。

公开接口：NewLdapFilterEscapeGuard(cfg FilterConfig) *LdapFilterEscapeGuard；Config() FilterConfig；AllowAttribute(name string) error；AllowOption(option string) error；ValidateValue(value string) error；EscapeValue(value string) (string, error)；Build(predicate FilterPredicate) (string, error)；Parse(filter string) (FilterPredicate, error)；Validate(filter string) error；Stats() FilterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 属性基名与选项都必须非空并去重登记；空名称返回 ErrInvalidRequest，重复登记同一名称视为成功。
2. 原始值必须先做编码校验再做特殊字符替换：含空字节或非法编码返回 ErrInvalidValue，长度超过 MaxValueLength 返回 ErrValueTooLong，校验失败的值不得进入组装缓冲。
3. 转义必须在组装之前完成，不能先拼接后替换；反斜杠、星号、左右括号按目录查询过滤器约定编码为两位十六进制转义，空值允许存在。
4. 等值谓词输出为 (属性=转义值)，存在谓词输出为 (属性=*)；存在谓词不得携带值与子节点，违反返回 ErrInvalidRequest。
5. 与、或节点至少带一个子节点，非节点必须恰好带一个子节点，输出分别为 (&...)、(|...)、(!...)；节点类型未知或子节点数量不符返回 ErrInvalidRequest。
6. 属性描述符由基名与分号分隔的选项组成，基名必须在允许集合内，每个选项也必须在允许集合内；基名不符返回 ErrAttributeNotAllowed，选项不符返回 ErrOptionNotAllowed；Validate 与 Build 使用同一套描述符核对。
7. 组装与解析都按同一深度上限；组装前统计属性描述符个数，超过 MaxAttributes 返回 ErrAttributeBudget；嵌套深度超过 MaxDepth 返回 ErrDepthExceeded。
8. 组装完成后长度超过 MaxFilterLength 返回 ErrFilterTooLong，整条拒绝，不返回半条过滤器。
9. 组装完成后必须重新解析并核对谓词结构，结构与输入不一致返回 ErrInvalidFilter；转义过的值在重解析后必须恢复为原始值。
10. 属性选项的大小写与重复出现按登记语义处理，同一描述符内重复选项只计一次；不同转义层之间的二次解码不得改变谓词结构或属性描述符。
11. 值中同时出现右括号与通配符时，重解析后仍必须保持单个等值谓词，不能被解释成节点边界或通配匹配。
12. 成功组装与拒绝分别计数；快照保留配置、属性与选项允许集合以及计数，恢复拒绝空载荷或损坏载荷并保持原状态。

硬约束：编码校验必须先于特殊字符替换，转义与组装必须在同一缓冲内完成，不得先拼接后转义（顺序/原子性）；过滤器长度、嵌套深度与属性描述符个数都必须封顶，超出时整条失败关闭（上限/预算）；属性与选项允许集合必须随快照往返，恢复后不得放宽（快照/恢复）。

验收：交回同时含右括号与通配符的值在重解析后的谓词结构、带未允许选项的描述符拒绝结果、过滤器长度与深度的拒绝计数，以及一次快照往返后的允许集合；随附检查要全绿，不许改检查，也不许按固定输入写死；实现只允许使用标准库，并发组装请自行回归。

## 运行方式

```bash
go test ./...
```
