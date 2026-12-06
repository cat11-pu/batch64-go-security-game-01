# batch64-go-safety-sys-05

模块路径：`gsb/batch64-go-safety-sys-05`
包名：`task`
实现文件：`userns_creation_quota.go`
用例目录：`tests/`

## 题面

用户命名空间的创建权限边界失效：同一创建者连续创建多个用户命名空间后，个人配额计数比实际活动数少了一个；父命名空间被销毁后，子命名空间仍在活动却不再占用配额；创建者在命名空间内改变身份后，新的身份被当成配额归属，导致原创建者可以继续超额创建。问题集中在模块 gsb/batch64-go-safety-sys-05 的文件 userns_creation_quota.go 中，包名 task，核心类型 UsernsCreationQuota，负责创建者配额记账、父链深度计算、身份记录与销毁释放。

公开接口：NewUsernsCreationQuota(cfg UsernsQuotaConfig) *UsernsCreationQuota；Config() UsernsQuotaConfig；Create(parentID, namespaceID, creatorUID string) (NamespaceInfo, error)；Destroy(namespaceID string) error；ChangeIdentity(namespaceID, identity string) error；Usage(uid string) (QuotaUsage, error)；Namespace(namespaceID string) (NamespaceInfo, bool)；Children(namespaceID string) ([]string, error)；Stats() UsernsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 命名空间标识或创建者标识为空返回 ErrInvalidRequest；标识重复返回 ErrNamespaceExists；父标识非空但不存在返回 ErrNamespaceNotFound。
2. 顶层命名空间深度为 1，子命名空间深度为父深度加一；深度超过 MaxDepth 返回 ErrDepthExceeded，即使个人与全局配额仍有余量；命名空间用于隔离创建者的活动计数。
3. 每次创建同时检查创建者的活动命名空间数与全局活动总数；超过 MaxPerUser 返回 ErrUserQuotaExceeded，超过 MaxTotal 返回 ErrGlobalQuotaExceeded。
4. 深度计算、个人配额扣减与全局配额扣减在同一步完成，失败时三者都不留痕迹；同一创建者并发创建时，扣减顺序不影响最终计数，也不得出现超额成功。
5. 配额按创建者的真实用户标识记账，归属只在创建时确定；创建过程中真实标识发生变化时，以创建开始时的标识记账，命名空间内身份变化不转移归属。
6. ChangeIdentity 只改变命名空间内记录的身份标识，不改变创建者与配额归属；身份为空返回 ErrInvalidRequest，命名空间不存在返回 ErrNamespaceNotFound。
7. Destroy 释放被销毁命名空间在创建者名下的一个配额；未知标识返回 ErrNamespaceNotFound；重复销毁同样返回 ErrNamespaceNotFound。
8. 父命名空间销毁后，其子命名空间仍然存在并继续占用各自创建者的配额，直到子命名空间自身被销毁；深度保持创建时的值。
9. 子命名空间列表只返回当前直接子节点，按标识排序；父不存在返回 ErrNamespaceNotFound。
10. Usage 返回指定创建者的活动数、个人上限与名下最大深度；创建者标识为空返回 ErrInvalidRequest。
11. Stats 返回命名空间总数、有活动配额的创建者数、全局活动数与最大深度。
12. 快照保留命名空间标识、父链、创建者、身份与深度；恢复时按记录重建每个创建者的配额计数；Restore 拒绝空或损坏载荷返回 ErrBadSnapshot，现有状态不变；Config 返回上限。

硬约束：父链深度计算、个人配额扣减与全局配额扣减必须在同一步完成，不能出现深度已算而配额未扣的中间态；配额只在创建时扣减、销毁时释放，不得中途转移归属；每用户活动数、嵌套深度与全局总数都封顶；快照恢复后的配额计数必须与命名空间记录一致。

汇总应给出超过个人配额与超过深度上限两次拒绝后的配额计数、身份变化前后的归属对照，以及快照恢复后的活动数。

## 运行方式

```bash
go test ./...
```
