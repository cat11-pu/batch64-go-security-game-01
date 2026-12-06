# batch64-go-safety-auth-13

模块路径：`gsb/batch64-go-safety-auth-13`
包名：`task`
实现文件：`secure_conversation_context.go`
用例目录：`tests/`

## 题面

安全会话建立后，续期把实例号重置回零；取消后的上下文仍能用旧实例号派生出消息密钥；同一个实例号被重复提交时按幂等放行，导致两条不同消息共用同一把密钥。问题出在上下文标识、派生密钥与实例号之间没有绑定关系。需要在 gsb/batch64-go-safety-auth-13 的 secure_conversation_context.go 中实现包名 task、核心类型 SecureConversationContext，负责建立上下文、按实例号派生消息密钥、续期、取消与状态查询。

公开接口：NewSecureConversationContext(cfg ConversationConfig) *SecureConversationContext；Config() ConversationConfig；SetNow(now time.Time)；Establish(contextID, initiator, receiver string) (ConversationContext, error)；ContextState(contextID string) (ConversationContext, bool)；Derive(contextID string, instance uint64) (MessageKey, error)；Renew(contextID string, until time.Time) (ConversationContext, error)；Cancel(contextID string) error；Peers(contextID string) ([2]string, bool)；Expiry(contextID string) (time.Time, bool)；Stats() ConversationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Establish 要求上下文标识、发起方、接收方均非空且双方不同，否则返回 ErrInvalidRequest；重复上下文标识返回 ErrContextExists；建立成功时状态为活跃、实例号为 0、到期时刻为当前时刻加 ConversationConfig.DefaultLifetime；同一上下文标识的并发建立只能成功一个。
2. ConversationConfig.DefaultLifetime 必须为正，MaxLifetime 必须不小于 DefaultLifetime，否则 Establish 返回 ErrInvalidConfig 且不建立上下文。
3. Derive 要求上下文存在，未知返回 ErrContextNotFound；实例号为 0 返回 ErrInvalidInstance；实例号小于等于当前实例号返回 ErrInstanceReused；实例号只能严格递增，允许跳号。
4. 每次成功派生返回的密钥由上下文标识、双方标识与实例号共同决定；同一上下文同一实例号在相同输入下必须得到相同字符串，不同实例号必须得到不同密钥。
5. 到期按当前时刻判断：活跃上下文在当前时刻达到到期时刻后转为到期状态，Derive 返回 ErrContextExpired；到期状态不能被续期恢复。
6. Renew 只延长到期时刻：新到期时刻必须晚于当前到期时刻，否则返回 ErrRenewalNotExtended；续期不得重置实例号，不得更换上下文标识或双方标识。
7. Renew 的新到期时刻不得晚于建立时刻加 MaxLifetime，超过返回 ErrRenewalBeyondMax；取消或已到期的上下文续期分别返回 ErrContextCancelled 与 ErrContextExpired。
8. Cancel 对已取消上下文按幂等处理并返回 nil；取消后 ContextState 报告已取消，Derive 立即返回 ErrContextCancelled，不得再用任何旧实例号派生。
9. 同一实例号重复使用必须拒绝，不能按幂等放行；实例号回退同样拒绝。
10. Peers 与 Expiry 对未知上下文返回 false；ContextState 对未知上下文返回 false；Stats 报告上下文数、活跃数、到期数、取消数与成功派生次数。
11. 快照必须保留上下文标识、双方标识、当前实例号、建立时刻、到期时刻、状态与派生计数；恢复后继续使用更大的实例号派生，旧实例号不得因恢复而重新可用。
12. Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot，且现有上下文不变；取消与派生在同一临界区内完成，取消一旦生效，并发的派生必须失败。

硬约束：实例号在同一上下文内只增不减，重复或回退必须失败关闭（幂等/顺序）；续期只延长到期时刻且受 MaxLifetime 预算约束（上限/预算）；取消后所有实例立即不可用，取消与派生并发时取消胜出（并发/原子）；实例号、到期时刻与状态必须随快照往返，恢复后不得复活旧实例号（快照/恢复）。

请交回续期前后的实例号与到期时刻、取消后旧实例号的派生结论，以及重复实例号被拒绝的次数。

## 运行方式

```bash
go test ./...
```
