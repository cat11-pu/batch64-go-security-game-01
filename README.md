# batch64-go-game-other-03

模块路径：`gsb/batch64-go-game-other-03`
包名：`task`
实现文件：`loadout_share_codec.go`
用例目录：`tests/`

## 题面

同一套配装从两个导出端拿到两段不同的分享码，导入结果也不一致；旧版本导出端出的码在新版本里被直接判为损坏，而只改了一个字符的码却成功覆盖了本地配装；重复导入同一段码时，第二次又按当前本地配装重新计算，结果与第一次不同。需要在模块 `gsb/batch64-go-game-other-03` 的文件 `loadout_share_codec.go` 中实现包名 `task`、核心类型 `LoadoutShareCodec` 的配装分享码编解码：规范排序、版本号、内容摘要、长度上限、逐级迁移与导入拒绝。

公开接口：NewLoadoutShareCodec(cfg ShareCodecConfig) *LoadoutShareCodec；Config() ShareCodecConfig；Validate(loadout Loadout) error；Export(loadout Loadout) (string, error)；ExportVersion(loadout Loadout, version int) (string, error)；Import(code string) (ImportResult, error)；CodeVersion(code string) (int, error)；RegisterMigration(migration LoadoutMigration) error；Migrations() []LoadoutMigration；SetLocalLoadout(loadout Loadout) error；LocalLoadout() Loadout；Stats() ShareCodecStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配装名称非空且至少有一个物品；槽位与物品标识非空，数量在一到九十九之间；不同槽位数量不超过 MaxSlots；同一槽位与同一物品标识不得重复，否则返回 ErrInvalidLoadout。
2. 导出前按槽位与物品标识规范排序；相同物品集合无论输入顺序如何都必须得到同一段码。
3. 分享码由四段以点分隔：固定前缀、版本号、规范化载荷、十六位十六进制内容摘要；摘要覆盖版本号与载荷。
4. 整段码长度不得超过 MaxCodeLength，超过返回 ErrCodeTooLong；Export 使用当前版本，ExportVersion 只接受一到当前版本之间的版本号，否则返回 ErrVersionRejected。
5. 导入先校验整段长度与四段格式；超长返回 ErrCodeTooLong，分段缺失、前缀不符或载荷无法解码返回 ErrMalformedCode。
6. 摘要不匹配返回 ErrDigestMismatch，本地配装保持导入前的值。
7. 码内版本高于当前支持版本时返回 ErrVersionRejected，不做降版；版本低于当前时沿登记的迁移链逐级前进。
8. 迁移链每一步只能从 N 升到 N 加一；缺少任一步返回 ErrMigrationMissing；迁移后重新规范化并校验，结果非法返回 ErrInvalidLoadout。
9. 任一步失败整次导入拒绝，不出现部分写入；只有全部校验通过才一次性替换本地配装并按规范顺序保存，ImportResult 报告码内版本、来源版本、是否迁移、迁移步数、槽位数与码长。
10. 同一分享码重复导入返回首次结果，不因本地配装已变化而重算；注册迁移时起点不得小于一、终点必须等于起点加一且不超过当前版本，重复起点返回 ErrMigrationExists，迁移数量不超过 MaxMigrations。
11. 快照保留本地配装、迁移链、导入结果缓存与统计；恢复后同一份码仍返回首次结果；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；Stats 汇总导出数、导入数、拒绝数、缓存命中数与迁移导入数。

硬约束：导入要么完整替换本地配装要么保持原样，任一步失败都不写入（原子性）；先长度与格式、再摘要、再迁移与规范化，迁移只能逐级前进不可跳版（顺序）；分享码长度、迁移链步数与配装槽位数量都有硬上限（上限/预算）；同一份码的重复导入必须返回首次结果，迁移结果必须可重复（幂等/确定性）。

请交回乱序配装导出的同一段码、篡改摘要后的拒绝结论，以及旧版本码沿迁移链到达当前版本后的槽位与物品标识。

## 运行方式

```bash
go test ./...
```
