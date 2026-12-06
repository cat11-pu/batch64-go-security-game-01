# batch64-go-game-dev-15

模块路径：`gsb/batch64-go-game-dev-15`
包名：`task`
实现文件：`gear_insurance_book.go`
用例目录：`tests/`

## 题面

装备保险出现了重复赔付与错位赔付：同一件装备的同一丢失事件被提交两次，保额被扣减两次；另一件装备理赔后重新登记，仍然可以为同一实例继续投保；还有一份保单在保障期最后一帧出险，被判定为超出保障。需要在模块 gsb/batch64-go-game-dev-15 的文件 gear_insurance_book.go 中实现包名 task、核心类型 GearInsuranceBook 的装备保险登记：实例登记、保费锁定、保单绑定、丢失理赔、到期作废与赔付幂等。

公开接口：NewGearInsuranceBook(cfg InsuranceConfig) *GearInsuranceBook；Config() InsuranceConfig；RegisterInstance(inst GearInstance) error；Instance(instanceID string) (GearInstance, bool)；Credit(playerID string, amount int) error；Balance(playerID string) int；Outstanding(playerID string) int；Insure(req PolicyRequest) (Policy, error)；ReportLoss(policyID, lossID string, atFrame int, damagePercent int) (Policy, error)；Expire(atFrame int) []Policy；LookupPolicy(policyID string) (Policy, bool)；ActivePolicy(instanceID string) (Policy, bool)；Insurable(instanceID string) bool；Stats() InsuranceStats。

需要落地的行为：
1. 实例登记要求实例标识、型号标识、归属玩家标识非空，损坏度在 0 到 100 之间，否则返回 ErrInvalidRequest；重复实例返回 ErrInstanceExists。
2. 预算充值要求玩家标识非空、金额为正；余额与未释放保费分别查询，未知玩家按 0 处理。
3. 投保要求保单标识、实例标识非空，保额、保费、保障帧数为正，起始帧不小于 0，否则返回 ErrInvalidRequest；重复保单标识返回 ErrPolicyExists。
4. 未知实例返回 ErrInstanceNotFound；保额超过 MaxInsured 返回 ErrInsuredLimit，保障帧数超过 MaxCoverageFrames 返回 ErrCoverageLimit。
5. 同一实例同时只能有一份有效保单，重复投保返回 ErrAlreadyInsured；同一归属玩家同时有效的保单数受 MaxPoliciesPerPlayer 限制。
6. 投保按保费全额锁定归属玩家预算并写入保障起止帧，余额不足返回 ErrInsufficientBudget，不留下保单。
7. 理赔要求保单处于有效状态、丢失事件标识非空、损坏度在 0 到 100 之间，否则分别返回 ErrPolicyClosed 或 ErrInvalidRequest。
8. 出险帧早于保障起始帧或晚于保障结束帧返回 ErrOutOfCoverage，保单保持有效。
9. 赔付额为保额乘以剩余价值比例，剩余价值比例由丢失时损坏度折算；赔付记入实例归属玩家的余额。
10. 同一丢失事件编号只理赔一次；重复提交返回首次赔付结果，不再增加余额，保单状态保持已理赔。
11. 理赔成功后保单转为已理赔并记录丢失事件，实例永久标记为不可再投保；原子性要求赔付、保单状态与实例标记同时成立。
12. 到期处理把保障结束帧早于当前帧的有效保单转为作废并释放保费记录，按结束帧与保单标识升序返回；到期只作废保单，不改变实例的投保资格。Stats 返回实例数、有效保单数、已理赔数、已作废数、赔付次数与未释放保费。

硬约束：一次理赔同时写入赔付、保单状态与实例标记，任一失败则赔付不发出（原子性）；同一丢失事件幂等，同一实例并发投保只接受一份（幂等/顺序）；赔付只由保额与丢失时损坏度决定，同一输入在任何调用顺序下结果一致（确定性）；单件保额、保障帧数、玩家有效保单数与保费锁定都受上限约束（上限/预算）。

请交回保障期内部分损坏的赔付额与余额变化、同一丢失事件重复提交的第二次返回，以及到期作废后的未释放保费。

## 运行方式

```bash
go test ./...
```
