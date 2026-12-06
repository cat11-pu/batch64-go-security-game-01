# batch64-go-safety-net-06

模块路径：`gsb/batch64-go-safety-net-06`
包名：`task`
实现文件：`query_case_challenge.go`
用例目录：`tests/`

## 题面

多台递归解析器在启用查询名大小写混淆后出现两种相反的结果：同一台权威服务器的应答时而被丢弃、时而被接受；把应答中的查询名统一成小写后，下游缓存仍然把内容当作有效结果写入。排查发现发出的查询名每次大小写都不同，却没有任何地方记录本次使用的掩码，接收方也无法判断回显是否与发出的逐字一致，服务器是否支持逐字回显也没有留下记录。需要在模块 `gsb/batch64-go-safety-net-06` 的文件 `query_case_challenge.go` 中实现包名 `task`、核心类型 `QueryCaseChallenge` 的查询大小写挑战：按种子生成掩码、登记待核对查询、逐字核对应答、记录服务器弱化标记。

公开接口：NewQueryCaseChallenge(cfg ChallengeConfig) *QueryCaseChallenge；Config() ChallengeConfig；SetNow(now time.Time)；BuildQuery(serverID, queryName string) (QueryChallenge, error)；VerifyReply(reply Reply) (Verdict, error)；MarkWeak(serverID, reason string) error；WeakState(serverID string) (ServerState, bool)；Pending(queryID string) (QueryChallenge, bool)；Stats() ChallengeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 服务器标识与查询名必须非空，查询名长度不得超过 64 个字符；非法输入返回 ErrInvalidQuery，且不得占用待核对名额或签发掩码。
2. 查询名中的每个字母对应掩码的一位，1 表示大写、0 表示小写；随机化名只改变字母大小写，其他字符与长度保持不变。
3. 名称含字母时，随机化结果至少有一个字母的大小写与原名不同，掩码位数与字母个数一致；名称不含字母时按无随机化处理。
4. 同一服务器、同一查询名连续两次构造必须得到不同的查询标识、不同的掩码和不同的随机化名；掩码只对本次查询有效，不得跨查询复用。
5. 待核对查询达到 MaxPending 时，新的构造返回 ErrPendingBudget，且不写入任何记录；非正上限表示不限制。
6. VerifyReply 按查询标识找到待核对查询；未知标识返回 ErrUnknownQuery，且不改变任何计数。
7. 应答的服务器标识与查询时不一致，或应答中的查询名与发出的随机化名不逐字一致（包括大小写），一律丢弃并计入不符；只有完全一致才接受。
8. 已被接受或已丢弃的查询只能计一次；重复应答按首次结论返回，后面的应答不得二次接受，也不得改变不符计数。
9. 同一服务器的连续不符达到 MismatchBudget 后才登记弱化标记；单次不符不得立即弱化，任何一次逐字一致都清零连续计数。
10. MarkWeak 显式登记弱化，重复登记视为成功并保留首次原因；被登记弱化后，对该服务器构造的查询不再随机化，掩码为零，Weak 为真。
11. 快照必须保留种子、上限、待核对查询、已决结论、弱化标记、连续不符计数与统计；恢复后待核对查询仍可用原掩码核对，弱化服务器仍不得随机化。
12. 空载荷或无法识别的快照返回 ErrBadSnapshot 且现有状态不变；相同种子与相同调用顺序必须得到相同的查询标识与掩码。

硬约束：同一服务器同一查询名的并发构造必须各得唯一标识与唯一掩码，不得共用记录（并发/原子）；已决结论、弱化标记与连续计数必须随快照往返，恢复后不得把已决查询重新变成待核对（快照/恢复）；待核对数量受上限约束，超限必须失败关闭且不留半条记录（上限/预算）；掩码只属于本次查询，查询标识与掩码在相同种子下完全确定（确定性/顺序）。

请交回随机化名与原名的一致性结论、弱化服务器不再随机化的证据，以及待核对数量达到上限时的拒绝计数。

## 运行方式

```bash
go test ./...
```
