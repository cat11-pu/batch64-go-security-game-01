# batch64-go-safety-vuln-09

模块路径：`gsb/batch64-go-safety-vuln-09`
包名：`task`
实现文件：`xslt_extension_jail.go`
用例目录：`tests/`

## 题面

样式表加载后出现了三类问题：导入链的扩展没有被核对，根文件干净就能编译；前缀别名指向未登记命名空间，调用仍被放行；文档加载地址来自变量，或实体展开后主机变化，也照样进入读取。另一侧，同一文件被两个包含目标重复引用时被当成两份，包含数虚高；输出超过预算只截断不报错。需要在模块 gsb/batch64-go-safety-vuln-09 的文件 xslt_extension_jail.go 中实现包名 task、核心类型 XsltExtensionJail 的扩展准入组件，把包含图、扩展命名空间与文档加载收进编译前的隔离与准入策略核对。

公开接口：NewXsltExtensionJail(cfg JailConfig) *XsltExtensionJail；Config() JailConfig；RegisterNamespace(uri string) error；RegisterExtensionFunction(namespaceURI, localName string, argCount int) error；NamespaceRegistered(uri string) bool；RegisterStylesheet(ss Stylesheet) error；LookupStylesheet(name string) (Stylesheet, bool)；Compile(name string) (CompiledStylesheet, error)；Transform(compiled CompiledStylesheet, input []byte) ([]byte, error)；Stats() JailStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 样式表名称与文件身份都必须非空；重复名称返回 ErrDuplicateStylesheet，未登记名称编译返回 ErrStylesheetNotFound。
2. 扩展命名空间必须非空并去重登记；函数登记要求所在命名空间已登记，名称非空且参数个数不小于零，同名同参数重复登记视为成功，参数个数冲突返回 ErrExtensionDenied。
3. 编译先展开包含与导入，同一文件身份只计一次；包含目标缺失返回 ErrIncludeNotFound，沿包含边回到已访问名称返回 ErrIncludeCycle。
4. 包含数只计被包含的样式表，根不计入，且不得超过 MaxIncludes；包含深度不得超过 MaxDepth；两者超出分别返回 ErrIncludeBudget 与 ErrIncludeDepth。
5. 包含图去重后才核对扩展，包含链上每个样式表的扩展调用都要核对；导入的样式表内再次使用文档加载也必须核对。
6. 扩展函数必须通过所属样式表的前缀映射到已登记命名空间，函数名与参数个数必须与登记一致，否则返回 ErrExtensionDenied 且不生成编译结果；同一命名空间可以登记多个前缀别名，别名指向未登记命名空间时同样拒绝。
7. 脚本块与反射式外部调用无论命名空间是否登记都拒绝，不能因为函数名已登记而放行。
8. 文档加载的参数必须是字面量；变量或拼接得到的地址在编译阶段返回 ErrDocumentLoadDenied。
9. 字面量地址的协议与主机必须在允许集合内，比较前统一大小写；不在集合内返回 ErrDocumentLoadDenied；实体展开后若协议或主机变化，必须按展开后的值重新核对。
10. 成功编译返回名称、包含数、扩展数与文档加载数，失败的编译不得增加成功计数，也不得留下半份编译结果。
11. 转换从 main 模板开始，按 Apply 的顺序展开，模板文本中的 {{input}} 替换为输入；模板调用深度超过 MaxTemplateDepth 返回 ErrTemplateDepth。
12. 输出字节超过 MaxOutputBytes 返回 ErrOutputBudget 并且不返回部分结果；快照保留配置、命名空间、函数、样式表与计数，恢复拒绝空载荷或损坏载荷并保持原状态。

硬约束：扩展白名单核对与编译放行必须在同一步完成，不能先放行再补查（原子性）；包含图去重必须先于扩展核对（顺序）；包含数、包含深度、模板调用深度与输出字节都必须封顶，超出时失败关闭（上限/预算）；命名空间、函数、样式表与计数必须随快照往返，恢复后不得放宽任何允许集合（快照/恢复）。

验收：交回同一文件身份重复包含后的包含数、导入链上的扩展核对结论、文档加载被拒的地址清单，以及一次转换的模板深度与输出字节；随附检查要全绿，不许改检查，也不许按固定输入写死；实现只允许使用标准库，并发编译与快照往返请自行回归。

## 运行方式

```bash
go test ./...
```
