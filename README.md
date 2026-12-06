# batch64-go-safety-auth-08

模块路径：gsb/batch64-go-safety-auth-08
包名：task
实现文件：www_auth_scheme_arbiter.go
用例目录：tests/

## 题面

资源服务器在多方案认证下出现了降级：出示 Bearer 凭据去回应 DPoP 方案时被接受；一次失败后挑战集合少了一个方案，范围也被缩到调用方要求的那一条；未登记的方案被动态加进了挑战。结果是不能确定调用方究竟按哪个方案通过了认证，也无法解释一次拒绝为什么没有给出可用方案。

需要在模块 gsb/batch64-go-safety-auth-08 的文件 www_auth_scheme_arbiter.go 中实现包名 task、核心类型 WwwAuthSchemeArbiter 的方案挑战与凭据匹配。它持有认证方案挑战集合（方案名、参数、范围、错误码）与出示凭据，负责登记方案、按策略顺序给出挑战、核对方案与凭据类型、求交范围并在失败时原样再挑战。

公开接口：NewWwwAuthSchemeArbiter(cfg ArbiterConfig) *WwwAuthSchemeArbiter；Config() ArbiterConfig；RegisterScheme(spec SchemeSpec) error；Schemes() []SchemeSpec；Challenge() []Challenge；Authenticate(cred Credential) (AuthDecision, error)；IntersectScopes(left, right []string) []string；Stats() ArbiterStats；Audit() []AuditEntry；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 方案名非空、凭据类型必须是已登记的三种之一；空名或未知类型返回 ErrInvalidRequest，同名重复登记返回 ErrSchemeExists。
2. 登记方案数量受 MaxSchemes 限制，超出返回 ErrSchemeBudget 且不改变已有方案；非正上限表示不限制。
3. Challenge 只包含已登记方案，每个方案带登记的参数、范围与空错误码；多个方案按 Order 升序全部给出，不能只给一个，也不能追加未登记方案。
4. Challenge、Schemes 返回的参数、范围与方案切片都是副本，调用方修改不得影响内部状态。
5. 认证先核对凭据声明的方案是否为空或已登记，为空返回 ErrInvalidRequest，未登记返回 ErrSchemeUnregistered 并仍给出完整挑战集合，不得把该方案补进挑战。
6. 凭据类型必须与该方案接受的类型一致，不一致返回 ErrSchemeMismatch，错误码为 invalid_scheme。
7. 方案范围与凭据范围求交得到本次可用范围；交集不覆盖 RequiredScopes 时返回 ErrScopeDenied，不得直接采用凭据声明的范围。
8. 凭据值为空返回 ErrCredentialMissing，错误码 credential_required；值存在但标记为未验证返回 ErrCredentialInvalid，错误码 credential_invalid；两个错误码不同且都不携带具体原因。
9. 认证成功返回 Accepted 为 true、所用方案与可用范围；失败返回的判定同样携带完整挑战集合与错误码，调用方无需另外查询。
10. 任何失败都返回与失败前完全相同的挑战集合：方案、顺序、参数与范围都不能减少或改写；失败后再调用 Challenge 也必须得到原集合。
11. 挑战计数按显式调用 Challenge 计，接受与拒绝计数按 Authenticate 计，Stats 同时返回当前登记方案数；快照保留方案登记、策略顺序、审计记录与计数，恢复后 Challenge、认证结果与 Stats 与恢复前一致；无法识别的载荷返回 ErrBadState 且现有内容不变。
12. 同一仲裁器的并发认证必须各自独立匹配，不能互相改写挑战集合或计数。

硬约束：挑战集合只能由登记方案构成并按策略顺序稳定输出，任何失败都不得降低要求（顺序/确定性）；登记方案数有上限，超限必须拒绝而不是覆盖（上限/预算）；方案登记、策略顺序与计数必须随快照往返（快照/恢复）；并发认证对同一方案必须得到一致结论（并发/原子）。

请交回 Bearer 凭据回应 DPoP 方案与范围不足各自的拒绝结果、失败前后挑战集合的逐项差异，以及快照恢复后重新认证的结论。

## 运行方式

```bash
go test ./...
```
