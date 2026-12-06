# batch64-go-game-dev-14

模块路径：`gsb/batch64-go-game-dev-14`
包名：`task`
实现文件：`gear_rental_escrow.go`
用例目录：`tests/`

## 题面

装备租用结算出现了账目错乱：同一件装备被两个请求同时租出，押金被扣了两次；租期未满主动归还时，押金被整额退回，装备上的损坏没有折算扣费；到期与归还落在同一帧时，押金余额被结算了两次。需要在模块 gsb/batch64-go-game-dev-14 的文件 gear_rental_escrow.go 中实现包名 task、核心类型 GearRentalEscrow 的装备租用托管：装备登记、押金锁定、租期写入、损坏计费、归还与到期结算。

公开接口：NewGearRentalEscrow(cfg RentalConfig) *GearRentalEscrow；Config() RentalConfig；RegisterGear(gear Gear) error；Gear(gearID string) (Gear, bool)；Credit(playerID string, amount int) error；Balance(playerID string) int；Outstanding(playerID string) int；Rent(req LeaseRequest) (Lease, error)；RentBatch(reqs []LeaseRequest) ([]Lease, []error)；Return(requestID string, damagePercent int, atFrame int) (Lease, error)；Expire(atFrame int) []Lease；AddDamage(gearID string, damagePercent int) error；Lookup(requestID string) (Lease, bool)；ActiveLease(gearID string) (Lease, bool)；HeldBy(gearID string) (string, bool)；Tradable(gearID string) bool；Stats() RentalStats。

需要落地的行为：
1. 装备标识非空、价值为正，否则返回 ErrInvalidRequest；重复登记返回 ErrGearExists。
2. 预算充值要求玩家标识非空、金额为正；余额与未结算押金分别查询，未知玩家按 0 处理。
3. 租用请求要求请求号、装备标识、承租方标识非空，押金为正、租期为正、起始帧不小于 0，否则返回 ErrInvalidRequest；起始帧用于计算到期帧。
4. 押金不得超过 MaxDeposit，租期不得超过 MaxDurationFrames；超出分别返回 ErrDepositLimit 与 ErrDurationLimit。
5. 租用时按押金全额锁定承租方预算并写入到期帧；余额不足返回 ErrInsufficientBudget，不留下任何租约。
6. 同一请求号只生成一份租约；重复请求返回首次结果，不重复锁定押金。
7. 同一装备同时只能有一份有效租约；已有租约时新请求返回 ErrGearRented，押金不动，也不产生第二条租约记录。
8. 租期内装备归属临时划给承租方且不可交易，但可以继续累计损坏；损坏按次累加，上限为 100；没有有效租约的装备累计损坏返回 ErrNoActiveLease。
9. 归还按租约累计损坏与本次上报损坏中较大者计费，费用为押金乘以损坏百分点并受 MaxFeePercent 限制，费用不小于 0 且不超过押金，余额退回押金减去费用。
10. 损坏达到或超过 BuyoutThreshold 时转为买断：押金全部计费、不再退回，并按装备价值与押金差额补收；差额超出余额时整次结算不生效，租约保持租用中。
11. 归还帧不早于到期帧时按到期处理，租约状态记为到期；已结算的租约再次提交归还返回原结果，不重复结算，结算结果保留在租约记录中供查询。
12. 成组租用按请求号升序依次裁决，返回结果按输入顺序对齐；到期处理按到期帧与请求号升序结算，可重复调用且只结算一次。Stats 返回装备数、有效租约数、已结算数、买断数与拒绝次数。

硬约束：一次租用同时锁定押金、写入到期帧并转移归属，任一条件不满足则全部不生效（原子性）；同一请求号幂等，同一装备的并发租用按请求号升序只接受首个（幂等/顺序）；押金上限、租期上限与损坏扣费比例上限必须同时成立，结算金额与租约状态迁移保持一致（上限/预算、一致性）。

请交回租期未满归还的扣费与退款、同一装备两份请求的押金余额，以及到期结算重复调用后的结算次数。

## 运行方式

```bash
go test ./...
```
