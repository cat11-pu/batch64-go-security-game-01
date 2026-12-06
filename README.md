# batch64-go-safety-auth-07

模块路径：gsb/batch64-go-safety-auth-07
包名：task
实现文件：webfinger_issuer_lock.go
用例目录：tests/

## 题面

账户发现文档在换取登录签发方时出现了三类认证不一致：同一个主体收到两个同关系的链接时，实现直接取了第一个；文档主体与查询账号只差大小写也被当作同一主体接受；重定向把请求带到了白名单之外的主机，模块仍然读取了目标文档；缓存把不同账号的锁定结果混在一起，过期后仍继续使用。结果是一个账号可能被锁到错误的签发方，认证链路与审计记录也无法解释为何选中了它。

需要在模块 gsb/batch64-go-safety-auth-07 的文件 webfinger_issuer_lock.go 中实现包名 task、核心类型 WebfingerIssuerLock 的发现文档筛选与签发方锁定。它保存查询主体、链接关系、目标地址、主机白名单与缓存到期时间，负责归一主机、取回文档、筛选链接并把最终签发方锁死。

公开接口：NewWebfingerIssuerLock(cfg IssuerLockConfig, fetcher Fetcher) *WebfingerIssuerLock；Config() IssuerLockConfig；SetNow(now time.Time)；NormalizeHost(host string) (string, error)；NormalizeAccount(account string) (string, error)；HostAllowed(host string) bool；Resolve(account string) (IssuerLock, error)；Lookup(account string) (IssuerLock, bool)；Invalidate(account string) error；Stats() WebfingerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 账号必须是非空、去掉首尾空白后只含一个 @ 的 local@host；local 与 host 都不得为空或含空白，host 不得带端口、路径或查询；不满足返回 ErrInvalidRequest。
2. host 归一统一小写、去掉末尾的点、把全角字符折成半角；归一后仍含非法字符返回 ErrInvalidRequest。
3. 账号归一保留 local 的大小写，只归一 host；文档主体必须与 acct: 加归一账号逐字相等，大小写不同的别名返回 ErrSubjectMismatch。
4. 查询主机不在白名单内返回 ErrHostNotAllowed，且不向取回器发起任何请求；白名单条目本身也要先归一。
5. 主流程按归一账号与主机向取回器取文档；取回器返回错误时返回 ErrFetchFailed，不写缓存、不留下部分锁定。
6. 重定向链上每一跳的主机都必须在白名单内，链长超过 MaxRedirects 同样拒绝，两种情况都返回 ErrRedirectEscaped 并且不读取文档。
7. 文档链接数超过 MaxLinks 返回 ErrLinkBudget；非正 MaxLinks 表示不限制，MaxRedirects 为零表示不允许重定向。
8. 只保留关系与 RequiredRel 逐字相等、目标为 https 且目标主机在白名单内的链接；关系不同的链接直接丢弃。
9. 过滤后没有任何链接返回 ErrNoIssuer；恰好一个时锁定该目标；多于一个返回 ErrMultipleIssuers，不得按顺序取第一个或合并。
10. 同一账号再次解析时命中未过期的缓存，不再向取回器请求；缓存按归一账号与主机共同索引，归一后相同的账号不得重复请求；Lookup 只返回未过期的锁定结果。
11. Invalidate 删除该账号的缓存；从未锁定过的账号返回 ErrCacheMiss。
12. 快照保留全部缓存锁定与计数，恢复后 Lookup、Resolve 命中缓存与 Stats 必须与恢复前一致；空载荷或无法识别的载荷返回 ErrBadState 且现有内容不变。

硬约束：同一账号的并发解析只能向取回器请求一次并得到同一锁定结果（并发/原子）；缓存按归一主体与主机共同索引，过期后不得继续使用（快照/恢复）；链接数与重定向跳数都有上限，超限必须整次拒绝而不是截断（上限/预算）；签发方只能来自白名单主机且关系逐字匹配，任何候选不确定都失败关闭（顺序/确定性）。

请交回两个同关系链接与重定向越界各自的拒绝结果、白名单外的请求计数，以及快照恢复后的锁定目标。

## 运行方式

```bash
go test ./...
```
