# batch64-go-safety-auth-20

模块路径：`gsb/batch64-go-safety-auth-20`
包名：`task`
实现文件：`update_metadata_roles.go`
测试目录：`tests/`

## 题面

更新元数据的刷新出现异常：目标角色版本低于本地记录仍被接受，时间角色已过期但其余角色照常更新，快照角色单独提高了版本而时间角色没有变化。范围是 gsb/batch64-go-safety-auth-20 的 update_metadata_roles.go，包名 task，核心类型 UpdateMetadataRoles，负责根、目标、快照、时间四个角色的版本、到期时刻与签名阈值核对。

公开接口：NewUpdateMetadataRoles(cfg RolesConfig) *UpdateMetadataRoles；Config() RolesConfig；SetNow(now time.Time)；SeedInitial(root, targets, snapshot, timestamp RoleSpec) error；Role(name string) (RoleInfo, bool)；Versions() map[string]int；Refresh(roles []RoleSpec) (RefreshResult, error)；SetTrustedSigners(role string, signers []string) error；TrustedSigners(role string) []string；Stats() RolesStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. SeedInitial 必须一次给出根、目标、快照、时间四个角色，名称正确且互不重复；版本至少为一，到期时刻晚于当前时刻，签名者集合非空且无重复，否则返回 ErrInvalidRequest。
2. 每个角色的阈值取自配置且至少为一；阈值高于初始签名者数量时，SeedInitial 返回 ErrInvalidRequest；重复初始化返回 ErrAlreadyInitialized。
3. Refresh 必须同时包含四个角色且各出现一次；缺角色返回 ErrRoleMissing，重复角色返回 ErrRoleDuplicate，未知角色返回 ErrUnknownRole。
4. 每个角色的签名者必须来自该角色的授权集合，出现未授权签名者返回 ErrUnknownSigner；去重后数量少于阈值返回 ErrThresholdNotMet，同一签名者重复出现只计一次。
5. 角色版本低于本地记录返回 ErrVersionRollback；单次提升超过 MaxVersionJump 返回 ErrVersionJump，非正值表示不设跳号上限；版本相等视为无变化并接受。
6. 任一角色到期时刻不晚于当前时刻，整次刷新返回 ErrExpired，不能只更新未过期的角色。
7. 快照与时间角色的版本必须一起推进到同一版本；只有一个推进或推进到不同版本返回 ErrSnapshotTimestampMismatch。
8. 根角色轮换时，新签名者集合写入 NextSigners；提交的签名必须同时满足旧授权集合与新集合各自的阈值，验收后才替换根角色的授权集合。
9. 任一校验失败必须整次拒绝，四个角色的版本、到期时刻与授权集合都保持原样；刷新不得出现部分生效。
10. 成功刷新一次性更新四个角色的版本与到期时刻，返回接受标记、各角色版本与是否发生根轮换；Stats 返回接受次数、拒绝次数与当前版本。
11. SetTrustedSigners 只接受已知角色，签名者不能为空、不能重复且数量不少于阈值；TrustedSigners 返回副本，外部修改不得影响内部状态。
12. 快照必须保留四个角色的版本、到期时刻、授权集合与计数；恢复后下一次刷新必须在原版本上继续；Restore 拒绝空载荷与无法识别的载荷并返回 ErrBadSnapshot，现有内容不变。

硬约束：整次刷新要么四个角色一起生效要么一起拒绝，拒绝时版本、到期时刻与授权集合不得有半点改动（原子/顺序）；版本相等可接受但不得重复推进，快照与时间版本必须成对移动（幂等/顺序）；单次版本提升有上限，超出必须失败关闭（上限/预算）；版本、到期时刻、授权集合与计数必须随快照往返（快照/恢复）。

请交回四个角色一次刷新前后的版本、一次版本回退被整体拒绝后的本地版本，以及快照恢复后继续刷新的版本走向。

## 运行方式

```bash
go test ./...
```
