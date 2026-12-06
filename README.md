# batch64-go-safety-net-13

模块路径：`gsb/batch64-go-safety-net-13`
包名：`task`
实现文件：`ecmp_hash_seed_guard.go`
用例目录：`tests/`

## 题面

等价多路径组在替换下一跳后，同一报文键在两次查询里落到不同下一跳，组内权重为零的成员仍被选中，空组还能回退到默认路径转发。更严重的是，哈希种子以明文出现在组视图里，任何调用方都能据此推算出选路结果。审计记录显示，转发策略在组代际切换时没有把种子和成员集合绑在一起。范围是 gsb/batch64-go-safety-net-13 的 ecmp_hash_seed_guard.go，包名 task，核心类型 EcmpHashSeedGuard，负责组代际、保密种子、键归一化、加权选路和失败关闭。

公开接口：NewEcmpHashSeedGuard(cfg GuardConfig) *EcmpHashSeedGuard；Config() GuardConfig；CreateGroup(groupID string, hops []NextHop) (GroupView, error)；ReplaceGroup(groupID string, hops []NextHop) (GroupView, error)；View(groupID string) (GroupView, error)；Select(groupID string, key Key) (Selection, error)；RemoveGroup(groupID string) error；Groups() []GroupView；Generation(groupID string) (int, bool)；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 组标识不能为空，重复创建返回 ErrGroupExists，未知组返回 ErrGroupNotFound；移除组后其代际历史一并作废，重新创建从第一代开始。
2. 下一跳地址不能为空，权重必须落在零到 MaxWeight 之间，同一组内地址不得重复；字段非法或地址重复返回 ErrInvalidRequest，条目数超过 MaxNextHops 返回 ErrLimitExceeded。
3. 组数受 MaxGroups 限制，超限返回 ErrLimitExceeded；View 返回按地址升序排列的下一跳副本，调用方修改不得影响组状态。
4. 创建组时代际为一，每次 ReplaceGroup 整体替换下一跳集合并让代际加一；替换成功后旧代际只读，新报文只按新代际选路。
5. 键必须先归一化再参与哈希：地址去空白、转小写并去掉末尾点，协议名转小写，端口必须在零到六五五三五之间；地址与协议为空或端口越界返回 ErrInvalidRequest。
6. 组内下一跳为空或权重全为零时整组拒绝转发并返回 ErrNoViableNextHop，不得回退到默认路径，也不得挑选任意成员。
7. 选路按归一化键与组内保密种子计算，再按权重映射到唯一下一跳；种子只在组内部使用，View、Groups、Stats 和快照都不得带出种子内容。
8. 同一代际内同一归一化键重复选路必须得到同一下一跳和同一代际；同一键在不同代际允许变化，但必须落在当前代际权重为正的成员上。
9. 权重为零的下一跳不获得任何份额；权重为正的成员在足够多的不同键下都必须有机会被选中。
10. 键的字段归一化只在 Select 内部完成，调用方传入的 Key 不得被修改；选路结果返回组标识、代际和命中的下一跳。
11. Stats 返回组数、下一跳总数、替换次数、选路次数和被拒次数；并发替换与选路只能看到替换前或替换后的完整集合，不得混用两个代际。
12. 快照保留组标识、当前代际和下一跳集合；由于种子由组与代际重新导出，恢复后同一键的选路结果必须与恢复前一致；格式不符返回 ErrBadSnapshot 且现有状态不变。

硬约束：组替换与键映射读取必须绑定同一代际快照；键必须先归一化再计算哈希，不得直接使用原始字节；每组下一跳数、权重上限、组数与种子长度都必须封顶；同一键在同一代际内必须确定且稳定。

请交回同一键在替换前后的代际与命中成员、空组和全零权重被拒后的转发计数，以及并发替换期间每次选路所带的代际。

## 运行方式

```bash
go test ./...
```
