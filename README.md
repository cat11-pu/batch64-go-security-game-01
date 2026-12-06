# batch64-go-safety-auth-01

模块路径：`gsb/batch64-go-safety-auth-01`
包名：`task`
实现文件：`username_token_guard.go`
用例目录：`tests/`

## 题面

同一发送方的令牌在短时间内被连续提交，核验侧仍然逐次放行；把创建时刻往前挪几分钟，口令摘要依旧对得上；靠近窗口边界的令牌也没有被拦住。核验只比对了摘要，没有把创建时刻、随机数与核销记录串成一个整体。需要在模块 gsb/batch64-go-safety-auth-01 的文件 username_token_guard.go 中实现包名 task、核心类型 UsernameTokenGuard 的令牌守卫：发送方凭据登记、令牌签发、令牌认证校验、随机数核销与核销记录清理。

公开接口：NewUsernameTokenGuard(cfg UsernameTokenConfig) *UsernameTokenGuard；Config() UsernameTokenConfig；SetNow(now time.Time)；RegisterSender(senderID, password string) error；UnregisterSender(senderID string) error；IssueToken(senderID, nonce string, created time.Time) (UsernameToken, error)；ValidateToken(token UsernameToken) (TokenDecision, error)；PruneNonces(cutoff time.Time) int；Stats() TokenStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 发送方标识与口令都必须非空，空值返回 ErrInvalidRequest；重复登记返回 ErrSenderExists；注销不存在的发送方返回 ErrSenderUnknown。
2. IssueToken 只在发送方已登记且随机数非空时签发；令牌携带发送方标识、创建时刻、随机数与口令摘要，摘要由随机数、创建时刻与口令按固定顺序算出，任何字段缺失都不能跳过。
3. ValidateToken 先按发送方取出口令，再核对创建时刻与模块时钟的偏差不超过 MaxSkew；早于下界或晚于上界都必须拒绝，非正 MaxSkew 表示不设时间窗。
4. 时间窗通过后重算摘要并做恒定时间比较；长度不符与内容不符必须返回同一失败结果，调用方不能从错误分辨是哪一项不匹配。
5. 摘要通过后把发送方与随机数组成的一次性记录核销；同一随机数再次出现必须拒绝，且不得顺带延长任何记录的时间窗。
6. 未登记发送方、窗口越界、摘要不符、随机数为空与随机数重放，全部返回 ErrTokenRejected，不在错误里暴露具体环节。
7. 不同发送方的随机数空间彼此独立，同一随机数不能让另一个发送方的令牌被拒。
8. PruneNonces 只按记录的创建时刻清理：早于截止时刻的记录删除并返回条数，晚于或等于截止时刻的保留；不能按到达先后提前删除。
9. 校验失败的令牌不得占用随机数；同一随机数随后以合法创建时刻与正确摘要提交时必须能够通过。
10. 注销发送方时同时清除该发送方名下的核销记录，其他发送方的记录与累计计数保持不变。
11. 快照必须包含发送方口令、全部核销记录及其创建时刻、累计计数与窗口配置；恢复后已核销的随机数仍须拒绝，清理仍按原创建时刻生效，统计与配置保持一致。
12. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有发送方、核销记录与计数保持不变。

硬约束：同一令牌被并发校验时只能有一个调用核销成功，其余必须得到同一拒绝结果（并发/原子）；窗口配置、核销记录与计数必须随快照往返，恢复后不得把已核销随机数当成未使用（快照/恢复）；同一发送方、随机数与创建时刻只能决定一个摘要，任何调用顺序下结果都相同（确定性）。

请交回同一令牌并发校验的接受次数、窗口两侧的判定结论，以及恢复前后重放同一随机数的结果。

## 运行方式

```bash
go test ./...
```
