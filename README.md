# batch64-go-safety-auth-18

模块路径：`gsb/batch64-go-safety-auth-18`
包名：`task`
实现文件：`mls_group_epoch.go`
测试目录：`tests/`

## 题面

群组密钥的纪元推进出现错乱：一次提交只应用了部分待处理提议，纪元却已经加一；上一纪元的提交被再次应用后，纪元又向前跳了一格；被移除的成员仍能拿到新纪元的密钥材料。范围是 gsb/batch64-go-safety-auth-18 的 mls_group_epoch.go，包名 task，核心类型 MlsGroupEpoch，负责纪元计数、成员名单、待处理提议与提交的一次性应用。

公开接口：NewMlsGroupEpoch(cfg MlsConfig) *MlsGroupEpoch；Config() MlsConfig；JoinFounder(memberID string) error；ProposeAdd(proposalID, memberID string) error；ProposeRemove(proposalID, memberID string) error；CancelProposal(proposalID string) error；Commit(epoch int, commitID string) (CommitResult, error)；State() GroupState；Members() []string；PendingProposals() []Proposal；Epoch() int；KeyMaterialFor(memberID string) (string, error)；Stats() GroupStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. JoinFounder 以一名成员建立纪元零的群组；成员标识为空返回 ErrInvalidRequest，重复建立返回 ErrGroupExists。
2. 未建立群组时提议、取消与提交都返回 ErrGroupNotReady；KeyMaterialFor 同样返回 ErrGroupNotReady。
3. 提议标识与成员标识不能为空；待处理提议编号重复返回 ErrProposalExists；同时待处理数量不得超过 MaxProposals，超出返回 ErrProposalBudget；非正值表示不设上限。
4. 提议只记录意图，不在提议阶段校验成员是否在名单内；加入已存在的成员或移除不在名单内的成员，必须在提交时使整次提交失败。
5. Commit 必须引用当前纪元，纪元不一致返回 ErrEpochStale；提交编号为空返回 ErrInvalidRequest；没有待处理提议返回 ErrNoProposals。
6. 提交一次性应用全部待处理提议，按加入顺序生效；任一提议无效则整次提交返回 ErrCommitRejected，纪元、名单与待处理提议全部保持原样。
7. 应用后成员数不得超过 MaxMembers，超出返回 ErrMemberLimit 且不写入任何改动；任何提交都不得让群组失去最后一名成员，否则返回 ErrLastMember。
8. 成功提交后纪元只能加一，不能跳号或回退；待处理提议全部清空，提交编号进入已应用集合。
9. 同一提交编号再次应用时必须幂等拒绝，不能把纪元推进两次；旧纪元的提交在纪元校验阶段就被拒绝。
10. 成员名单按标识升序返回；移除的成员不再出现在名单中，其旧密钥材料对新纪元立即失效；KeyMaterialFor 对未知成员返回 ErrMemberNotFound，对已移除成员返回 ErrMemberRemoved。
11. 密钥材料由纪元与当前名单确定，同一纪元内所有成员得到相同材料，纪元变化后材料必须变化；State 返回纪元、名单、待处理数量与当前材料。
12. 快照必须保留纪元、名单、已移除成员、待处理提议与已应用提交编号；恢复后下一次提交必须在原纪元上继续，且密钥材料与快照前一致；Restore 拒绝空载荷与无法识别的载荷并返回 ErrBadSnapshot，现有内容不变。

硬约束：一次提交要么全部提议生效要么全部不生效，拒绝时纪元与名单不得有半点改动（原子/顺序）；提交编号与纪元共同保证幂等，同一提交不能推进两次（幂等/顺序）；成员数与待处理提议数量都有上限，超出必须整次失败关闭（上限/预算）；纪元、名单、已移除成员与已应用提交编号必须随快照往返（快照/恢复）。

请交回一次加入加一次移除后的纪元与名单、同一提交再次应用前后的纪元值，以及快照恢复后继续提交的纪元与材料变化。

## 运行方式

```bash
go test ./...
```
