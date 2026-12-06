# batch64-go-safety-auth-11

模块路径：`gsb/batch64-go-safety-auth-11`
包名：`task`
实现文件：`credential_generation_cascade.go`
用例目录：`tests/`

## 题面

凭据轮换后，旧代际仍能新建会话；撤销一代时，绑定其他代际的会话被一起清掉；重启后已撤销的代际号被重新签发。下游因此无法判断会话的代际归属，也无法确认撤销是否只作用于该影响的会话。需要在 gsb/batch64-go-safety-auth-11 的 credential_generation_cascade.go 中实现包名 task、核心类型 CredentialGenerationCascade，负责签代、轮换、会话绑定与按代撤销级联。

公开接口：NewCredentialGenerationCascade(cfg CascadeConfig) *CredentialGenerationCascade；Config() CascadeConfig；SetNow(now time.Time)；IssueCredential(credentialID string) (Generation, error)；Rotate(credentialID string) (Generation, error)；Retire(credentialID string, generation int) error；Authenticate(credentialID string, generation int, sessionID string) (SessionBinding, error)；Revoke(credentialID string, generation int) (int, error)；SessionState(sessionID string) (SessionBinding, bool)；GenerationState(credentialID string, generation int) (Generation, bool)；Tombstones(credentialID string) []int；Stats() CascadeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 凭据标识为空或只含空白时返回 ErrInvalidRequest；重复签发同一凭据返回 ErrCredentialExists；首次签发产生第 1 代，状态为活跃，重叠截止为零值；同一凭据标识的并发签发只能成功一个。
2. Rotate 对未知凭据返回 ErrCredentialNotFound；把当前活跃代转为重叠代，重叠截止为当前时刻加 CascadeConfig.OverlapWindow，并签发下一代活跃代；若当前没有活跃代，则直接签发下一代活跃代；代际号按凭据单调递增，已撤销的号不得再次出现。
3. CascadeConfig.MaxGenerations 限制同一凭据同时保留的活跃代与重叠代数量；达到上限时 Rotate 返回 ErrGenerationBudget，且不改变任何代际状态；非正上限表示不限制。
4. OverlapWindow 非正时，旧代在轮换后立即退役；重叠代达到重叠截止后自动退役，退役不影响已绑定会话。
5. Authenticate 要求凭据标识、会话标识非空，未知凭据返回 ErrCredentialNotFound，未知代际返回 ErrGenerationNotFound；撤销代返回 ErrGenerationRevoked；退役或已过重叠截止的代一律返回 ErrGenerationExpired。
6. 会话首次认证时固化所绑定的代际与绑定时刻；同一会话对同一代际重复认证返回原绑定，不刷新绑定时刻，也不新增绑定；同一会话改用另一代际认证时，绑定以最后一次为准，只保留一条绑定记录。
7. 活跃代接受任意会话绑定；重叠代只接受此前已绑定该代际且仍活跃的会话再次认证，其他会话返回 ErrGenerationClosed。
8. Retire 只接受重叠代，活跃代返回 ErrGenerationActive，撤销代返回 ErrGenerationRevoked，未知凭据或未知代际分别返回 ErrCredentialNotFound 与 ErrGenerationNotFound；退役后该代不再接受认证，但已绑定会话保持活跃。
9. Revoke 把指定代标记为已撤销并登记墓碑，只失效绑定该代际的活跃会话，返回失效数量；绑定其他代际的会话必须保持活跃；重复撤销同一代返回 ErrGenerationRevoked，未知代返回 ErrGenerationNotFound。
10. SessionState 对未知会话返回 false；GenerationState 对未知凭据或代际返回 false；Tombstones 返回按升序排列的已撤销代际号；Stats 报告凭据数、活跃代、重叠代、撤销代、活跃会话与已撤销会话。
11. 快照必须保留每一代的编号、状态、创建时刻与重叠截止，保留墓碑和全部会话的绑定代际、绑定时刻与活跃标记；恢复后下一次轮换必须从已有最大代际号继续递增，不得复用墓碑代际。
12. Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot，且现有状态保持不变；认证、撤销与快照在同一临界区内完成；撤销生效后，并发新建的会话必须看到墓碑并拒绝。

硬约束：同一会话的并发认证只能产生一条绑定并返回同一绑定时刻（并发/原子）；代际号、墓碑与重叠截止必须随快照往返，恢复后不得回到旧号（快照/恢复）；活跃代与重叠代合计受 MaxGenerations 约束，达到上限必须失败关闭（上限/预算）；同一凭据的代际号只增不减，撤销与轮换交错时也必须保持单调（确定性/顺序）。

请交回撤销一代后各代际会话的存活结论、轮换前后新旧会话的绑定差异，以及达到代际上限时的拒绝计数。

## 运行方式

```bash
go test ./...
```
