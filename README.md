# batch64-go-safety-vuln-06

模块路径：`gsb/batch64-go-safety-vuln-06`
包名：`task`
实现文件：`build_cache_key_auditor.go`
用例目录：`tests/`

## 题面

构建缓存最近给出了两次错误命中：一次是清单里漏掉了实际参与编译的环境变量，旧条目仍然被当成可用产物返回；另一次是同一次构建先后产出了两份内容不同的产物，后写入的一份直接覆盖了先写入的一份，缓存里到底哪份可信已经说不清。还有一次，清单本身只记录了部分输入，命中判断却只看键是否相等，没有核对覆盖关系。范围是 gsb/batch64-go-safety-vuln-06 的 build_cache_key_auditor.go，包名 task，核心类型 BuildCacheKeyAuditor，负责计算缓存键、维护输入清单与产物摘要、核对覆盖关系并隔离可疑条目。

公开接口：NewBuildCacheKeyAuditor(cfg CacheConfig) *BuildCacheKeyAuditor；Config() CacheConfig；ComputeKey(in BuildInputs) (CacheKey, error)；Put(key CacheKey, manifest []string, artifact string) (CacheEntry, error)；Lookup(in BuildInputs) (LookupResult, error)；Verify(in BuildInputs, artifact string) (bool, error)；Entry(digest string) (CacheEntry, bool)；Quarantine(digest string) error；Stats() CacheStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 源摘要、工具链标识、依赖锁定摘要与目标架构都必须非空；允许的环境变量清单不得重复；违反任一项返回 ErrInvalidRequest。
2. 缓存键由源码树摘要、命令行参数、允许清单内的环境变量、工具链标识、依赖锁定摘要与目标架构共同计算；同样输入必须得到同样的键与同样的输入顺序，键用 SHA-256 小写十六进制表示。
3. 输入顺序固定为源码摘要、按位置排列的命令行参数、按名字升序的环境项、工具链、锁定摘要、目标架构；环境项只取允许清单内的名字，清单外变化不得改变键。
4. 命令行参数按位置区分，同一取值出现两次要保留两项；参数顺序变化要得到不同的键。
5. 键的输入项数受 MaxInputs 约束，超过返回 ErrInputBudget，恰好等于上限允许通过。
6. Put 把输入清单与产物摘要作为一步写入；清单里的名字必须来自该键的输入项，重复或未知名字返回 ErrManifestInvalid；清单条目数受 MaxManifestLen 约束，超过返回 ErrManifestBudget。
7. 同一个键与同一份产物摘要重复写入视为成功，写入序号保持不变；同一个键写入不同的产物摘要返回 ErrArtifactMismatch，原条目转入隔离区且不被覆盖。
8. 查找先算键再找条目；条目不存在返回未命中，隔离条目返回隔离结果，清单没有覆盖当前声明的全部输入时按未命中处理。
9. 覆盖核对必须先于产物摘要读取；只有覆盖完整、未被隔离且产物摘要存在的条目才算命中。
10. Verify 对覆盖完整且摘要一致的构建返回真；摘要不一致或条目缺失返回假且不报错，覆盖不完整时以 false 与 ErrManifestIncomplete 返回。
11. 单条目大小按清单项长度与产物摘要长度之和计，超过 MaxEntryBytes 返回 ErrEntryBudget；Entry 按摘要取条目，Quarantine 把已知条目转入隔离区，未知摘要返回 ErrEntryNotFound。
12. Stats 统计键计算、写入、命中、未命中、拒绝与隔离次数；快照与恢复保留条目表、隔离标记与计数，恢复对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：产物摘要与输入清单必须在同一步提交，失败写入不得留下半个条目；覆盖核对必须先于产物摘要读取，顺序不得颠倒；输入项数、清单长度与单条目大小全部封顶；同一个键的并发写入只能有一次成功落库，其余按产物摘要一致性判定归属。源码树摘要由调用方给出，生成文件是否计入不在本模块判断；允许清单内的变量取空值时仍算作已声明输入，未设置与设置为空必须得到不同的输入项。

请交回清单遗漏环境变量时的查找结论、同键不同产物时的隔离状态，以及覆盖核对与摘要核对先后关系的验证结果。

## 运行方式

```bash
go test ./...
```
