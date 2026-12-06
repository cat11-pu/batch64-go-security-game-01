# batch64-go-game-dev-03

模块路径：`gsb/batch64-go-game-dev-03`
包名：`task`
实现文件：`knockback_chain_resolver.go`
用例目录：`tests/`

## 题面

一次群体击退在物理步里出现了穿模与位移翻倍：轻甲单位被同一股冲量推得比重甲远三倍以上，链式传递时两个单位叠在同一格；撞到场地边界后反弹的单位又撞飞了后方单位。需要在模块 gsb/batch64-go-game-dev-03 的文件 knockback_chain_resolver.go 中实现包名 task、核心类型 KnockbackChainResolver 的击退链结算，覆盖单位登记、位置维护、逐帧求解、冲量分摊与状态快照。

公开接口：NewKnockbackChainResolver(cfg KnockConfig) *KnockbackChainResolver；Config() KnockConfig；RegisterBody(bodyID string, mass, position int) error；SetPosition(bodyID string, position int) error；Body(bodyID string) (BodyState, bool)；Bodies() []BodyState；ResolveFrame(requests []KnockRequest) (FrameReport, error)；LastFrame() (FrameReport, bool)；Stats() KnockStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 单位标识必须非空、质量为正、初始位置落在场地范围内，同一位置只能有一个单位；重复登记返回 ErrBodyExists，非法参数返回 ErrInvalidRequest。
2. 同一帧的击退请求按来源序号升序结算，来源序号重复的请求只结算第一条；来源或目标不存在、冲量非正时整帧拒绝并返回 ErrInvalidRequest，所有单位位置不变。
3. 每条链的初始位移等于冲量除以目标质量并向下取整，且不超过单帧位移上限。
4. 扫掠沿来源指向目标的方向推进，遇到可推动单位时停在接触点，按双方质量反比分摊剩余冲量，被撞单位承接分摊量继续扫掠，原单位保留的冲量只记录不再产生本帧位移。
5. 单条链的传递深度受上限约束，达到上限后剩余冲量丢弃并终止该链。
6. 撞到不可穿越边界时按反弹系数反向并终止该链，反弹后的落点必须在场地范围内，反弹段的位移不再参与单位碰撞。
7. 同一帧内已被结算过的单位不再被后续链条推动，这类请求计入拒绝数；被撞单位若已在本帧结算，分摊量直接丢弃，不转嫁给其它单位。
8. 一条击退链的全部位移与冲量分摊要么整体提交，要么在链开始前整体回退；结算失败的帧必须恢复到帧开始前的位置。
9. 报告返回每条链的起点、终点、承接冲量、保留冲量、接触对象与是否撞边界，并给出本帧移动单位数、成立链数、拒绝数与深度截断数。
10. 单位位置可以在一帧之间被重新摆放，但只能落在场地范围内且不能与其它单位重叠；查询返回质量与当前位置，全部单位按标识升序返回。
11. 快照保留全部单位的质量与位置以及统计计数；恢复不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：一条击退链的全部位移与分摊要么整体生效要么整体回退，整帧校验失败时所有单位回到帧开始前（原子性）；同帧请求按来源序号升序、重复序号只结算一次，已结算单位不再承接第二条链（顺序与幂等）；单链传递深度、单帧位移与场地边界都受配置约束（上限与预算）；位移与反弹只由整数刻度决定，不依赖外部时间或不确定源（确定性）。

请交回每条链的落点与冲量分摊明细，以及同帧重复目标的处理计数。

## 运行方式

```bash
go test ./...
```
