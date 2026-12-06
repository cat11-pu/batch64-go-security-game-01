# batch64-go-safety-auth-05

模块路径：`gsb/batch64-go-safety-auth-05`
包名：`task`
实现文件：`prompt_set_arbiter.go`
用例目录：`tests/`

## 题面

同一个授权请求同时给出 none 与 login 时，系统仍然继续签发；会话已经过期，none 却被当作无需登录直接放行；同意记录停在旧版本，consent 却被告知已经满足。提示裁决没有把会话状态、同意版本与账号选择放在一起，也没有区分请求错误与登录要求。需要在模块 gsb/batch64-go-safety-auth-05 的文件 prompt_set_arbiter.go 中实现包名 task、核心类型 PromptSetArbiter 的提示集合裁决：提示解析、会话开启与查询、同意记录、账号选择、裁决与快照。

公开接口：NewPromptSetArbiter(cfg PromptConfig) *PromptSetArbiter；Config() PromptConfig；SetNow(now time.Time)；ParsePrompt(prompt string) ([]string, error)；OpenSession(sessionID, acr string, expiresAt time.Time) (SessionInfo, error)；Session(sessionID string) (SessionInfo, bool)；GrantConsent(sessionID string, version int) error；SelectAccount(sessionID, accountID string) error；Decide(sessionID, prompt string) (PromptDecision, error)；Stats() PromptStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 提示参数按空白切分；重复值去重后只保留一个，空参数表示空集合，值只允许 none、login、consent、select_account。
2. 出现未知提示值必须返回 ErrPromptUnknown，不能静默忽略或当作空集合。
3. none 只能单独出现；与其他值并存返回 ErrPromptConflict，且不继续裁决、不改变会话。
4. none 且会话有效时返回无任何要求的裁决；none 且会话已过期时必须返回 ErrLoginRequired，不能直接放行或退化成普通拒绝。
5. 会话标识非空，重复开启返回 ErrSessionExists；会话记录保证级别、过期时刻与开启时刻，过期判定以模块时钟为准，保证级别原样保留供裁决引用。
6. login 必须使现有会话立即失效并清除，裁决标记需要重新认证；失效后的会话查询必须为假，不能只刷新过期时刻。
7. consent 要求会话的同意记录版本不低于配置要求的版本；旧版本必须返回需要重新征求同意的裁决，不能视为已同意。
8. GrantConsent 只接受正版本号；版本只能上升，低于当前版本返回 ErrConsentRegression 且保持原版本，相同版本视为成功。
9. select_account 强制进入账号选择，即使会话已有选中账号也必须再次要求；SelectAccount 只对已开启会话生效，空账号返回 ErrInvalidRequest。
10. 空提示且会话有效时裁决不提出任何要求；空提示且会话已过期时要求重新认证，该会话不得再被当作可用。
11. 裁决返回解析后的提示集合、是否需要登录、是否需要同意、是否需要选择账号以及是否使会话失效；被拒绝的裁决不得改变会话与同意状态。
12. 快照必须保留会话、过期时刻、同意版本、选中账号、配置与累计统计；恢复后旧同意版本与账号选择仍然生效。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot，现有会话与同意记录保持不变。

硬约束：同一会话的并发同意写入只能保留一个不倒退的版本，相同版本并发写入结果一致（并发/原子）；login 裁决必须使会话失效，失效后不得再被查询到（原子）；配置要求、会话、同意版本与账号选择必须随快照往返，恢复后不得把旧同意当成新同意（快照/恢复）。

请交回 none 与 login 并存时的拒绝结果、旧同意版本被重新征求的裁决，以及登录裁决前后会话查询的变化。

## 运行方式

```bash
go test ./...
```
